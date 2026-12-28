//go:build unit || (!integration && !e2e)

package routes

import "testing"

func TestRefreshReturnTo(t *testing.T) {
	for _, target := range []string{"/", "/account/password", "/schedules/job%201?page=2&state=active", "/settings/webhooks/orders", "/integrations"} {
		if got := refreshReturnTo(target); got != target {
			t.Errorf("refreshReturnTo(%q) = %q", target, got)
		}
	}
	for _, target := range []string{
		"https://other.example/path", "//other.example", "/%2fother.example", "/%5cother.example",
		"/schedules/%2e%2e/login", "/auth/session/refresh", "/api/core/v1/viewer", "/gateway/slack", "/webhooks/orders",
	} {
		if got := refreshReturnTo(target); got != "/" {
			t.Errorf("refreshReturnTo(%q) = %q, want root", target, got)
		}
	}
}
