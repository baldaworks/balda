package session

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/runtime/v2/agentproduct"
)

// ProviderCapabilities samples one already active binding without opening a
// session. Retained revisions and pool members cannot speak for another root.
func (m *Manager) ProviderCapabilities(ctx context.Context, entry providers.Entry) providers.Capabilities {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	m.mu.RLock()
	keys := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		keys = append(keys, id)
	}
	m.mu.RUnlock()
	slices.Sort(keys)
	for _, id := range keys {
		if ctx.Err() != nil {
			return providers.Capabilities{Status: "unavailable"}
		}
		topic := m.activeTopicSession(id)
		if topic == nil {
			continue
		}
		lease, err := topic.AcquireRuntime()
		if err != nil {
			continue
		}
		var binding providers.Binding
		if json.Unmarshal([]byte(lease.ProviderBindingJSON()), &binding) != nil ||
			binding.RootProviderID != entry.ProviderID || !slices.Contains(binding.Entries, entry) {
			lease.Release()
			continue
		}
		result := inspectCapabilities(ctx, lease)
		lease.Release()
		return result
	}
	return providers.Capabilities{Status: "inactive"}
}

func inspectCapabilities(ctx context.Context, lease *RuntimeLease) providers.Capabilities {
	controller := lease.slot.value.runtime.ModelController
	if controller == nil {
		return providers.Capabilities{Status: "unsupported"}
	}
	snapshot := controller.InspectSessionControl(ctx, runtimeIdentity(lease.slot.value))
	if snapshot.Status == agentproduct.ControlUnsupported {
		return providers.Capabilities{Status: "unsupported"}
	}
	options, _, _, ok := normalizeInspectionSnapshot(snapshot)
	if !ok || ctx.Err() != nil {
		return providers.Capabilities{Status: "unavailable"}
	}
	out := providers.Capabilities{Status: "ready", FastForward: snapshot.FastForwardSupport}
	for _, option := range options {
		out.Models = append(out.Models, option.ID)
	}
	return out
}
