package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/google/uuid"
)

// SSHTransport describes a single managed agent. Only the SSH connection
// service can resolve ConnectionID to an endpoint and credentials.
type SSHTransport struct {
	RegistryID   string
	BinaryPath   string
	ProviderID   string
	RevisionID   string
	DriverType   string
	ConnectionID string
}

// SSH returns transport information only for the exact compiled provider.
// An SSH graph never contains a locally executable config.
func (c Compiled) SSH(providerID string) (SSHTransport, bool) {
	if c.ssh == nil || c.ssh.ProviderID != providerID {
		return SSHTransport{}, false
	}
	return *c.ssh, true
}

// EffectiveBinaryPath preserves the original PATH lookup for pre-npx SSH revisions.
func (r Revision) EffectiveBinaryPath() string {
	if (r.FormatVersion == StorageFormatVersionSSH || r.FormatVersion == StorageFormatVersionSSHOptions) && acplaunch.UsesNPX(r.DriverType) {
		return acplaunch.InstalledCommand(r.DriverType)[0]
	}
	return r.Definition.BinaryPath
}

// SupportsSSH lists ACP presets that can run on a remote host.
func SupportsSSH(driver string) bool {
	return len(acplaunch.InstalledCommand(driver)) != 0 || driver == agentconfig.AgentTypeGenericACP
}

// ValidateRevisionTransport checks both new writes and exact historical reads.
// Options are stored separately from the strictly limited remote configuration.
func ValidateRevisionTransport(revision Revision) error {
	def := revision.Definition
	hasOptions := revision.FormatVersion == StorageFormatVersionOptions || revision.FormatVersion == StorageFormatVersionSSHOptions
	binary := revision.FormatVersion == StorageFormatVersionBinary || revision.FormatVersion == StorageFormatVersionSSHBinary
	if binary != (def.BinaryPath != "") || !acplaunch.ValidPath(revision.DriverType, def.BinaryPath, revision.remote()) {
		return ErrInvalid
	}
	if revision.FormatVersion == StorageFormatVersionSSHNPX && !acplaunch.UsesNPX(revision.DriverType) {
		return ErrInvalid
	}
	if binary || revision.FormatVersion == StorageFormatVersionSSHNPX {
		hasOptions = len(def.Options) > 0
		if def.Config.Type != revision.DriverType || rejectExplicitCommand(def.Config) != nil {
			return ErrInvalid
		}
	}
	if hasOptions != (len(def.Options) > 0) {
		return ErrInvalid
	}
	if hasOptions {
		if def.Config.Type != revision.DriverType {
			return ErrInvalid
		}
		if err := validateOptions(revision.DriverType, def.Options); err != nil {
			return err
		}
	}
	if (revision.FormatVersion == StorageFormatVersion || revision.FormatVersion == StorageFormatVersionOptions || revision.FormatVersion == StorageFormatVersionBinary) && def.SSHConnectionID == "" {
		return nil
	}
	if !revision.remote() || !SupportsSSH(revision.DriverType) {
		return fmt.Errorf("%w: unsupported SSH provider type or format", ErrInvalid)
	}
	id, err := uuid.Parse(def.SSHConnectionID)
	if err != nil || id == uuid.Nil || id.String() != def.SSHConnectionID {
		return fmt.Errorf("%w: invalid SSH connection ID", ErrInvalid)
	}
	if def.HasAPIKey || len(def.EnvironmentNames) != 0 || len(revision.ProtectedValues) != 0 || def.Reproducible {
		return fmt.Errorf("%w: invalid SSH provider metadata", ErrInvalid)
	}
	registryID := registryIdentity(def.Config)
	if !(acplaunch.Target{Driver: revision.DriverType, RegistryID: registryID}).ValidRegistry() {
		return ErrInvalid
	}
	if registryID == "" && reflect.DeepEqual(def.Config, agentconfig.Config{Type: revision.DriverType}) {
		return nil
	}
	minimal, _ := acplaunch.Config(revision.DriverType, registryID)
	if !reflect.DeepEqual(def.Config, minimal) {
		return fmt.Errorf("%w: SSH providers accept only a driver and connection", ErrInvalid)
	}
	return nil
}

func (s *Service) makeSSHRevision(ctx context.Context, change Change, contract uint32) (Revision, error) {
	if change.Protected.APIKey != nil || change.Protected.Environment != nil {
		return Revision{}, fmt.Errorf("%w: SSH providers do not accept provider secrets", ErrInvalid)
	}
	revision := Revision{
		ID: s.newID(), ProviderID: change.ID, DriverType: change.Config.Type, ContractVersion: contract,
		FormatVersion: StorageFormatVersionSSH, CreatedAt: s.now().UTC(),
		Definition: Definition{Config: change.Config, SSHConnectionID: change.SSHConnectionID},
	}
	revision.setOptions(change.Options)
	revision.setBinary(change.BinaryPath)
	if change.BinaryPath == "" && acplaunch.UsesNPX(revision.DriverType) {
		revision.FormatVersion = StorageFormatVersionSSHNPX
	}
	if err := ValidateRevisionTransport(revision); err != nil {
		return Revision{}, err
	}
	// Persist a single canonical shape without local command defaults.
	if change.Config.RegistryACP == nil {
		revision.Definition.Config = agentconfig.Config{Type: revision.DriverType}
	}
	ok, err := s.store.HasSSHConnection(ctx, change.SSHConnectionID)
	if err != nil {
		return Revision{}, err
	}
	if !ok {
		return Revision{}, fmt.Errorf("%w: unknown SSH connection", ErrInvalid)
	}
	return revision, nil
}

func (s *Service) compileAvailable(ctx context.Context, root string, state State, exact *Binding) (Compiled, error) {
	compiled, err := s.compile(root, state, exact)
	if err != nil {
		return Compiled{}, err
	}
	if transport, remote := compiled.SSH(root); remote {
		ok, err := s.store.HasSSHConnection(ctx, transport.ConnectionID)
		if err != nil || !ok {
			return Compiled{}, ErrUnavailable
		}
	}
	return compiled, nil
}

// CheckRestoreFallback restricts automatic fresh-session recovery to local
// graphs on both sides. Inspect only the transport of the saved revisions.
// A missing driver, retired secret or changed configured definition can still
// use ADR 0002's local fallback. An unknown transport cannot.
func (s *Service) CheckRestoreFallback(ctx context.Context, previous string, target Compiled) error {
	if target.ssh != nil {
		return ErrUnavailable
	}
	if previous == "" {
		return nil
	}
	var binding Binding
	if json.Unmarshal([]byte(previous), &binding) != nil || validateBinding(binding) != nil {
		return ErrUnavailable
	}
	refs := managedRevisionRefs(binding)
	if len(refs) == 0 {
		return nil
	}
	revisions, err := s.store.Revisions(ctx, refs)
	if err != nil {
		return ErrUnavailable
	}
	for _, ref := range refs {
		revision := findRevision(revisions, ref.ProviderID, ref.RevisionID)
		if revision == nil || revision.remote() || ValidateRevisionTransport(*revision) != nil {
			return ErrUnavailable
		}
	}
	return nil
}

// Check direct edges even for disabled pools. A configured pool can also
// refer to a formerly local provider that is being moved to SSH.
func (s *Service) validateSSHPools(state State) error {
	remote := make(map[string]bool)
	var pools []*agentconfig.PoolConfig
	for _, cfg := range s.configured {
		if cfg.PoolConfig != nil {
			pools = append(pools, cfg.PoolConfig)
		}
	}
	for _, record := range state.Records {
		if record.Deleted {
			continue
		}
		revision := findRevision(state.Revisions, record.ID, record.CurrentRevisionID)
		if revision == nil {
			return ErrUnavailable
		}
		if revision.remote() {
			remote[record.ID] = true
		}
		if pool := revision.Definition.Config.PoolConfig; pool != nil {
			pools = append(pools, pool)
		}
	}
	for _, pool := range pools {
		if slices.ContainsFunc(pool.Members, func(id string) bool { return remote[id] }) {
			return fmt.Errorf("%w: SSH providers cannot be pool or fallback members", ErrInvalid)
		}
	}
	return nil
}
