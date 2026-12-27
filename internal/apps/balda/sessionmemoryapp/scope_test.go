//go:build unit || (!integration && !e2e)

package sessionmemoryapp

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestScopeNamespaceAndOrigin(t *testing.T) {
	ctx := t.Context()
	r := memoryResolver()
	loc := testCaptureLocator(t, "telegram", "12:4", "session")
	for _, id := range []string{"", "bad", strings.ToUpper(addedID), "00000000-0000-0000-0000-000000000000"} {
		loc.IntegrationID = id
		if _, err := r.Resolve(ctx, loc); err == nil {
			t.Fatalf("accepted invalid managed identity %q", id)
		}
	}
	loc.IntegrationID = originalID
	scope, err := r.Resolve(ctx, loc)
	if err != nil || scope.Key != "telegram:12:4" {
		t.Fatalf("original mapping = %+v, %v", scope, err)
	}
	loc.IntegrationID = addedID
	keys := map[string]bool{scope.Key: true}
	for _, channel := range []string{"telegram", "zulip"} {
		loc.ChannelType = channel
		for _, address := range []string{"12:4", "12:0", "12:4.π", "telegram:12:4", memoryNamespace + ":x"} {
			loc.AddressKey = address
			scope, err := r.Resolve(ctx, loc)
			if err != nil || scope.Validate() != nil || keys[scope.Key] || !strings.HasPrefix(scope.Key, memoryNamespace+":") {
				t.Fatalf("collision or invalid scope = %+v, %v", scope, err)
			}
			keys[scope.Key] = true
		}
	}
	loc.ChannelType = memoryNamespace
	if _, err := r.Resolve(ctx, loc); err == nil {
		t.Fatal("accepted reserved channel")
	}
	loc.ChannelType = "telegram"
	r = r.WithOrigins(func(context.Context, string) (string, bool, error) { return "", false, errors.New("offline") })
	if _, err := r.Resolve(ctx, loc); err == nil {
		t.Fatal("fell back to public key during lookup failure")
	}
}
