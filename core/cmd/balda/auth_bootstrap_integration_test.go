//go:build integration

package main

import (
	"context"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
)

const testOwnerTokenPersisted = "owner-token-persisted"

func TestLoadOrCreateBaldaOwnerToken_GeneratesAndReuses(t *testing.T) {
	dbPath := statetest.SeedSQLite(t, paths.StateDBPath(t.TempDir()))
	database := state.DatabaseConfig{Type: "sqlite", SQLite: state.SQLiteConfig{Path: dbPath}}

	previousGenerator := baldaGenerateOwnerToken
	defer func() { baldaGenerateOwnerToken = previousGenerator }()

	generateCalls := 0
	baldaGenerateOwnerToken = func() (string, error) {
		generateCalls++
		return testOwnerTokenPersisted, nil
	}

	first, err := loadOrCreateBaldaOwnerToken(context.Background(), database)
	if err != nil {
		t.Fatalf("loadOrCreateBaldaOwnerToken(first): %v", err)
	}
	if first != testOwnerTokenPersisted {
		t.Fatalf("first token = %q, want %q", first, testOwnerTokenPersisted)
	}
	if generateCalls != 1 {
		t.Fatalf("generate calls after first = %d, want 1", generateCalls)
	}

	second, err := loadOrCreateBaldaOwnerToken(context.Background(), database)
	if err != nil {
		t.Fatalf("loadOrCreateBaldaOwnerToken(second): %v", err)
	}
	if second != testOwnerTokenPersisted {
		t.Fatalf("second token = %q, want %q", second, testOwnerTokenPersisted)
	}
	if generateCalls != 1 {
		t.Fatalf("generate calls after second = %d, want 1", generateCalls)
	}
}
