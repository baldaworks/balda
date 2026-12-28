package backoffice

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

// MCPOperations is Backoffice's port to host-owned MCP management. Definition
// validation, durable authority fences and readiness policy remain with the host.
type MCPOperations interface {
	InventoryByScope(ctx context.Context, scope mcpcmd.InventoryScope) ([]mcpcmd.Item, error)
	Get(ctx context.Context, connectionID string) (mcpcmd.Item, error)
	ProviderIDs(ctx context.Context) ([]string, error)
	Create(ctx context.Context, request mcpcmd.CreateDefinition) (mcpcmd.Item, error)
	Update(ctx context.Context, request mcpcmd.UpdateDefinition) (mcpcmd.Item, error)
	SetEnabled(ctx context.Context, request mcpcmd.ChangeSelection) (mcpcmd.Item, error)
	Delete(ctx context.Context, request mcpcmd.ChangeSelection) (mcpcmd.Item, error)
	Probe(ctx context.Context, request mcpcmd.CreateDefinition) (mcpcmd.Item, error)
	ProbeUpdate(ctx context.Context, request mcpcmd.UpdateDefinition) (mcpcmd.Item, error)
	DiagnoseCurrent(ctx context.Context, connectionID string, authority mcpcmd.Authority) (mcpcmd.DiagnosticResult, error)
}

// ConfigureMCPOperations wires the host use case before the listener starts.
func (r *Runtime) ConfigureMCPOperations(operations MCPOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("MCP operations must be configured before Backoffice start")
	}
	r.mcp = operations
	return nil
}

func mcpVersion(form url.Values) (uint64, error) {
	version, err := strconv.ParseUint(form.Get("expected_version"), 10, 64)
	if err != nil || version == 0 {
		return 0, mcpcmd.ErrInvalid
	}
	return version, nil
}

func parseMCPDefinition(form url.Values) (mcpcmd.Definition, mcpcmd.ValueEdits, error) {
	definition := mcpcmd.Definition{Transport: mcpcmd.Transport(form.Get("transport")), Command: form.Get("command"), Directory: form.Get("directory"), Args: mcpLines(form.Get("args")), URL: form.Get("url"), Targets: mcpcmd.Targets{All: form.Get("targets_all") == checkedFormValue, Providers: form["provider"]}}
	env, err := parseMCPValues(form, "env")
	if err != nil {
		return definition, mcpcmd.ValueEdits{}, err
	}
	headers, err := parseMCPValues(form, "header")
	if err != nil {
		return definition, mcpcmd.ValueEdits{}, err
	}
	return definition, mcpcmd.ValueEdits{Env: env, Headers: headers}, nil
}

func mcpLines(value string) []string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	if value == "" {
		return nil
	}
	return strings.Split(value, "\n")
}
func parseMCPValues(form url.Values, prefix string) (map[string]mcpcmd.ValueEdit, error) {
	keys, kinds, operations, values := form[prefix+"_key"], form[prefix+"_kind"], form[prefix+"_operation"], form[prefix+"_value"]
	if len(keys) > 258 || len(kinds) != len(keys) || len(operations) != len(keys) || len(values) != len(keys) {
		return nil, mcpcmd.ErrInvalid
	}
	edits := make(map[string]mcpcmd.ValueEdit, len(keys))
	for i, key := range keys {
		if key == "" {
			if values[i] != "" {
				return nil, mcpcmd.ErrInvalid
			}
			continue
		}
		if _, duplicate := edits[key]; duplicate {
			return nil, mcpcmd.ErrInvalid
		}
		operation := mcpcmd.ValueOperation(operations[i])
		kind := mcpcmd.ValueKind(kinds[i])
		if operation != mcpcmd.ValueKeep && operation != mcpcmd.ValueSet && operation != mcpcmd.ValueRemove {
			return nil, mcpcmd.ErrInvalid
		}
		if kind != mcpcmd.ValueLiteral && kind != mcpcmd.ValueProtected && kind != mcpcmd.ValueEnvironment {
			return nil, mcpcmd.ErrInvalid
		}
		if operation != mcpcmd.ValueSet && values[i] != "" {
			return nil, mcpcmd.ErrInvalid
		}
		edits[key] = mcpcmd.ValueEdit{Operation: operation, Kind: kind, Value: values[i]}
	}
	return edits, nil
}
