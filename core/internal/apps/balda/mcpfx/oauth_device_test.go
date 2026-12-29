//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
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
