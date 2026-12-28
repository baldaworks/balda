package sessionmemoryapp

import (
	"context"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorycmd"
)

type capturePublisher struct {
	exports []sessionmemorycmd.Export
	err     error
}

func (p *capturePublisher) Publish(_ context.Context, export sessionmemorycmd.Export) error {
	p.exports = append(p.exports, export)
	return p.err
}

func testCaptureLocator(t *testing.T, channelType, addressKey, sessionID string) deliverycmd.Locator {
	t.Helper()
	locator, err := deliverycmd.NewLocator(channelType, addressKey, `{"kind":"test"}`, sessionID)
	if err != nil {
		t.Fatalf("NewLocator() error = %v", err)
	}
	return locator
}
