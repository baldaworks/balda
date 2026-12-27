package backoffice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func TestCorePasskeyLogin(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	const origin = "https://admin.example.org"
	cfg.Server.PublicURL = origin
	rt := Runtime{config: cfg, provider: provider}
	api, err := rt.CoreHandler()
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, body, peer, requestOrigin, token string, status int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/auth/passkey/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if requestOrigin != "" {
			r.Header.Set("Origin", requestOrigin)
		}
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", len(body)))
		resp := httptest.NewRecorder()
		api.ServeHTTP(resp, r)
		if resp.Code != status || resp.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: status=%d cache=%q, want %d and no-store", path, resp.Code, resp.Header().Get("Cache-Control"), status)
		}
		return resp.Body.String()
	}
	const (
		start = `{"browser":"browser","csrf":"csrf"}`
		peer  = "192.0.2.11:42000"
	)
	post("start", start, peer, origin, "service", http.StatusForbidden)
	post("start", start, peer, "https://other.example.org", "", http.StatusForbidden)
	post("start", `{"browser":"browser"}`, peer, origin, "", http.StatusBadRequest)
	data := post("start", start, peer, origin, "", http.StatusOK)
	var challenge coreapi.PendingLogin
	if err := json.Unmarshal([]byte(data), &challenge); err != nil || challenge.Transaction == "" || len(challenge.Options["publicKey"]) == 0 {
		t.Fatalf("missing public challenge: %v", err)
	}
	if strings.Contains(data, "allowCredentials") || strings.Contains(data, "accessToken") {
		t.Fatal("challenge disclosed credential IDs or session authority")
	}
	body := fmt.Sprintf(`{"transaction":%q,"browser":"browser","csrf":"csrf","assertion":{}}`, challenge.Transaction)
	if got := post("finish", body, peer, "", "", http.StatusUnauthorized); got != "" {
		t.Fatal("invalid assertion disclosed error details")
	}
	// Both steps share one counter. A new source port or forwarded address cannot reset it.
	for i := 3; i < passkeyPeerLimit; i++ {
		post("finish", body+strings.Repeat(" ", i), fmt.Sprintf("192.0.2.11:%d", 42100+i), "", "", http.StatusUnauthorized)
	}
	post("start", start, peer, "", "", http.StatusTooManyRequests)
	post("finish", body, peer, "", "", http.StatusTooManyRequests)
	post("start", start, "192.0.2.12:42000", "", "", http.StatusOK)
	rt.config.Server.PublicURL = "http://127.0.0.1:8095"
	api, err = rt.CoreHandler()
	if err != nil {
		t.Fatal(err)
	}
	post("start", start, peer, "", "", http.StatusServiceUnavailable)
}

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
