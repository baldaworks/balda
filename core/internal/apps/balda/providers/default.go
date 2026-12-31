package providers

import (
	"context"
	"fmt"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// SetDefault selects a root without editing its definition or probing the agent.
func (s *Service) SetDefault(ctx context.Context, expected StateVersion, id string, audit usercmd.AuditEvent) (State, error) {
	if err := validateID(id); err != nil {
		return State{}, err
	}
	state, err := s.store.Read(ctx)
	if err != nil {
		return State{}, err
	}
	if state.Version != expected {
		return State{}, ErrConflict
	}
	if _, err := s.compileAvailable(ctx, id, state, nil); err != nil {
		return State{}, err
	}
	if state.DefaultID == id {
		return state, nil
	}
	return s.store.Apply(ctx, Mutation{
		ExpectedVersion: expected, DefaultID: id, Audit: defaultAudit(audit, state.DefaultID, id),
	})
}

func (s *Service) applyRecord(ctx context.Context, state State, record Record, revision *Revision, audit usercmd.AuditEvent) (State, error) {
	m := Mutation{ExpectedVersion: state.Version, Record: record, Revision: revision, Audit: providerAudit(audit, record.ID)}
	if state.DefaultID == "" && record.Enabled && len(s.configured) == 0 && !hasEnabledRecord(state) {
		m.DefaultID = record.ID
		m.Audit = defaultAudit(audit, "", record.ID)
	}
	return s.store.Apply(ctx, m)
}

func hasEnabledRecord(state State) bool {
	for _, r := range state.Records {
		if r.Enabled && !r.Deleted {
			return true
		}
	}
	return false
}

func defaultAudit(event usercmd.AuditEvent, from, to string) usercmd.AuditEvent {
	event.Reason = fmt.Sprintf("default provider: %q -> %q", from, to)
	return providerAudit(event, to)
}
