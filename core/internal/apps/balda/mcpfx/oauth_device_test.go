//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpmanage"
)

type deviceWireBody struct {
	io.Reader
	closed bool
}

func (b *deviceWireBody) Close() error { b.closed = true; return nil }

func TestWorkerDeviceStartClosesAndBoundsWireResponse(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		data := `{"device_code":"private-device-code","user_code":"ABCD-EFGH","verification_uri":"https://issuer.example.org/verify","expires_in":60,"interval":1}`
		if oversized {
			data = strings.Repeat("x", 2<<20)
		}
		body := &deviceWireBody{Reader: strings.NewReader(data)}
		p := NewOAuthProvider(&http.Client{Transport: oauthFixtureTransport{body: body}})
		metadata := mcpmanage.OAuthMetadata{Resource: "https://resource.example.org/mcp", Issuer: "https://issuer.example.org", TokenEndpoint: "https://issuer.example.org/token", DeviceAuthorizationEndpoint: "https://issuer.example.org/device", GrantTypes: []string{deviceGrantType}}
		g := mcpcmd.Grant{Binding: mcpcmd.AuthBinding{Resource: metadata.Resource, Issuer: metadata.Issuer, ClientID: "device-client"}, TokenEndpointAuthMethod: mcpcmd.ClientAuthNone}
		_, err := p.BeginDevice(t.Context(), metadata, g, mcpmanage.GrantSecrets{})
		if oversized && !errors.Is(err, mcpcmd.ErrUnavailable) {
			t.Fatalf("unbounded device response accepted: %v", err)
		}
		if !oversized && err != nil {
			t.Fatal(err)
		}
		if !body.closed {
			t.Fatal("device response kept wire body open")
		}
	}
}

type heldDeviceStartTransport struct{ requested, cancelled chan struct{} }

func (t heldDeviceStartTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	close(t.requested)
	<-r.Context().Done()
	close(t.cancelled)
	return nil, r.Context().Err()
}
func TestWorkerDeviceBeginCancelsHTTPAlreadyInProgress(t *testing.T) {
	requested, cancelled := make(chan struct{}), make(chan struct{})
	p := NewOAuthProvider(&http.Client{Transport: heldDeviceStartTransport{requested: requested, cancelled: cancelled}})
	metadata := mcpmanage.OAuthMetadata{Resource: "https://resource.example.org/mcp", Issuer: "https://issuer.example.org", TokenEndpoint: "https://issuer.example.org/token", DeviceAuthorizationEndpoint: "https://issuer.example.org/device", GrantTypes: []string{deviceGrantType}}
	g := mcpcmd.Grant{Binding: mcpcmd.AuthBinding{Resource: metadata.Resource, Issuer: metadata.Issuer, ClientID: "device-client"}, TokenEndpointAuthMethod: mcpcmd.ClientAuthNone}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := p.BeginDevice(ctx, metadata, g, mcpmanage.GrantSecrets{}); done <- err }()
	select {
	case <-requested:
	case <-time.After(time.Second):
		t.Fatal("device request did not start")
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("device cancellation did not reach outbound HTTP")
	}
	if err := <-done; !errors.Is(err, mcpcmd.ErrUnavailable) {
		t.Fatalf("cancelled start returned unsafe result: %v", err)
	}
}

type timeoutDeviceTransport struct {
	slowDown bool
	calls    int
}

func (t *timeoutDeviceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls++
	if t.slowDown && t.calls == 1 {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"slow_down"}`)),
		}, nil
	}
	if t.calls == 1 || (t.slowDown && t.calls == 2) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"access_token":"worker-access","token_type":"Bearer"}`)),
	}, nil
}

func TestWorkerDevicePollingBacksOffAfterHTTPTimeout(t *testing.T) {
	for _, tc := range []struct {
		name        string
		slowDown    bool
		lifetime    time.Duration
		wantCalls   int
		wantElapsed time.Duration
		wantErr     error
	}{
		// One second until the first poll, a 15s timeout, then double the interval.
		{"live", false, time.Minute, 2, 18 * time.Second, nil},
		{"slow down before timeout", true, time.Minute, 3, 34 * time.Second, nil},
		{"expires while waiting", false, 17 * time.Second, 1, 17 * time.Second, mcpcmd.ErrAuthAttempt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := &timeoutDeviceTransport{slowDown: tc.slowDown}
				p := NewOAuthProvider(&http.Client{Transport: transport})
				metadata := mcpmanage.OAuthMetadata{Resource: "https://resource.example.org/mcp", Issuer: "https://issuer.example.org", TokenEndpoint: "https://issuer.example.org/token"}
				g := mcpcmd.Grant{Binding: mcpcmd.AuthBinding{Resource: metadata.Resource, Issuer: metadata.Issuer, ClientID: "device-client"}, TokenEndpointAuthMethod: mcpcmd.ClientAuthNone}
				start := time.Now()
				device := mcpmanage.OAuthDevice{Code: "private-code", ExpiresAt: start.Add(tc.lifetime), Interval: 1}
				token, err := p.PollDevice(t.Context(), metadata, g, mcpmanage.GrantSecrets{}, device)
				if !errors.Is(err, tc.wantErr) || transport.calls != tc.wantCalls || time.Since(start) != tc.wantElapsed {
					t.Fatalf("timeout retry after %v (%d requests): %v", time.Since(start), transport.calls, err)
				}
				if err == nil && token.Secrets.AccessToken != "worker-access" {
					t.Fatal("lost token after timeout")
				}
			})
		})
	}
}
