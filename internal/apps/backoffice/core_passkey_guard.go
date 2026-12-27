package backoffice

import (
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	passkeyPeerLimit  = 60
	passkeyTotalLimit = 1200
)

// A single bounded window covers both steps. Count the actual peer so rotating
// browser IDs or forwarded headers cannot bypass the unauthenticated limit.
type passkeyLoginGuard struct {
	origin string
	mu     sync.Mutex
	until  time.Time
	total  int
	peers  map[netip.Addr]int
}

func (g *passkeyLoginGuard) allow(w http.ResponseWriter, r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(r.Header.Values("Authorization")) != 0 || len(origins) > 1 || len(origins) == 1 && origins[0] != g.origin {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	remote, _ := netip.ParseAddrPort(r.RemoteAddr)
	if !g.take(remote.Addr().Unmap().WithZone(""), time.Now()) {
		w.WriteHeader(http.StatusTooManyRequests)
		return false
	}
	return true
}

func (g *passkeyLoginGuard) take(peer netip.Addr, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !now.Before(g.until) {
		g.peers = make(map[netip.Addr]int)
		g.until, g.total = now.Add(time.Minute), 0
	}
	if g.total >= passkeyTotalLimit || g.peers[peer] >= passkeyPeerLimit {
		return false
	}
	g.total++
	g.peers[peer]++
	return true
}
