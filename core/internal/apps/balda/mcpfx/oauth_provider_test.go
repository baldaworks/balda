//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpmanage"
)

func TestWorkerRegistrationBoundsIssuerResponseBeforeSDKReadsIt(t *testing.T) {
	data := `{"client_id":"bounded-client","token_endpoint_auth_method":"none","redirect_uris":["https://backoffice.example.org/callback"],"padding":"` + strings.Repeat("x", 2<<20) + `"}`
	body := &countedOAuthBody{Reader: strings.NewReader(data)}
	p := NewOAuthProvider(&http.Client{Transport: oauthFixtureTransport{body: body}})
	metadata := mcpmanage.OAuthMetadata{RegistrationEndpoint: "https://issuer.example.org/register", AuthMethods: []string{mcpcmd.ClientAuthNone}}
	if _, err := p.Register(t.Context(), metadata, "https://backoffice.example.org/callback", nil); !errors.Is(err, mcpcmd.ErrUnavailable) {
		t.Fatalf("unbounded registration response accepted: %v", err)
	}
	if body.read > 1<<20+1 {
		t.Fatalf("registration read %d bytes beyond bound", body.read)
	}
}

type countedOAuthBody struct {
	io.Reader
	read int
}

func (b *countedOAuthBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	return n, err
}
func (*countedOAuthBody) Close() error { return nil }

type oauthFixtureTransport struct{ body io.ReadCloser }

func (t oauthFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusCreated, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: t.body, Request: r}, nil
}
