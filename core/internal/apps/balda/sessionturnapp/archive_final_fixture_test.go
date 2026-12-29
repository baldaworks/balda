package sessionturnapp

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
)

type finalArchiveStub struct {
	messages map[string]chatarchivecmd.Message
	calls    int
	fail     bool
}

func (a *finalArchiveStub) CommitFinal(_ context.Context, m chatarchivecmd.Message, members []string) (chatarchivecmd.Message, error) {
	a.calls++
	if a.fail {
		return m, chatarchivecmd.ErrUnavailable
	}
	for _, key := range members {
		a.messages[key] = m
	}
	return m, nil
}
func (a *finalArchiveStub) FindFinal(_ context.Context, _, key string) (chatarchivecmd.Message, error) {
	m, ok := a.messages[key]
	if !ok {
		return m, chatarchivecmd.ErrNotFound
	}
	return m, nil
}
