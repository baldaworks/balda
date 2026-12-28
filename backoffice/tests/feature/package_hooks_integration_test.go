//go:build integration

package feature

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func TestPackageHookApproval(t *testing.T) {
	core := http.NewServeMux()
	var received atomic.Bool
	core.HandleFunc("POST /api/core/v1/plugins/actions", func(w http.ResponseWriter, r *http.Request) {
		var req coreapi.PluginAction
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		h, ok := req.Hook.Get()
		if !ok || h.Name != "guard" || h.Version != 2 || h.Action != "approve" || h.TimeoutSeconds != 3 ||
			h.Matcher != "^read" || strings.Join(h.Providers, ",") != "codex,claude" || h.Digest != strings.Repeat("a", 64) ||
			req.Name != "demo" || req.Operation != "change-hook" || req.ExpectedState != "state" || !req.Confirm || req.Revision != "rev" {
			t.Error("lost approval identity, confirmation or constraints")
		}
		received.Store(true)
		coreJSON(t, w, &coreapi.PluginActionOutcome{Name: "demo"})
	})
	newCoreClient(t, core).WithoutRedirects().PostJSON("/plugins/installed/demo/change-hook", map[string]any{
		"hook_action": "approve", "hook_name": "guard", "hook_version": "2", "providers": "codex, claude",
		"matcher": "^read", "timeout_seconds": "3", "digest": strings.Repeat("a", 64),
		"revision": "rev", "expected_state": "state", "confirm": "true",
	}).AssertRedirect("/plugins/installed/demo")
	if !received.Load() {
		t.Fatal("approval was not forwarded")
	}
}
