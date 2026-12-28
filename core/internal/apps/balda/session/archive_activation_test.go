package session

import (
	"context"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	adksession "google.golang.org/adk/v2/session"
)

type archiveBuilder struct {
	sqliteAgentBuilder
	fail           bool
	service        adksession.Service
	model          string
	freshProviders []string
	beforeFresh    func()
}

func (b *archiveBuilder) CreateFreshRuntimeSession(ctx context.Context, runtime *BuiltRuntime, providerID, userID, sessionID, _ string, sessionCtx RuntimeSessionContext) (adksession.Session, error) {
	b.freshCalls++
	b.freshProviders = append(b.freshProviders, providerID)
	if b.beforeFresh != nil {
		b.beforeFresh()
	}
	if b.fail {
		return nil, errors.New("build failed")
	}
	result, err := runtime.SessionSvc.Create(ctx, &adksession.CreateRequest{AppName: runtime.AppName, UserID: userID, SessionID: sessionID, State: map[string]any{
		chatarchivecmd.EpochStateKey: sessionCtx.ArchiveID,
		baldaSessionIDStateKey:       sessionCtx.BaldaSessionID,
	}})
	if err != nil {
		return nil, err
	}
	return result.Session, nil
}
func (b *archiveBuilder) OpenExistingRuntimeSession(ctx context.Context, runtime *BuiltRuntime, agent, userID, sessionID, dir string, sessionCtx RuntimeSessionContext) (adksession.Session, error) {
	sess, err := b.sqliteAgentBuilder.OpenExistingRuntimeSession(ctx, runtime, agent, userID, sessionID, dir, sessionCtx)
	if err != nil {
		return nil, err
	}
	if sessionCtx.ArchiveID != "" && archiveStateString(sess, chatarchivecmd.EpochStateKey) != sessionCtx.ArchiveID {
		return nil, errors.New("epoch mismatch")
	}
	return sess, nil
}

func (b *archiveBuilder) RuntimeSessionService() adksession.Service { return b.service }

func (b *archiveBuilder) CreateFreshLocalSession(
	ctx context.Context,
	_ string,
	userID string,
	sessionID string,
	_ string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	result, err := b.service.Create(ctx, &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: userID, SessionID: sessionID,
		State: map[string]any{
			chatarchivecmd.EpochStateKey: sessionCtx.ArchiveID,
			baldaSessionIDStateKey:       sessionCtx.BaldaSessionID,
		},
	})
	if err != nil {
		return nil, err
	}
	return result.Session, nil
}
