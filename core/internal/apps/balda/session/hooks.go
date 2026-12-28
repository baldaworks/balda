package session

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

const (
	sessionHookStartup = "startup"
	sessionHookResume  = "resume"
)

// HookRunner is the lifecycle package's consuming port for managed hooks.
type HookRunner interface {
	Run(ctx context.Context, event hookcmd.Event) (hookcmd.Result, error)
}

func (m *Manager) startSessionHooks(ctx context.Context, ts *TopicSession, provider, source string) error {
	if m.hooks == nil {
		return nil
	}
	value, ok := ts.runtimeValue()
	if !ok {
		return fmt.Errorf("session start hook: %w", ErrRuntimeUnavailable)
	}
	return m.startSessionHooksForRuntime(ctx, ts, value.sessionID, provider, source)
}

func (m *Manager) startSessionHooksForRuntime(ctx context.Context, ts *TopicSession, runtimeID, provider, source string) error {
	if m.hooks == nil {
		return nil
	}
	cwd, err := filepath.Abs(ts.workspaceDir)
	if err != nil {
		return fmt.Errorf("session hook workspace: %w", err)
	}
	_, err = m.hooks.Run(ctx, hookcmd.Event{Name: hookcmd.SessionStart, SessionID: ts.sessionID, AgentSessionID: runtimeID, CWD: cwd, Provider: provider, Source: source})
	if err != nil {
		return fmt.Errorf("session start hook: %w", err)
	}
	ts.hooksStarted = true
	return nil
}

func (m *Manager) endSessionHooks(ctx context.Context, ts *TopicSession) {
	value, _ := ts.runtimeValue()
	m.endSessionHooksForRuntime(ctx, ts, value.sessionID, value.providerID)
}

func (m *Manager) endSessionHooksForRuntime(ctx context.Context, ts *TopicSession, runtimeID, provider string) {
	if m.hooks == nil || ts == nil || !ts.hooksStarted || ts.hooksEnded {
		return
	}
	ts.hooksEnded = true
	endCtx, cancel := context.WithTimeout(ctx, cleanupTimeout)
	defer cancel()
	cwd, err := filepath.Abs(ts.workspaceDir)
	if err == nil {
		_, err = m.hooks.Run(endCtx, hookcmd.Event{Name: hookcmd.SessionEnd, SessionID: ts.sessionID, AgentSessionID: runtimeID, CWD: cwd, Provider: provider, Source: "close"})
	}
	if err != nil {
		m.logger.Warn().Str("session_id", ts.sessionID).Msg("session end hook failed; continuing cleanup")
	}
}
