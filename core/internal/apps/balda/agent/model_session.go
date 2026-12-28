package agent

import (
	"encoding/json"
	"iter"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"google.golang.org/adk/v2/session"
)

// Activating an archive records readiness before the first turn. ACP v3 uses
// Events().Len() to distinguish an empty chat from a chat that cannot resume.
// Only SSH model control sees this projection. It never edits the ADK event log.
func sshModelSessionView(sess session.Session) session.Session {
	events := sess.Events()
	if events == nil || events.Len() == 0 {
		return sess
	}
	epoch, err := sess.State().Get(chatarchivecmd.EpochStateKey)
	if err != nil || epoch == nil {
		return sess
	}
	id, err := sess.State().Get(BaldaSessionIDStateKey)
	if err != nil || id == nil {
		return sess
	}
	for i := range events.Len() {
		e := events.At(i)
		if e == nil || e.Author != chatarchivecmd.ReadyStateAuthor || e.Content != nil || e.ErrorMessage != "" || e.ErrorCode != "" || e.Partial || e.InvocationID == "" {
			return sess
		}
		delta := e.Actions.StateDelta
		if len(delta) != 3 || delta[chatarchivecmd.ReadyStateKey] != e.InvocationID {
			return sess
		}
		receipt, _ := delta[chatarchivecmd.BindingStateKey].(string)
		eventEpoch, _ := delta[chatarchivecmd.EpochStateKey].(string)
		if eventEpoch == "" || eventEpoch != epoch || receipt == "" {
			return sess
		}
		if i == events.Len()-1 {
			for key, want := range delta {
				if v, err := sess.State().Get(key); err != nil || v != want {
					return sess
				}
			}
		}
		var record struct{ ArchiveID, SessionID, UserID string }
		if json.Unmarshal([]byte(receipt), &record) != nil || record.ArchiveID != epoch || record.UserID != sess.UserID() || record.SessionID == "" {
			return sess
		}
		if id != record.SessionID {
			return sess
		}
	}
	return emptyModelSession{Session: sess}
}

type emptyModelSession struct{ session.Session }

func (emptyModelSession) Events() session.Events { return noChatEvents{} }

type noChatEvents struct{}

func (noChatEvents) Len() int                      { return 0 }
func (noChatEvents) All() iter.Seq[*session.Event] { return func(func(*session.Event) bool) {} }
func (noChatEvents) At(int) *session.Event         { return nil }
