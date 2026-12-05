package forksync

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestForkSyncOutboxDeduplicatesAndRespectsChannelRouting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	ctx := t.Context()
	st, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(dir, "forksync.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, channel := range []store.NotificationChannel{
		{ID: "all", ChannelType: "telegram", Enabled: true},
		{ID: "other", ChannelType: "telegram", Enabled: true, EventKinds: []string{store.WorkItemKindPR}},
		{ID: "ignored-repo", ChannelType: "telegram", Enabled: true, RepoPattern: "!acme/*"},
		{ID: "disabled", ChannelType: "telegram"},
	} {
		if _, err := st.Channels().Upsert(ctx, channel); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{Store: st}
	config := DefaultSettings()
	config.NotifyFailure = true
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	run := store.ForkSyncRun{ID: "first", Mode: "sync", StartedAt: &now}
	item := store.ForkSyncRunItem{GitHubRepoID: 42, Repository: "acme/fork", ErrorCode: "timeout", Status: "failed", FinishedAt: &now}
	if err := service.notifyItem(ctx, config, run, store.ForkSyncState{}, item, false); err != nil {
		t.Fatal(err)
	}
	run.ID = "same-day"
	if err := service.notifyItem(ctx, config, run, store.ForkSyncState{}, item, false); err != nil {
		t.Fatal(err)
	}
	run.ID, run.Mode = "dry-run", "dry_run"
	item.ErrorCode = "test_dry_run"
	if err := service.notifyItem(ctx, config, run, store.ForkSyncState{}, item, false); err != nil {
		t.Fatal(err)
	}
	items, _, err := st.Outbox().List(ctx, store.ListFilter{PerPage: 100})
	if err != nil || len(items) != 1 || items[0].ChannelID != "all" || items[0].BodyJSON["error_code"] != "timeout" {
		t.Fatalf("unexpected outbox: %+v (%v)", items, err)
	}
}

func TestMappingNotificationsUseActualTargetAndConfiguration(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "mapping-notifications.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 42, InstallationID: 1, FullName: "fork/repo", DefaultBranch: "main", Authorized: true}); err != nil {
		t.Fatal(err)
	}
	for _, channel := range []store.NotificationChannel{
		{ID: "all", ChannelType: "telegram", Enabled: true},
		{ID: "dev", ChannelType: "telegram", Enabled: true, BranchFilter: "dev"},
		{ID: "main", ChannelType: "telegram", Enabled: true, BranchFilter: "main"},
	} {
		if _, err := data.Channels().Upsert(ctx, channel); err != nil {
			t.Fatal(err)
		}
	}
	mappings := data.ForkSyncBranchMappings()
	if err := mappings.Replace(ctx, 42, 1, []store.ForkSyncBranchMapping{
		{SourceBranch: "dev", TargetBranch: "dev", Enabled: true},
		{SourceBranch: "unstable", TargetBranch: "upstream-unstable", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := mappings.List(ctx, 42)
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: data}
	config := DefaultSettings()
	config.NotifyFailure = true
	run := store.ForkSyncRun{ID: "mapped-run", Mode: "check"}
	for _, row := range rows {
		item := store.ForkSyncRunItem{GitHubRepoID: 42, Repository: "fork/repo", MappingID: row.ID,
			MappingVersion: row.ConfigVersion, SourceBranch: row.SourceBranch, TargetBranch: row.TargetBranch, Status: "failed", ErrorCode: "timeout"}
		if err := service.notifyItem(ctx, config, run, store.ForkSyncState{}, item, false); err != nil {
			t.Fatal(err)
		}
	}
	alerts, _, err := data.Outbox().List(ctx, store.ListFilter{PerPage: 100})
	if err != nil || len(alerts) != 3 {
		t.Fatalf("branch routing or mapping deduplication failed: %+v %v", alerts, err)
	}
	rows[0].Enabled = false
	if err := mappings.Replace(ctx, 42, 1, rows); err != nil {
		t.Fatal(err)
	}
	item := store.ForkSyncRunItem{GitHubRepoID: 42, Repository: "fork/repo", MappingID: rows[0].ID,
		MappingVersion: rows[0].ConfigVersion, SourceBranch: rows[0].SourceBranch, TargetBranch: rows[0].TargetBranch,
		Status: "failed", ErrorCode: "different_error"}
	if err := service.notifyItem(ctx, config, run, store.ForkSyncState{}, item, false); err != nil {
		t.Fatal(err)
	}
	after, _, err := data.Outbox().List(ctx, store.ListFilter{PerPage: 100})
	if err != nil || len(after) != len(alerts) {
		t.Fatalf("disabled mapping notified: %+v %v", after, err)
	}
}
