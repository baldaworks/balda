package pluginapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

// ManagementInventory reads durable installations without refreshing sources.
func (s *Service) ManagementInventory(ctx context.Context, a plugincmd.Authority) ([]plugincmd.InstalledView, error) {
	if err := s.managementAuthority(ctx, a); err != nil {
		return nil, err
	}
	unlock := s.lockOwner()
	defer unlock()
	if err := s.managementAuthority(ctx, a); err != nil {
		return nil, err
	}
	return s.inventoryLocked(ctx)
}

// InstalledInventory reads managed selections without browser authority or comparison tokens.
func (s *Service) InstalledInventory(ctx context.Context) ([]plugincmd.InstalledView, error) {
	if s.managed == nil {
		return nil, plugincmd.ErrUnavailable
	}
	unlock := s.lockOwner()
	defer unlock()
	views, err := s.inventoryLocked(ctx)
	for i := range views {
		views[i].ExpectedState = ""
	}
	return views, err
}

func (s *Service) inventoryLocked(ctx context.Context) ([]plugincmd.InstalledView, error) {
	installs, err := s.managed.store.ListPluginInstalls(ctx)
	if err != nil {
		return nil, plugincmd.ErrUnavailable
	}
	result := make([]plugincmd.InstalledView, 0, len(installs))
	for _, install := range installs {
		observed, token, err := s.pluginObservationLocked(ctx, install.PluginID)
		if err != nil {
			return nil, boundedPluginError(err)
		}
		if observed.Install == nil {
			return nil, plugincmd.ErrConflict
		}
		view, err := s.installedViewLocked(ctx, observed, token)
		if err != nil {
			return nil, err
		}
		result = append(result, view)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

// ManagementDetail inspects retained content even when its plugin is disabled.
func (s *Service) ManagementDetail(ctx context.Context, name string, a plugincmd.Authority) (plugincmd.PluginDetail, error) {
	if err := s.managementAuthority(ctx, a); err != nil {
		return plugincmd.PluginDetail{}, err
	}
	unlock := s.lockOwner()
	defer unlock()
	if err := s.managementAuthority(ctx, a); err != nil {
		return plugincmd.PluginDetail{}, err
	}
	return s.detailLocked(ctx, name)
}

// InstalledDetail reads retained managed content, including an accepted pending removal.
func (s *Service) InstalledDetail(ctx context.Context, name string) (plugincmd.PluginDetail, error) {
	if s.managed == nil {
		return plugincmd.PluginDetail{}, plugincmd.ErrUnavailable
	}
	unlock := s.lockOwner()
	defer unlock()
	detail, err := s.detailLocked(ctx, name)
	detail.ExpectedState = ""
	return detail, err
}

func (s *Service) detailLocked(ctx context.Context, name string) (plugincmd.PluginDetail, error) {
	observed, token, err := s.pluginObservationLocked(ctx, name)
	if err != nil {
		return plugincmd.PluginDetail{}, boundedPluginError(err)
	}
	sourceInstall := observed.Install
	var view plugincmd.InstalledView
	if sourceInstall == nil {
		// A committed remove may still await publication. Reopen can inspect its
		// retained package without representing it as an installed selection.
		for _, intent := range observed.Pending {
			if intent.Operation != "remove" {
				continue
			}
			for _, revision := range observed.Revisions {
				if revision.RevisionID != intent.FromRevisionID {
					continue
				}
				sourceInstall = &state.PluginInstallRecord{PluginID: name, ActiveRevisionID: revision.RevisionID, Version: revision.Version, Description: revision.Description, CapabilityJSON: revision.CapabilityJSON}
			}
		}
		if sourceInstall == nil {
			return plugincmd.PluginDetail{}, plugincmd.ErrNotFound
		}
		view = plugincmd.InstalledView{Description: sourceInstall.Description, Removed: true, RecoveryPending: true, ExpectedState: token, PluginStatus: plugincmd.PluginStatus{Name: name, Version: sourceInstall.Version, Revision: sourceInstall.ActiveRevisionID}}
		if json.Unmarshal([]byte(sourceInstall.CapabilityJSON), &view.Capabilities) != nil {
			return plugincmd.PluginDetail{}, plugincmd.ErrUnavailable
		}
	} else {
		view, err = s.installedViewLocked(ctx, observed, token)
		if err != nil {
			return plugincmd.PluginDetail{}, err
		}
	}
	detail := plugincmd.PluginDetail{InstalledView: view}

	for _, revision := range observed.Revisions {
		root, err := resolveContainedPath(s.stateDir, filepath.FromSlash(revision.RelativeRoot))
		available := false
		if err == nil {
			actual, err := s.managed.loader.InspectRevision(root)
			available = err == nil && string(actual) == revision.RevisionID
		}
		detail.Revisions = append(detail.Revisions, plugincmd.RetainedRevision{Version: revision.Version, Revision: revision.RevisionID, RetainedAt: revision.CreatedAt, Available: available, Current: !view.Removed && revision.RevisionID == view.Revision})
	}
	source, err := s.managed.loadRevision(ctx, *sourceInstall)
	if err != nil {
		detail.DeclaresBaldaExtension = false
		detail.DiagnosticCodes = append(detail.DiagnosticCodes, "revision_unavailable")
		if !view.Removed && s.management != nil {
			rows, err := s.management.RevisionHooks(ctx, name, view.Revision)
			if err != nil {
				return plugincmd.PluginDetail{}, plugincmd.ErrUnavailable
			}
			for _, row := range rows {
				recent, err := s.management.RecentHookOutcomes(ctx, row.HookKey)
				if err != nil {
					return plugincmd.PluginDetail{}, plugincmd.ErrUnavailable
				}
				detail.Hooks = append(detail.Hooks, plugincmd.PackageHook{
					Name: row.Name, Digest: row.Digest, Enabled: row.Enabled, Version: row.Version, Recent: recent,
				})
			}
		}
		return detail, nil
	}
	if !view.Removed && s.management != nil {
		for _, descriptor := range source.Hooks {
			key := state.HookKey{PluginID: name, RevisionID: view.Revision, Name: descriptor.Name}
			approval, err := s.management.HookActivation(ctx, key)
			if err != nil {
				return plugincmd.PluginDetail{}, plugincmd.ErrUnavailable
			}
			digest := hookDigest(descriptor)
			if approval.Version != 0 && approval.Digest != digest {
				return plugincmd.PluginDetail{}, plugincmd.ErrConflict
			}
			recent, err := s.management.RecentHookOutcomes(ctx, key)
			if err != nil {
				return plugincmd.PluginDetail{}, plugincmd.ErrUnavailable
			}
			detail.Hooks = append(detail.Hooks, plugincmd.PackageHook{
				Recent: recent,
				Name: descriptor.Name, Event: descriptor.Event, Digest: digest,
				ManifestProviders: descriptor.Providers, ManifestMatcher: descriptor.Matcher, ManifestTimeout: descriptor.TimeoutSeconds,
				Version: approval.Version, Enabled: approval.Enabled, Providers: approval.Providers,
				Matcher: approval.Matcher, TimeoutSeconds: approval.TimeoutSeconds,
			})
		}
		sort.Slice(detail.Hooks, func(i, j int) bool { return detail.Hooks[i].Name < detail.Hooks[j].Name })
	}
	for _, command := range source.Commands {
		detail.Commands = append(detail.Commands, plugincmd.Contribution{Name: command.Name, Description: command.Description})
	}
	for _, skill := range source.Skills {
		detail.Skills = append(detail.Skills, plugincmd.Contribution{Name: skill.Name, Description: skill.Description})
	}
	for _, server := range source.MCPServers {
		detail.MCPServers = append(detail.MCPServers, plugincmd.Contribution{Name: server.Name, Transport: server.Transport})
	}
	for _, diagnostic := range source.Diagnostics {
		detail.DiagnosticCodes = append(detail.DiagnosticCodes, diagnostic.Code)
	}
	sort.Slice(detail.Commands, func(i, j int) bool { return detail.Commands[i].Name < detail.Commands[j].Name })
	sort.Slice(detail.Skills, func(i, j int) bool { return detail.Skills[i].Name < detail.Skills[j].Name })
	sort.Slice(detail.MCPServers, func(i, j int) bool { return detail.MCPServers[i].Name < detail.MCPServers[j].Name })
	sort.Strings(detail.DiagnosticCodes)
	return detail, nil
}

func (s *Service) installedViewLocked(ctx context.Context, observed state.PluginObservation, token string) (plugincmd.InstalledView, error) {
	install := observed.Install
	var capabilities plugincmd.CapabilitySummary
	if json.Unmarshal([]byte(install.CapabilityJSON), &capabilities) != nil {
		return plugincmd.InstalledView{}, plugincmd.ErrUnavailable
	}
	view := plugincmd.InstalledView{Description: install.Description, PluginStatus: plugincmd.PluginStatus{Name: install.PluginID, Version: install.Version, Marketplace: install.OriginMarketplace, Revision: install.ActiveRevisionID, Enabled: install.Enabled, Capabilities: capabilities}, ExpectedState: token, RecoveryPending: len(observed.Pending) > 0}
	// Origin describes proof availability, never the private package path.
	view.Origin = "Locked"
	if install.OriginMarketplace == originUnknown {
		view.Origin = "Unverified"
	}
	selected, err := s.resolveManagementCandidateLocked(ctx, observed, "", false)
	if err == nil {
		_, root, err := s.candidateIdentity(selected.source, selected.candidate)
		if err == nil {
			info, err := os.Stat(filepath.Join(root, filepath.FromSlash(selected.candidate.RelativePath)))
			view.OriginAvailable = err == nil && info.IsDir()
		}
	}
	if pkg, err := s.managed.loadRevisionPackage(ctx, *install); err != nil {
		view.Drifted = true
	} else {
		view.DeclaresBaldaExtension = pkg.DeclaresBaldaExtension
	}
	return view, nil
}
