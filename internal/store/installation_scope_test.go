package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestOrganizationInstallationScopeAcrossReinstall(t *testing.T) {
	ctx := t.Context()
	cfg := config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "lifecycle.db")}
	open := func() store.Store {
		t.Helper()
		data, err := store.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := open()
	t.Cleanup(func() { _ = data.Close() })
	installations := data.Installations()
	first := store.GitHubInstallation{
		InstallationID: 100, AccountID: 42, AccountLogin: "before", AccountType: "Organization",
	}
	initial, err := installations.Upsert(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if initial.AllowsMonitor() || initial.AllowsForkSync() {
		t.Fatalf("new organization must start disabled: %+v", initial)
	}
	if err := installations.SetModuleScope(ctx, 100, false, true); err != nil {
		t.Fatal(err)
	}
	configured, err := installations.GetByInstallationID(ctx, 100)
	if err != nil || !configured.UpdatedAt.Equal(initial.UpdatedAt) {
		t.Fatalf("module scope update must preserve authorization revision: before=%s after=%s err=%v", initial.UpdatedAt, configured.UpdatedAt, err)
	}
	if err := installations.Uninstall(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := installations.GetByInstallationID(ctx, 100); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old authorization remained usable: %v", err)
	}
	if _, err := installations.Upsert(ctx, first); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("late event revived uninstalled installation: %v", err)
	}
	first.InstallationID = 101
	first.AccountLogin = "after"
	current, err := installations.Upsert(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if current.AllowsMonitor() || current.AllowsForkSync() || current.AccountLogin != "after" {
		t.Fatalf("incorrect reinstalled scope: %+v", current)
	}
	if err := data.Close(); err != nil {
		t.Fatal(err)
	}
	data = open()
	installations = data.Installations()
	first.AccountLogin = "renamed"
	first.PermissionsJSON = map[string]any{"contents": "read"}
	current, err = installations.Upsert(ctx, first)
	if err != nil || current.AllowsMonitor() || current.AllowsForkSync() ||
		current.AccountLogin != "renamed" || current.PermissionsJSON["contents"] != "read" {
		t.Fatalf("authorization refresh after restart: %+v, %v", current, err)
	}
	if err := installations.SetModuleScope(ctx, 100, false, true); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("stale confirmation accepted: %v", err)
	}
	current, err = installations.GetByInstallationID(ctx, 101)
	if err != nil || current.AllowsMonitor() || current.AllowsForkSync() {
		t.Fatalf("new authorization enabled without confirmation: %+v, %v", current, err)
	}
	if err := installations.SetModuleScope(ctx, 101, false, true); err != nil {
		t.Fatal(err)
	}
	if err := installations.Uninstall(ctx, 100); err != nil {
		t.Fatal(err)
	}
	current, err = installations.GetByInstallationID(ctx, 101)
	if err != nil || current.AllowsMonitor() || !current.AllowsForkSync() {
		t.Fatalf("late uninstall affected new authorization: %+v, %v", current, err)
	}
}

func TestOrganizationWithMissingAccountIDStartsDisabled(t *testing.T) {
	data := openTestStore(t)
	installation, err := data.Installations().Upsert(t.Context(), store.GitHubInstallation{
		InstallationID: 200, AccountType: "Organization",
	})
	if err != nil || installation.AllowsMonitor() || installation.AllowsForkSync() {
		t.Fatalf("new organization defaults: %+v, %v", installation, err)
	}
}
