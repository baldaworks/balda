package sessionmemoryapp

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
)

const (
	originalID = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
	addedID    = "999263c9-9b22-410b-b02c-b66159780d50"
)

func memoryResolver() ScopeResolver {
	classify := func(deliverycmd.Locator) (deliverycmd.LocatorScopeKind, error) {
		return deliverycmd.LocatorScopePersonal, nil
	}
	return NewScopeResolver(map[string]ScopeClassifier{"telegram": classify, "zulip": classify, memoryNamespace: classify}).WithOrigins(
		func(_ context.Context, channel string) (string, bool, error) {
			if channel == "telegram" {
				return originalID, true, nil
			}
			return "", true, nil
		})
}
