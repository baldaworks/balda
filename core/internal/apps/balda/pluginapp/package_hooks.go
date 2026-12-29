package pluginapp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/google/uuid"
)

// HookReview is an exact revision approval candidate without filesystem paths or arguments.
type HookReview struct {
	Activation        state.HookActivation
	ExpectedState     string
	Event             string
	ManifestProviders []string
	ManifestMatcher   string
	ManifestTimeout   int
}

// ReviewHook independently reloads the retained package rather than trusting a browser descriptor.
func (s *Service) ReviewHook(ctx context.Context, auth plugincmd.Authority, key state.HookKey) (HookReview, error) {
	if err := s.managementAuthority(ctx, auth); err != nil {
		return HookReview{}, err
	}
	observed, err := s.management.ObservePlugin(ctx, key.PluginID)
	if err != nil {
		return HookReview{}, err
	}
	a, err := s.management.HookActivation(ctx, key)
	if err != nil {
		return HookReview{}, err
	}
	d, _, err := s.hookDescriptor(ctx, key)
	if err != nil {
		return HookReview{}, err
	}
	digest := hookDigest(d)
	if a.Version != 0 && a.Digest != digest {
		return HookReview{}, plugincmd.ErrConflict
	}
	a.Digest = digest
	if err := s.managementAuthority(ctx, auth); err != nil {
		return HookReview{}, err
	}
	return HookReview{
		Activation: a, ExpectedState: observed.Token(), Event: d.Event,
		ManifestProviders: d.Providers, ManifestMatcher: d.Matcher, ManifestTimeout: d.TimeoutSeconds,
	}, nil
}

// ChangeHook accepts approve, disable or revoke. Only approval needs readable package bytes.
func (s *Service) ChangeHook(ctx context.Context, auth plugincmd.Authority, action, expected string, a state.HookActivation) error {
	if err := s.managementAuthority(ctx, auth); err != nil {
		return err
	}
	switch action {
	case "approve":
		d, root, err := s.hookDescriptor(ctx, a.HookKey)
		if err != nil {
			return err
		}
		if _, err = effectiveHook(root, d, a); err != nil {
			return err
		}
	case "disable", "revoke":
		if a.Version < 1 {
			return plugincmd.ErrInvalid
		}
	default:
		return plugincmd.ErrInvalid
	}
	auth.At = time.Now().UTC()
	return s.management.CommitHookActivation(ctx, state.HookActivationMutation{
		Authority: auth, AuditID: uuid.NewString(), ExpectedState: expected, Action: action, Activation: a,
	})
}

func (s *Service) hookDescriptor(ctx context.Context, key state.HookKey) (runtimecatalogcmd.HookDescriptor, string, error) {
	var zero runtimecatalogcmd.HookDescriptor
	if s.managed == nil {
		return zero, "", plugincmd.ErrUnavailable
	}
	rev, ok, err := s.managed.store.GetPluginRevision(ctx, key.PluginID, key.RevisionID)
	if err != nil || !ok {
		return zero, "", plugincmd.ErrUnavailable
	}
	root, err := resolveContainedPath(s.stateDir, filepath.FromSlash(rev.RelativeRoot))
	if err != nil {
		return zero, "", plugincmd.ErrUnavailable
	}
	pkg, err := s.managed.loader.LoadPluginPackage(root)
	if err != nil || string(pkg.Source.Descriptor.Revision) != key.RevisionID {
		return zero, "", plugincmd.ErrConflict
	}
	for _, d := range pkg.Source.Hooks {
		if d.Name == key.Name && string(d.Revision) == key.RevisionID {
			return d, root, nil
		}
	}
	return zero, "", plugincmd.ErrInvalid
}

func hookDigest(d runtimecatalogcmd.HookDescriptor) string {
	raw, _ := json.Marshal(d)
	return plugincmd.Digest(string(raw))
}

func effectiveHook(root string, d runtimecatalogcmd.HookDescriptor, a state.HookActivation) (hookcmd.EffectiveDefinition, error) {
	var zero hookcmd.EffectiveDefinition
	if a.Digest != hookDigest(d) || a.Name != d.Name || string(d.Revision) != a.RevisionID {
		return zero, plugincmd.ErrConflict
	}
	if len(a.Matcher) > 256 || strings.ContainsRune(a.Matcher, 0) || len(a.Providers) > 32 || a.TimeoutSeconds < 0 || (d.TimeoutSeconds > 0 && a.TimeoutSeconds > d.TimeoutSeconds) {
		return zero, plugincmd.ErrInvalid
	}
	if _, err := regexp.Compile(a.Matcher); err != nil {
		return zero, plugincmd.ErrInvalid
	}
	scope := d.Providers
	if len(a.Providers) > 0 {
		for i, p := range a.Providers {
			if p == "" || strings.ContainsRune(p, 0) || len(p) > 128 || strings.TrimSpace(p) != p || slices.Contains(a.Providers[:i], p) || (len(scope) > 0 && !slices.Contains(scope, p)) {
				return zero, plugincmd.ErrInvalid
			}
		}
		scope = a.Providers
	}
	timeout := d.TimeoutSeconds
	if a.TimeoutSeconds > 0 {
		timeout = a.TimeoutSeconds
	}
	command, err := resolveContainedPath(root, filepath.FromSlash(d.Executable))
	if err != nil {
		return zero, plugincmd.ErrUnavailable
	}
	def := hookcmd.Definition{
		Name: d.Name, Enabled: true, Event: hookcmd.EventName(d.Event), Command: command,
		Args: slices.Clone(d.Args), Matcher: d.Matcher, TimeoutSeconds: timeout,
	}
	if def.Validate() != nil {
		return zero, plugincmd.ErrInvalid
	}
	return hookcmd.EffectiveDefinition{
		ID: "plugin/" + a.PluginID + "/" + d.Name, PluginID: a.PluginID, PluginRevision: a.RevisionID,
		Definition: def, Providers: slices.Clone(scope), AdditionalMatcher: a.Matcher,
		ApprovalVersion: a.Version, DescriptorDigest: a.Digest,
	}, nil
}

// ManagedHookReader supplies the separately administered definitions.
type ManagedHookReader interface {
	LoadExecutionSnapshot(ctx context.Context) (hookcmd.ExecutionSnapshot, error)
}

// HookReader combines the managed reader with currently eligible plugin revisions.
type HookReader struct {
	managed ManagedHookReader
	service *Service
	hookcmd.ExecutionAudit
}

// NewHookReader binds the package policy and audit store to the runner snapshot port.
func (s *Service) NewHookReader(managed ManagedHookReader) *HookReader {
	return &HookReader{managed: managed, service: s, ExecutionAudit: s.management}
}

// LoadExecutionSnapshot reads approval and installation with one joined statement.
// The audit reservation rechecks eligibility before any executable starts.
func (r *HookReader) LoadExecutionSnapshot(ctx context.Context) (hookcmd.ExecutionSnapshot, error) {
	var zero hookcmd.ExecutionSnapshot
	if r.managed == nil || r.service.management == nil {
		return zero, hookcmd.ErrUnavailable
	}
	snapshot, err := r.managed.LoadExecutionSnapshot(ctx)
	if err != nil {
		return zero, err
	}
	rows, err := r.service.management.EligibleHooks(ctx)
	if err != nil {
		return zero, hookcmd.ErrUnavailable
	}
	for _, a := range rows {
		d, root, err := r.service.hookDescriptor(ctx, a.HookKey)
		if err != nil {
			return zero, hookcmd.ErrUnavailable
		}
		effective, err := effectiveHook(root, d, a)
		if err != nil {
			return zero, hookcmd.ErrUnavailable
		}
		snapshot.Definitions = append(snapshot.Definitions, effective)
	}
	return snapshot, nil
}
