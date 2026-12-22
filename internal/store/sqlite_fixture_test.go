package store

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
)

var migratedSQLiteFixture = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "reposentinel-store-fixture-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "template.db")
	db, err := Open(context.Background(), config.DatabaseConfig{Driver: "sqlite", URL: "file:" + path})
	if err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// CopySQLiteFixture gives each test a private database with the validated schema.
func CopySQLiteFixture(t *testing.T, dir, name string) string {
	t.Helper()
	template, err := migratedSQLiteFixture()
	if err != nil {
		t.Fatalf("create migrated SQLite fixture: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, template, 0o600); err != nil {
		t.Fatalf("copy migrated SQLite fixture: %v", err)
	}
	return path
}

// OpenSQLiteFixture opens a private file-backed database using the real Store.
func OpenSQLiteFixture(t *testing.T) Store {
	t.Helper()
	db, err := Open(t.Context(), config.DatabaseConfig{
		Driver: "sqlite",
		URL:    "file:" + CopySQLiteFixture(t, t.TempDir(), "test.db") + "?_fk=1",
	})
	if err != nil {
		t.Fatalf("open SQLite fixture: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close SQLite fixture: %v", err)
		}
	})
	return db
}
