//go:build integration

package backoffice

import (
	"context"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

type mcpAuthorizationFixture struct {
	item         mcpcmd.Item
	device       mcpcmd.DeviceAuthorization
	callback     mcpcmd.BrowserCallback
	begins       int
	creations    int
	creation     mcpcmd.CreateDefinition
	begin        mcpcmd.BeginAuthorization
	beginErr     error
	cancels      int
	cancelErr    error
	disconnects  int
	retries      int
	currentReads int
}

func (f *mcpAuthorizationFixture) CreateAndBeginBrowser(ctx context.Context, creation mcpcmd.CreateDefinition, request mcpcmd.BeginAuthorization) (mcpcmd.Item, mcpcmd.BrowserAuthorization, error) {
	f.creations++
	f.creation = creation
	request.ConnectionID = f.item.Connection.ID
	started, err := f.BeginBrowser(ctx, request)
	return f.item, started, err
}

func (f *mcpAuthorizationFixture) CreateAndBeginDevice(ctx context.Context, creation mcpcmd.CreateDefinition, request mcpcmd.BeginAuthorization) (mcpcmd.Item, mcpcmd.DeviceAuthorization, error) {
	f.creations++
	f.creation = creation
	request.ConnectionID = f.item.Connection.ID
	started, err := f.BeginDevice(ctx, request)
	return f.item, started, err
}

func (f *mcpAuthorizationFixture) BeginBrowser(_ context.Context, request mcpcmd.BeginAuthorization) (mcpcmd.BrowserAuthorization, error) {
	f.begins++
	f.begin = request
	return mcpcmd.BrowserAuthorization{AuthorizationURL: "https://issuer.example/authorize?state=private", ExpiresAt: time.Now().UTC().Add(time.Minute)}, f.beginErr
}
func (f *mcpAuthorizationFixture) CompleteBrowser(_ context.Context, callback mcpcmd.BrowserCallback) (mcpcmd.Item, error) {
	f.callback = callback
	return f.item, nil
}
func (f *mcpAuthorizationFixture) BeginDevice(_ context.Context, r mcpcmd.BeginAuthorization) (mcpcmd.DeviceAuthorization, error) {
	f.begins++
	f.begin = r
	f.device = mcpcmd.DeviceAuthorization{ID: "attempt", ConnectionID: r.ConnectionID, UserCode: "one-time-user-code", VerificationURI: "https://issuer.example/device", VerificationURIComplete: "https://issuer.example/device?device=device-capability", Status: mcpcmd.DevicePending, ExpiresAt: time.Now().Add(time.Minute)}
	return f.device, f.beginErr
}
func (f *mcpAuthorizationFixture) Device(context.Context, string, mcpcmd.Authority) (mcpcmd.DeviceAuthorization, error) {
	return f.device, nil
}
func (f *mcpAuthorizationFixture) CurrentAttempt(context.Context, string, mcpcmd.Authority) (mcpcmd.AuthorizationAttempt, bool, error) {
	f.currentReads++
	return mcpcmd.AuthorizationAttempt{}, false, nil
}
func (f *mcpAuthorizationFixture) Cancel(context.Context, string, mcpcmd.Authority) error {
	f.cancels++
	return f.cancelErr
}
func (f *mcpAuthorizationFixture) Disconnect(context.Context, string, mcpcmd.Authority) error {
	f.disconnects++
	return nil
}
func (f *mcpAuthorizationFixture) RetryAuthorization(context.Context, mcpcmd.SelectAuthorization) (mcpcmd.Item, error) {
	f.retries++
	return f.item, nil
}
