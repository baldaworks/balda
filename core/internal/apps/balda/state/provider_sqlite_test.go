//go:build integration && sqlite

package state

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	adksession "google.golang.org/adk/v2/session"
)

func TestSQLiteSSHConnectionMigration(t *testing.T) {
	db, migrations := sqliteMigrationDB(t, sqlitePathAt(t, 86))
	checkSSHConnectionMigration(t, db, migrations, 86)
}

func TestSQLiteInstallationOrigin(t *testing.T) {
	ctx := t.Context()
	cfg := DatabaseConfig{Type: databaseSQLite, SQLite: SQLiteConfig{Path: t.TempDir() + "/new.db"}}
	if _, err := OpenInstallation(ctx, cfg, "key", false); err == nil {
		t.Fatal("maintenance created a missing database")
	}
	first, err := OpenInstallation(ctx, cfg, "key", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenInstallation(ctx, cfg, "key", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if pending, err := reopened.Pending(ctx); !pending || err != nil {
		t.Fatalf("pending after restart = %t, error = %v", pending, err)
	}
	cfg.SQLite.Path = tempSQLitePath(t)
	for _, fresh := range []bool{true, false} {
		if _, err := OpenInstallation(ctx, cfg, "key", fresh); err == nil {
			t.Fatalf("unmarked database accepted with fresh=%t", fresh)
		}
	}
}

func TestSQLiteProviderContract(t *testing.T) {
	image := sqliteImage(t, 0)
	runProviderContract(t, func(*testing.T) contractOpener {
		return func(ctx context.Context, path string) (Provider, error) {
			if err := seedSQLitePath(path, image); err != nil {
				return nil, fmt.Errorf("seed SQLite contract database: %w", err)
			}
			return NewSQLiteProvider(ctx, path)
		}
	})
}

func TestSQLiteRuntimeSessionDeleteRetriesAfterPoolContention(t *testing.T) {
	provider, err := NewSQLiteProvider(t.Context(), tempSQLitePath(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })

	service := provider.RuntimeSessions()
	const appName = "norma-balda"
	const userID = "tg-101"
	const sessionID = "tg-10-42"
	if _, err := service.Create(t.Context(), &adksession.CreateRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	conn, err := provider.(*sqliteProvider).db.Conn(t.Context())
	if err != nil {
		t.Fatalf("Conn() error = %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	deleteCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	err = service.Delete(deleteCtx, &adksession.DeleteRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Delete() with occupied pool error = %v, want deadline exceeded", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("Close() held connection: %v", err)
	}
	if _, err := service.Get(t.Context(), &adksession.GetRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	}); err != nil {
		t.Fatalf("Get() after failed delete: %v", err)
	}
	if err := service.Delete(t.Context(), &adksession.DeleteRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	}); err != nil {
		t.Fatalf("Delete() retry error = %v", err)
	}
	if _, err := service.Get(t.Context(), &adksession.GetRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	}); err == nil {
		t.Fatal("runtime session still exists after retry")
	}
}

func TestSQLiteRuntimeSessionsListReleasesConnection(t *testing.T) {
	provider, err := NewSQLiteProvider(t.Context(), tempSQLitePath(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })

	service := provider.RuntimeSessions()
	const appName = "balda"
	const userID = "user-1"
	const sessionID = "session-1"
	if _, err := service.Create(t.Context(), &adksession.CreateRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	listCtx, cancelList := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancelList()
	listed, err := service.List(listCtx, &adksession.ListRequest{AppName: appName, UserID: userID})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(listed.Sessions) != 1 || listed.Sessions[0].ID() != sessionID {
		t.Fatalf("List() sessions = %+v, want session %q", listed.Sessions, sessionID)
	}

	deleteCtx, cancelDelete := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancelDelete()
	if err := service.Delete(deleteCtx, &adksession.DeleteRequest{
		AppName: appName, UserID: userID, SessionID: sessionID,
	}); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
}
