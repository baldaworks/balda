package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/runtime/v2/agentfactory"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
)

// SSHAccess resolves the login directory and opens a fresh stream. Endpoint
// details and credentials stay behind this port.
type SSHAccess interface {
	WorkingDirectory(ctx context.Context, id string) (string, error)
	Dial(ctx context.Context, id, cwd string, target acplaunch.Target) (io.ReadWriteCloser, error)
}

// SSHRuntime carries the deployment's finite startup budget and access service.
type SSHRuntime struct {
	Access         SSHAccess
	StartupTimeout time.Duration
}

type sshProductFactory interface {
	CheckSSHPolicy(ctx context.Context, providerID string) error
	BuildSSHProduct(ctx context.Context, request agentfactory.BuildRequest, driver string, remaining time.Duration) (*RuntimeProduct, error)
}

type sshBinding struct {
	transport providers.SSHTransport
	binding   providers.Binding
	service   *providers.Service
	factory   sshProductFactory
}

// ErrSSHLocalPolicy identifies an explicit requirement that cannot be satisfied
// by a remote agent without granting access to Core-local capabilities.
var ErrSSHLocalPolicy = errors.New("SSH provider cannot use required local tools or instructions")

var ErrSSHWorkspace = errors.New("SSH provider cannot access the local project workspace")

func (b *Builder) withSSH(ctx context.Context, service *providers.Service, binding providers.Binding, transport providers.SSHTransport) (*Builder, error) {
	if b == nil || b.sshRuntime.Access == nil || b.sshRuntime.StartupTimeout <= 0 || service == nil {
		return nil, ErrProviderUnavailable
	}
	if b.workspaceEnabled {
		return nil, ErrSSHWorkspace
	}
	factory, ok := b.scopedFactory.(sshProductFactory)
	if !ok {
		return nil, ErrProviderUnavailable
	}
	// ACP v3 expands state and artifact placeholders in instructions. Allow
	// only the remote cwd, never arbitrary reads from the local ADK session.
	if strings.ContainsAny(strings.ReplaceAll(b.baldaGlobalInstruction, "{cwd}", ""), "{}") {
		return nil, ErrSSHLocalPolicy
	}
	if err := factory.CheckSSHPolicy(ctx, transport.ProviderID); err != nil {
		return nil, err
	}
	// Construct a minimal builder. No local launch path, capability defaults,
	// tool hooks, instruction contributors or host paths cross this boundary.
	return &Builder{
		sshRuntime: b.sshRuntime, sessionSvc: b.sessionSvc,
		baldaGlobalInstruction: b.baldaGlobalInstruction,
		ssh:                    &sshBinding{transport: transport, binding: binding, service: service, factory: factory},
	}, nil
}

func (s *sshBinding) verify(ctx context.Context) error {
	compiled, err := s.service.Restore(ctx, s.binding)
	if err != nil {
		return ErrProviderUnavailable
	}
	current, ok := compiled.SSH(s.transport.ProviderID)
	if !ok || current != s.transport {
		return ErrProviderUnavailable
	}
	return s.factory.CheckSSHPolicy(ctx, s.transport.ProviderID)
}

// sshAgentName is an injective, ADK-safe encoding of the public owner tuple.
func sshAgentName(t providers.SSHTransport) string {
	ids, _ := json.Marshal([3]string{t.ProviderID, t.RevisionID, t.ConnectionID})
	return "ssh_" + hex.EncodeToString(ids)
}

func (b *Builder) buildSSHRuntime(providerID string, modelOverride *string) (*BuiltRuntime, error) {
	s := b.ssh
	t := s.transport
	if t.ProviderID != providerID || modelOverride != nil && strings.TrimSpace(*modelOverride) == "" {
		return nil, ErrProviderUnavailable
	}
	name := sshAgentName(t)
	const description = "Remote ACP agent"
	const instruction = "Your working directory is {cwd}. Use only tools available on the remote host."
	model := ""
	if modelOverride != nil {
		model = strings.TrimSpace(*modelOverride)
		modelOverride = &model
	}
	directory := func(ctx context.Context) (string, error) {
		return b.sshRuntime.Access.WorkingDirectory(ctx, t.ConnectionID)
	}
	build := func(lifetime context.Context, cwd string, remaining time.Duration, wrapDial func(acpagent.DialFunc) acpagent.DialFunc, confirmed string) (*RuntimeProduct, error) {
		// ACP control attaches new sessions with literal instructions. Resolve
		// the trusted placeholder here for both model reads and turns, and
		// prevent the turn path from interpreting the path as another template.
		if strings.ContainsAny(cwd, "{}") {
			return nil, ErrSSHLocalPolicy
		}
		desired := modelOverride
		if confirmed != "" {
			desired = &confirmed
		}
		dial := wrapDial(func(ctx context.Context) (io.ReadWriteCloser, error) {
			if err := s.verify(ctx); err != nil {
				return nil, err
			}
			return b.sshRuntime.Access.Dial(ctx, t.ConnectionID, cwd, acplaunch.Target{Driver: t.DriverType, BinaryPath: t.BinaryPath, RegistryID: t.RegistryID})
		})
		return s.factory.BuildSSHProduct(lifetime, agentfactory.BuildRequest{
			AgentID: t.ProviderID, Name: name, Description: description,
			ACPOptions:        b.acpOptions,
			Instruction:       strings.ReplaceAll(instruction, "{cwd}", cwd),
			GlobalInstruction: strings.ReplaceAll(b.baldaGlobalInstruction, "{cwd}", cwd),
			WorkingDirectory:  cwd,
			ACPDial:           dial, ModelOverride: desired,
		}, t.DriverType, remaining)
	}
	product, err := newSSHProduct(name, description, b.sshRuntime.StartupTimeout, s.verify, directory, build)
	if err != nil {
		return nil, err
	}
	return b.runtimeFromProduct(product, model, ToolHookScope{})
}
