package natsbus

import (
	"testing"
	"time"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorycmd"
	"github.com/baldaworks/balda/core/sessionmemory"
)

func testSessionMemoryTurn(t *testing.T, sourceID string) sessionmemorycmd.Export {
	t.Helper()
	scope := sessionmemory.Scope{Key: "telegram:1:0", Kind: sessionmemory.ScopeKindPersonal}
	session := sessionmemory.SessionRef{SessionID: "tg-1-0", AgentSessionID: "tg-1-0"}
	turn, err := sessionmemory.NewTurn(scope, session, sourceID, time.Now().UTC(), "hello", "hi")
	if err != nil {
		t.Fatalf("NewTurn() error = %v", err)
	}
	export, err := sessionmemorycmd.NewTurn(turn)
	if err != nil {
		t.Fatalf("sessionmemorycmd.NewTurn() error = %v", err)
	}
	return export
}

func enabledSessionMemoryExecutionConfig() baldaexecution.Config {
	return baldaexecution.Config{
		Memory: baldaexecution.SessionMemoryConfig{Enabled: true},
	}
}
