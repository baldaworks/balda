//go:build integration

package state

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/pressly/goose/v3"
)

// Keep only bytes from closed databases. Each case gets its own writable path.
// Version zero is the current schema. Upgrade cases copy their predecessor
// before inserting old data and running the migration under test.
var (
	sqliteImagesMu sync.Mutex
	sqliteImages   = make(map[int64][]byte)
)

func sqliteImage(t *testing.T, version int64) []byte {
	t.Helper()
	sqliteImagesMu.Lock()
	defer sqliteImagesMu.Unlock()
	if data := sqliteImages[version]; data != nil {
		return data
	}

	path := filepath.Join(t.TempDir(), "schema.db")
	// A later predecessor can start from the closest earlier empty image.
	// Never downgrade a newer database or copy a case with user data.
	var prior int64
	for v := range sqliteImages {
		if v > prior && (version == 0 || v < version) {
			prior = v
		}
	}
	if prior > 0 {
		if err := seedSQLitePath(path, sqliteImages[prior]); err != nil {
			t.Fatal(err)
		}
	}
	if version == 0 {
		p, err := NewSQLiteProvider(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		db, provider := sqliteMigrationDB(t, sqliteConnectionString(path))
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sqliteImages[version] = data
	return data
}

func sqliteMigrationDB(t *testing.T, dsn string) (*sql.DB, *goose.Provider) {
	t.Helper()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	registerBaldaGoMigrations()
	migrations, err := fs.Sub(baldaMigrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations)
	if err != nil {
		t.Fatal(err)
	}
	return db, provider
}

func tempSQLitePath(t *testing.T) string {
	t.Helper()
	return sqlitePathAt(t, 0)
}

func sqlitePathAt(t *testing.T, version int64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	if err := seedSQLitePath(path, sqliteImage(t, version)); err != nil {
		t.Fatal(err)
	}
	return path
}

// A contract may reopen the database to check persistence. Never replace it.
func seedSQLitePath(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}
