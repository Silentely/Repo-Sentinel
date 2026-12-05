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
