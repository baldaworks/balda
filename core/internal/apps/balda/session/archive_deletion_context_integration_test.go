//go:build integration

package session

import (
	"context"
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	adksession "google.golang.org/adk/v2/session"
)

type committedDeadlineService struct {
	adksession.Service
	afterDelete func()
}

func (s committedDeadlineService) Delete(ctx context.Context, r *adksession.DeleteRequest) error {
	if err := s.Service.Delete(ctx, r); err != nil {
		return err
	}
	if s.afterDelete != nil {
		s.afterDelete()
	}
	return context.DeadlineExceeded
}

func TestArchiveResetReconcilesCommittedDeadline(t *testing.T) {
	const callerCanceled = "caller canceled"
	const managerStopping = "manager stopping"
	for _, mode := range []string{"active", "persisted", callerCanceled, managerStopping} {
		t.Run(mode, func(t *testing.T) {
			f := newArchiveFixture(t)
			f.runtime.ProviderBindingJSON = `{"root_provider_id":"old"}`
			m := f.manager()
			first, err := m.EnsureSession(t.Context(), archiveInput(), "saved")
			if err != nil {
				t.Fatal(err)
			}
			event := adksession.NewEvent(t.Context(), "old-turn")
			event.Author = ensureTestAuthor
			event.Actions.StateDelta = map[string]any{"old-conversation": "old-state"}
			if err := testRuntimeService(first).AppendEvent(t.Context(), testRuntimeSession(first), event); err != nil {
				t.Fatal(err)
			}
			if _, err := f.provider.ChatArchive().Record(t.Context(), chatarchivecmd.Message{SessionID: first.GetArchiveID(), Source: "original", Role: ensureTestAuthor, Text: "retain me", ObservedAt: m.currentTime()}); err != nil {
				t.Fatal(err)
			}
			f.runtime.ProviderBindingJSON = `{"root_provider_id":"current"}`
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			svc := committedDeadlineService{Service: testRuntimeService(first), afterDelete: func() {
				if mode == callerCanceled {
					cancel()
				}
				if mode == managerStopping {
					m.stopping.Store(true)
				}
			}}
			first.runtime.value.runtime.SessionSvc = svc
			if mode == "persisted" {
				m = f.manager()
				f.runtime.SessionSvc = svc
			}
			err = m.ResetSession(ctx, archiveInput().Locator)
			switch mode {
			case callerCanceled:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("reset=%v, want cancellation", err)
				}
			case managerStopping:
				if !errors.Is(err, errManagerStopping) {
					t.Fatalf("reset=%v, want stopping", err)
				}
			default:
				if err != nil {
					t.Fatalf("reset=%v", err)
				}
			}
			old, err := f.provider.ChatArchive().Get(t.Context(), first.GetArchiveID())
			if err != nil || old.Status != chatarchivecmd.StatusEnded {
				t.Fatalf("old archive=%#v, %v", old, err)
			}
			messages, err := f.provider.ChatArchive().Messages(t.Context(), first.GetArchiveID(), 0, 100)
			if err != nil || len(messages) != 1 || messages[0].Text != "retain me" {
				t.Fatalf("messages=%#v, %v", messages, err)
			}
			next, err := m.EnsureSession(ctx, archiveInput(), "saved")
			if mode == callerCanceled || mode == managerStopping {
				if err == nil || f.builder.freshCalls != 1 {
					t.Fatalf("replacement exposed: %p, %v; fresh calls=%d", next, err, f.builder.freshCalls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if next.GetArchiveID() == first.GetArchiveID() || next.GetAgentSessionID() != first.GetAgentSessionID() || f.builder.freshCalls != 2 {
				t.Fatal("reset did not create exactly one fresh lifetime at same routing identity")
			}
			// Fresh archive activation may record its own epoch event.
			for i := 0; i < testRuntimeSession(next).Events().Len(); i++ {
				if testRuntimeSession(next).Events().At(i).ID == event.ID {
					t.Fatal("fresh session retained predecessor event")
				}
			}
			if _, err := testRuntimeSession(next).State().Get("old-conversation"); err == nil {
				t.Fatal("fresh session retained predecessor state")
			}
			if next.runtime.value.runtime.ProviderBindingJSON != f.runtime.ProviderBindingJSON || next.runtime.value.runtime.ProviderBindingJSON == first.runtime.value.runtime.ProviderBindingJSON {
				t.Fatalf("fresh provider binding=%s, old=%s", next.runtime.value.runtime.ProviderBindingJSON, first.runtime.value.runtime.ProviderBindingJSON)
			}
		})
	}
}

func TestArchiveShutdownReconcilesCommittedDeadline(t *testing.T) {
	f := newArchiveFixture(t)
	m := f.manager()
	first, err := m.EnsureSession(t.Context(), archiveInput(), "saved")
	if err != nil {
		t.Fatal(err)
	}
	first.runtime.value.runtime.SessionSvc = committedDeadlineService{Service: testRuntimeService(first)}
	m.sessionsPersistent = false
	m.stopping.Store(true)
	m.stopAllWithContext(t.Context())
	old, err := f.provider.ChatArchive().Get(t.Context(), first.GetArchiveID())
	if err != nil || old.Status != chatarchivecmd.StatusEnded || old.EndReason != "shutdown" {
		t.Fatalf("shutdown archive=%#v, %v", old, err)
	}
	if _, err := f.provider.ChatArchive().Pending(t.Context(), "", "telegram", "10:0"); !errors.Is(err, chatarchivecmd.ErrNotFound) {
		t.Fatalf("shutdown destruction not settled: %v", err)
	}
	if !first.runtimeDeleted || !first.runtimeClosed || f.builder.freshCalls != 1 {
		t.Fatalf("shutdown deleted=%v closed=%v fresh calls=%d", first.runtimeDeleted, first.runtimeClosed, f.builder.freshCalls)
	}
}
