// Package aliasfx wires managed destination policy to host resolution.
package aliasfx

import (
	"context"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/aliascmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliases"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/envelopetarget"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

// NewService binds managed destination policy to the selected state provider.
func NewService(provider state.Provider) *aliases.Service {
	return aliases.NewWithConnections(provider.Aliases(), provider.Integrations())
}

// NewDestinationResolver composes role, active-session, and managed-name lookups.
func NewDestinationResolver(destStore *auth.DestinationStore, provider state.Provider,
	managed *aliases.Service) envelopetarget.DestinationResolver {
	base := auth.NewDestinationResolverWithManagedAliases(destStore, func(ctx context.Context, sessionID string) (envelopetarget.Resolved, bool, error) {
		record, found, err := provider.Sessions().GetBySessionID(ctx, sessionID)
		if err != nil || !found {
			return envelopetarget.Resolved{}, found, err
		}
		if record.Status != "" && record.Status != state.SessionStatusActive {
			return envelopetarget.Resolved{}, false, nil
		}
		locator, err := session.LocatorFromRecord(record)
		if err != nil {
			return envelopetarget.Resolved{}, false, err
		}
		return envelopetarget.Resolved{Locator: locator, Principal: record.UserID}, true, nil
	}, managed.Resolve)
	return &resolver{DestinationResolver: base, aliases: managed, sessions: provider.Sessions()}
}

type resolver struct {
	*auth.DestinationResolver
	aliases  *aliases.Service
	sessions state.SessionStore
}

func (r *resolver) ResolveConnection(ctx context.Context, loc deliverycmd.Locator, saved bool) (deliverycmd.Locator, error) {
	selected, err := r.aliases.SelectConnection(ctx, loc, saved)
	if errors.Is(err, aliascmd.ErrAmbiguous) {
		return deliverycmd.Locator{}, errors.Join(envelopetarget.ErrAmbiguous, envelopetarget.ErrDestinationUnavailable)
	}
	if errors.Is(err, aliascmd.ErrInvalid) {
		return deliverycmd.Locator{}, envelopetarget.ErrDestinationUnavailable
	}
	if err != nil {
		return deliverycmd.Locator{}, envelopetarget.ErrResolutionUnavailable
	}
	resolved, err := session.ResolveLocator(ctx, r.sessions, selected)
	if err != nil {
		return deliverycmd.Locator{}, envelopetarget.ErrResolutionUnavailable
	}
	return resolved, nil
}
