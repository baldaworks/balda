//go:build unit || (!integration && !e2e)

package mattermost

import (
	"errors"
	"net/http"
	"testing"
)

func TestWebSocketURLDerivesEndpointFromScheme(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		want    string
	}{
		{name: "https becomes wss", baseURL: "https://mm.example.com", want: "wss://mm.example.com/api/v4/websocket"},
		{name: "http becomes ws", baseURL: "http://mattermost:8065", want: "ws://mattermost:8065/api/v4/websocket"},
		{name: "trailing slash is trimmed", baseURL: "https://mm.example.com/", want: "wss://mm.example.com/api/v4/websocket"},
		{name: "base path is preserved", baseURL: "https://mm.example.com/sub", want: "wss://mm.example.com/sub/api/v4/websocket"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient(tc.baseURL, "token", "bot-1")
			got, err := client.WebSocketURL()
			if err != nil {
				t.Fatalf("WebSocketURL() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("WebSocketURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWebSocketURLRejectsUnsupportedScheme(t *testing.T) {
	client := NewClient("ftp://mm.example.com", "token", "bot-1")
	if _, err := client.WebSocketURL(); err == nil {
		t.Fatal("WebSocketURL() error = nil, want an error for a non-http scheme")
	}
}

func TestAPIBaseURLIncludesVersionPrefix(t *testing.T) {
	client := NewClient("https://mm.example.com/", "token", "bot-1")
	if got, want := client.APIBaseURL(), "https://mm.example.com/api/v4"; got != want {
		t.Fatalf("APIBaseURL() = %q, want %q", got, want)
	}
}

func TestValidateConfigRequiresServerURLAndToken(t *testing.T) {
	cases := []struct {
		name      string
		serverURL string
		token     string
		wantError bool
	}{
		{name: "complete config", serverURL: "https://mm.example.com", token: "token"},
		{name: "missing server url", serverURL: "", token: "token", wantError: true},
		{name: "missing token", serverURL: "https://mm.example.com", token: "", wantError: true},
		{name: "relative server url", serverURL: "mm.example.com", token: "token", wantError: true},
		{name: "embedded credentials", serverURL: "https://user:pass@mm.example.com", token: "token", wantError: true},
		{name: "query", serverURL: "https://mm.example.com?token=value", token: "token", wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateConfig(tc.serverURL, tc.token)
			if tc.wantError && err == nil {
				t.Fatal("ValidateConfig() error = nil, want an error")
			}
			if !tc.wantError && err != nil {
				t.Fatalf("ValidateConfig() error = %v, want nil", err)
			}
		})
	}
}

func TestIsContentRejectedErrorOnlyMatchesContentRejection(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "bad request status",
			err:  &APIError{StatusCode: http.StatusBadRequest},
			want: true,
		},
		{
			name: "bad request id on 200",
			err:  &APIError{StatusCode: http.StatusOK, ID: "BAD_REQUEST"},
			want: true,
		},
		{
			name: "internal server error is not content rejection",
			err:  &APIError{StatusCode: http.StatusInternalServerError},
			want: false,
		},
		{
			name: "forbidden is not content rejection",
			err:  &APIError{StatusCode: http.StatusForbidden},
			want: false,
		},
		{
			name: "transport error is not content rejection",
			err:  errors.New("dial tcp: connection refused"),
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isContentRejectedError(tc.err); got != tc.want {
				t.Fatalf("isContentRejectedError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
