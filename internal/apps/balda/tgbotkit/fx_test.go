//go:build unit || (!integration && !e2e)

package tgbotkit

import (
	"net/http"
	"testing"

	"github.com/tgbotkit/client"
)

func TestNewClientUsesBoundedHTTPClient(t *testing.T) {
	t.Parallel()

	got, err := NewClient(Config{Token: "test-token"})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	withResponses, ok := got.(*client.ClientWithResponses)
	if !ok {
		t.Fatalf("NewClient() type = %T, want *client.ClientWithResponses", got)
	}
	rawClient, ok := withResponses.ClientInterface.(*client.Client)
	if !ok {
		t.Fatalf("ClientInterface type = %T, want *client.Client", withResponses.ClientInterface)
	}
	httpClient, ok := rawClient.Client.(*http.Client)
	if !ok {
		t.Fatalf("HTTP doer type = %T, want *http.Client", rawClient.Client)
	}
	if httpClient.Timeout != telegramHTTPClientTimeout {
		t.Fatalf("HTTP client timeout = %s, want %s", httpClient.Timeout, telegramHTTPClientTimeout)
	}
}
