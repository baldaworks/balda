//go:build integration

package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteWriterBlocksSharedPool(t *testing.T) {
	dsn := sqliteConnectionString(filepath.Join(t.TempDir(), "pressure.db"))
	open := func() *sql.DB {
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	external, shared := open(), open()
	if _, err := external.Exec("CREATE TABLE sample (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	tx, err := external.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	conn, err := shared.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer func() { _ = conn.Close() }()
		_, err := conn.ExecContext(t.Context(), "INSERT INTO sample VALUES (1)")
		done <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := shared.ExecContext(ctx, "SELECT 1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second operation: %v", err)
	}
	stats := shared.Stats()
	if stats.InUse != 1 || stats.WaitCount != 1 || stats.WaitDuration <= 0 {
		t.Fatalf("missing wait counters: %+v", stats)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := shared.PingContext(t.Context()); err != nil {
		t.Fatal(err)
	}
}
