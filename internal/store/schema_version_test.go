package store

import "testing"

func TestLatestMigrationVersion(t *testing.T) {
	sqliteVer := LatestMigrationVersion("sqlite")
	pgVer := LatestMigrationVersion("postgres")
	if sqliteVer == "" || pgVer == "" {
		t.Fatalf("expected non-empty migration versions, got sqlite=%q pg=%q", sqliteVer, pgVer)
	}
	if sqliteVer != pgVer {
		t.Fatalf("expected latest sqlite and postgres migration versions to match, got sqlite=%q pg=%q", sqliteVer, pgVer)
	}
	if sqliteVer < "20261020000100" {
		t.Fatalf("expected latest version >= 20261020000100, got %q", sqliteVer)
	}
}
