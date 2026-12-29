package mcpbridge

import (
	"context"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

type bridgeTokens struct {
	mu      sync.Mutex
	token   string
	err     error
	binding mcpcmd.AuthBinding
	t       *testing.T
}

func (s *bridgeTokens) AccessToken(_ context.Context, binding mcpcmd.AuthBinding, scopes []string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if binding != s.binding || len(scopes) != 1 || scopes[0] != "tools" {
		s.t.Error("bridge requested an unbound worker token")
	}
	return s.token, s.err
}
