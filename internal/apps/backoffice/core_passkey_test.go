//go:build unit || (!integration && !e2e)

package backoffice

import (
	"net/netip"
	"testing"
	"time"
)

func TestPasskeyLoginGuardWindow(t *testing.T) {
	g := passkeyLoginGuard{}
	now := time.Now()
	peer := netip.MustParseAddr("192.0.2.1")
	for range passkeyTotalLimit {
		if !g.take(peer, now) {
			t.Fatal("rejected a distinct peer before reaching the global budget")
		}
		peer = peer.Next()
	}
	if g.take(peer, now) || !g.take(peer, now.Add(time.Minute)) {
		t.Fatal("expected a temporary block until the next window")
	}
}
