package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

const baldaOwnerAuthTokenKV = "owner_auth_token"

var baldaGenerateOwnerToken = auth.GenerateOwnerToken

func initializeBaldaState(ctx context.Context, database baldastate.DatabaseConfig, selected string) (string, error) {
	provider, err := baldastate.Open(ctx, database)
	if err != nil {
		return "", fmt.Errorf("open balda state provider: %w", err)
	}
	defer func() { _ = provider.Close() }()
	if selected != "" {
		if err := providers.New(nil, provider.ProviderManagement(), nil).ImportDefault(ctx, selected); err != nil {
			return "", fmt.Errorf("initialize default provider: %w", err)
		}
	}
	return loadOrCreateBaldaOwnerTokenFromProvider(ctx, provider)
}

func loadOrCreateBaldaOwnerTokenFromProvider(ctx context.Context, provider baldastate.Provider) (string, error) {
	stored, ok, err := provider.AppKV().Get(ctx, baldaOwnerAuthTokenKV)
	if err != nil {
		return "", fmt.Errorf("read owner auth token: %w", err)
	}
	if ok {
		trimmed := strings.TrimSpace(stored)
		if trimmed != "" {
			return trimmed, nil
		}
	}

	token, err := baldaGenerateOwnerToken()
	if err != nil {
		return "", fmt.Errorf("generate owner auth token: %w", err)
	}
	if err := provider.AppKV().Set(ctx, baldaOwnerAuthTokenKV, token); err != nil {
		return "", fmt.Errorf("store owner auth token: %w", err)
	}

	return token, nil
}
