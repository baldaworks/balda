package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// Selection describes configuration only. No external availability check is made.
type Selection struct {
	ID          string
	Unavailable bool
}

func (s *Service) selection(state State) Selection {
	id := state.DefaultID
	_, configured := s.configured[id]
	record := findRecord(state.Records, id)
	return Selection{ID: id, Unavailable: id != "" && !configured && (record == nil || record.Deleted || !record.Enabled)}
}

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

// DefaultID is for display and routing hints only. Executions use CompileDefault
// so that the selection and all managed revisions come from the same read.
func (s *Service) DefaultID(ctx context.Context, legacy string) (string, error) {
	state, err := s.store.Read(ctx)
	if err != nil {
		return "", err
	}
	return state.defaultID(legacy), nil
}

func (state State) defaultID(legacy string) string {
	if !state.DefaultImported && state.DefaultID == "" {
		return legacy
	}
	return state.DefaultID
}

func (s *Service) CompileDefault(ctx context.Context, legacy string) (Compiled, error) {
	state, err := s.store.Read(ctx)
	if err != nil {
		return Compiled{}, err
	}
	id := state.defaultID(legacy)
	if id == "" {
		return Compiled{}, ErrUnavailable
	}
	return s.compileAvailable(ctx, id, state, nil)
}

// ImportDefault consumes the effective legacy setting once. Never infer a
// preference from iteration order or start an agent during initialization.
func (s *Service) ImportDefault(ctx context.Context, legacy string) error {
	for {
		state, err := s.store.Read(ctx)
		if err != nil {
			return err
		}
		id := state.DefaultID
		if id == "" && !state.DefaultImported {
			id = strings.TrimSpace(legacy)
		}
		if id == "" {
			id = s.soleProvider(state)
		}
		if state.DefaultImported && (state.DefaultID != "" || id == "") {
			return nil
		}
		audit := defaultAudit(usercmd.AuditEvent{ID: s.newID(), OccurredAt: s.now().UTC(), Source: "bootstrap"}, state.DefaultID, id)
		if id == "" {
			audit.TargetID = "default-provider"
		}
		_, err = s.store.Apply(ctx, Mutation{ExpectedVersion: state.Version, DefaultID: id, MarkImported: true, Audit: audit})
		if !errors.Is(err, ErrConflict) {
			return err
		}
	}
}

func (s *Service) soleProvider(state State) string {
	var id string
	for key := range s.configured {
		if id != "" {
			return ""
		}
		id = key
	}
	for _, r := range state.Records {
		if r.Enabled && !r.Deleted {
			if id != "" {
				return ""
			}
			id = r.ID
		}
	}
	return id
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

// ProviderSelection checks a proposed selection without probing the agent.
func (s *Service) ProviderSelection(ctx context.Context, id string) (assigned, selectable bool, err error) {
	state, err := s.store.Read(ctx)
	if err != nil {
		return false, false, err
	}
	_, configured := s.configured[id]
	record := findRecord(state.Records, id)
	return state.DefaultID != "", configured || (record != nil && record.Enabled && !record.Deleted), nil
}
