// Package integrationbackofficeapp connects the Core management port to connection policy.
package integrationbackofficeapp

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
)

type Operations struct{ service *integrations.Service }

func New(s *integrations.Service) *Operations { return &Operations{service: s} }
func (o *Operations) List(ctx context.Context, q integrationcmd.Query) (integrationcmd.Page, error) {
	return o.service.List(ctx, q)
}
func (o *Operations) Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Item, error) {
	return o.service.Get(ctx, id)
}
func (o *Operations) Inventory(ctx context.Context) ([]integrationcmd.Item, error) {
	return o.service.Inventory(ctx)
}
func (o *Operations) Check(ctx context.Context, a integrationcmd.Authority, in integrationcmd.Input) error {
	return o.service.Check(ctx, a, in)
}
func (o *Operations) Save(ctx context.Context, a integrationcmd.Authority, in integrationcmd.Input) (integrationcmd.Item, error) {
	return o.service.Save(ctx, a, in)
}
func (o *Operations) SetEnabled(ctx context.Context, a integrationcmd.Authority, ch integrationcmd.SetEnabled) (integrationcmd.Item, error) {
	return o.service.Change(ctx, a, ch.Expected, integrationcmd.Select, ch.Enabled)
}
func (o *Operations) Delete(ctx context.Context, a integrationcmd.Authority, rev integrationcmd.Revision) error {
	_, err := o.service.Change(ctx, a, rev, integrationcmd.Delete, false)
	return err
}
func (o *Operations) Retry(ctx context.Context, a integrationcmd.Authority, rev integrationcmd.Revision) (integrationcmd.Item, error) {
	return o.service.Retry(ctx, a, rev)
}
