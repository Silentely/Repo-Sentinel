package contract_test

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestSQLiteForkSyncState(t *testing.T) {
	testForkSyncState(t, sqliteFactory{})
}

func TestPostgreSQLForkSyncState(t *testing.T) {
	url := os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
	}
	testForkSyncState(t, postgresFactory{url: url})
}

func testForkSyncState(t *testing.T, factory ContractFactory) {
	data := factory.Open(t)
	states := data.ForkSyncStates()
	ctx := t.Context()
	// Use a fresh ID even when the PostgreSQL test database survives a run.
	id := time.Now().UnixNano() / 100
	if _, err := states.Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing state returned %v", err)
	}
	checked := time.Now().UTC().Truncate(time.Second)
	in := store.ForkSyncState{
		GitHubRepoID: id, InstallationID: id, FullName: "owner/fork",
		DefaultBranch: "main", ParentRepoID: 55, ParentFullName: "parent/repo",
		ParentDefaultBranch: "master", SourceRepoID: 56, SourceFullName: "source/repo",
		SourceDefaultBranch: "main", Visibility: "private", Authorized: true,
		Status: "diverged", ForkSHA: "old", UpstreamSHA: "new", Ahead: 2, Behind: 3,
		LastCheckedAt: &checked, LastSyncedAt: &checked,
	}
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: id}); err != nil {
		t.Fatal(err)
	}
	if saved, err := states.Upsert(ctx, in); err != nil || !saved.Authorized {
		t.Fatalf("expected initially authorized snapshot: %+v (%v)", saved, err)
	}
	if err := data.Installations().Uninstall(ctx, id); err != nil {
		t.Fatal(err)
	}
	stale := in
	stale.ContentsRead, stale.ContentsWrite = true, true
	got, err := states.Upsert(ctx, stale)
	if err != nil || got.Authorized || got.ContentsRead || got.ContentsWrite || got.Status != "unauthorized" {
		t.Fatalf("stale snapshot restored revoked permissions: %+v (%v)", got, err)
	}
	got, err = states.Get(ctx, id)
	if err != nil || got.Authorized || got.ContentsRead || got.ContentsWrite || got.Status != "unauthorized" {
		t.Fatalf("persisted snapshot restored revoked permissions: %+v (%v)", got, err)
	}
	in.FullName = fmt.Sprintf("owner/renamed-fork-%d", id)
	in.Authorized = false
	in.Archived = true
	in.Disabled = true
	in.ErrorCode = "permission_denied"
	in.ErrorMessage = "Contents write access is unavailable"
	if _, err := states.Upsert(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err = states.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdatedAt.IsZero() {
		t.Fatal("expected persisted updated_at")
	}
	got.UpdatedAt = time.Time{}
	// Compare time values irrespective of the storage engine's location metadata.
	if got.LastCheckedAt == nil || !got.LastCheckedAt.Equal(checked) ||
		got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(checked) {
		t.Fatalf("unexpected persisted timestamps: %+v", got)
	}
	got.LastCheckedAt = in.LastCheckedAt
	got.LastSyncedAt = in.LastSyncedAt
	if got != in {
		t.Fatalf("got %+v, want %+v", got, in)
	}
	filter := store.ListFilter{Page: 1, PerPage: 1, Status: "diverged", SearchText: in.FullName}
	items, page, err := states.List(ctx, filter)
	if err != nil || len(items) != 1 || page.Total != 1 || items[0].GitHubRepoID != id {
		t.Fatalf("filtered list got %+v, %+v, %v", items, page, err)
	}

	second := in
	second.GitHubRepoID++
	second.FullName += "-other"
	second.LastCheckedAt = nil
	second.Behind++
	if _, err := states.Upsert(ctx, second); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		sort string
		id   int64
	}{
		{sort: "name", id: id},
		{sort: "behind", id: second.GitHubRepoID},
		{sort: "last_checked_at", id: id},
	} {
		filter.Sort = want.sort
		items, page, err = states.List(ctx, filter)
		if err != nil || len(items) != 1 || page.Total != 2 || items[0].GitHubRepoID != want.id {
			t.Errorf("sort %q returned %+v, %+v, %v", want.sort, items, page, err)
		}
	}
}
