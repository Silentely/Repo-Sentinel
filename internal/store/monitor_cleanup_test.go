package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
)

func TestMonitorCleanupRevokedOrganization(t *testing.T) {
	ctx := t.Context()
	data := openTestStore(t)
	org, err := data.Installations().Upsert(ctx, GitHubInstallation{
		InstallationID: 741, AccountID: 742, AccountLogin: "org", AccountType: "Organization",
	})
	if err != nil {
		t.Fatal(err)
	}
	personal, err := data.Installations().Upsert(ctx, GitHubInstallation{
		InstallationID: 743, AccountID: 744, AccountLogin: "user", AccountType: "User",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, repo := range []Repository{
		{ID: "org-baseline", Type: RepositoryTypeInstallation, FullName: "org/new", InstallationID: &org.ID},
		{ID: "org-active", Type: RepositoryTypeInstallation, FullName: "org/old", InstallationID: &org.ID, BaselineFinishedAt: &now},
		{ID: "user-baseline", Type: RepositoryTypeInstallation, FullName: "user/new", InstallationID: &personal.ID},
		{ID: "public", Type: RepositoryTypeExternal, FullName: "org/public", InstallationID: &org.ID},
	} {
		if _, err := data.Repositories().Upsert(ctx, repo); err != nil {
			t.Fatal(err)
		}
	}
	if err := data.Installations().Uninstall(ctx, org.InstallationID); err != nil {
		t.Fatal(err)
	}
	preview, err := data.Repositories().PreviewMonitorCleanup(ctx, org.InstallationID, MonitorCleanupBaseline)
	if err != nil || len(preview.Repositories) != 1 || preview.Repositories[0].ID != "org-baseline" {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	if err := data.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, MonitorCleanupBaseline, "wrong"); !errors.Is(err, ErrConflict) {
		t.Fatalf("incorrect confirmation: %v", err)
	}
	if err := data.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, MonitorCleanupBaseline, preview.Confirmation); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Repositories().Get(ctx, "org-baseline"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("baseline repo still exists: %v", err)
	}
	for _, id := range []string{"org-active", "user-baseline", "public"} {
		if _, err := data.Repositories().Get(ctx, id); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestMonitorCleanupTransaction(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		exerciseMonitorCleanupTransaction(t, openTestStore(t))
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		dsn := os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL")
		if dsn == "" {
			t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
		}
		data, err := Open(t.Context(), config.DatabaseConfig{
			Driver: "postgres", URL: newForkSyncUpgradeSchema(t, dsn), MaxOpenConns: 4,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = data.Close() })
		exerciseMonitorCleanupTransaction(t, data)
	})
}

func exerciseMonitorCleanupTransaction(t *testing.T, data Store) {
	ctx := t.Context()
	org, err := data.Installations().Upsert(ctx, GitHubInstallation{
		InstallationID: 811, AccountID: 812, AccountType: "Organization", AccountLogin: "example",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := data.Installations().SetModuleScope(ctx, org.InstallationID, true, true); err != nil {
		t.Fatal(err)
	}
	githubID := int64(900)
	repo, err := data.Repositories().Upsert(ctx, Repository{
		Type: RepositoryTypeInstallation, InstallationID: &org.ID, GitHubRepoID: &githubID, FullName: "example/fork",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.RepoStatSnapshots().Upsert(ctx, RepoStatSnapshot{
		RepositoryID: repo.ID, Metric: MetricStargazers, Value: 42, SampleDate: time.Now().UTC().Format("2006-01-02"),
	}); err != nil {
		t.Fatal(err)
	}
	if trend, err := data.StarTrend(ctx, 1); err != nil || len(trend) != 1 || trend[0].Total != 42 {
		t.Fatalf("active organization's star trend: %+v %v", trend, err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, ForkSyncState{
		GitHubRepoID: githubID, InstallationID: org.InstallationID, FullName: repo.FullName,
	}); err != nil {
		t.Fatal(err)
	}
	ordinary, err := data.Events().Create(ctx, Event{
		RepositoryID: &repo.ID, Kind: WorkItemKindPR, DedupeFingerprint: "ordinary", OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	fork, err := data.Events().Create(ctx, Event{
		RepositoryID: &repo.ID, Kind: ForkSyncKind, DedupeFingerprint: "fork", OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []NotificationOutbox{
		{ID: "ordinary-event", EventID: &ordinary.ID},
		{ID: "ordinary-json", BodyJSON: map[string]any{"repository_id": repo.ID, "kind": WorkItemKindPR}},
		{ID: "scoped-report", BodyJSON: map[string]any{"digest": true, "monitor_digest_repositories": map[string]string{repo.ID: org.ID}}},
		{ID: "other-installation-report", BodyJSON: map[string]any{"digest": true, "monitor_digest_repositories": map[string]string{repo.ID: "other-installation"}}},
		{ID: "legacy-report", BodyJSON: map[string]any{"report": "weekly"}},
		{ID: "legacy-digest", BodyJSON: map[string]any{"digest": true}},
		{ID: "legacy-name", BodyJSON: map[string]any{"repository": repo.FullName}},
		{ID: "fork-event", EventID: &fork.ID, BodyJSON: map[string]any{"repository_id": repo.ID}},
		{ID: "fork-json", BodyJSON: map[string]any{"repository_id": repo.ID, "kind": ForkSyncKind}},
	} {
		input.IdempotencyKey = input.ID
		if _, err := data.Outbox().Create(ctx, input); err != nil {
			t.Fatal(err)
		}
	}
	preview := func(mode MonitorCleanupMode) MonitorCleanupPreview {
		t.Helper()
		p, err := data.Repositories().PreviewMonitorCleanup(ctx, org.InstallationID, mode)
		if err != nil || p.Counts["repositories"] != 1 || p.Counts["events"] != 1 || p.Counts["outbox"] != 4 {
			t.Fatalf("preview: %+v, %v", p, err)
		}
		return p
	}
	all := preview(MonitorCleanupAll)
	abort := errors.New("audit failure")
	if err := data.WithTx(ctx, func(tx Store) error {
		if err := tx.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, all.Mode, all.Confirmation); err != nil {
			return err
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatalf("rollback: %v", err)
	}
	if p := preview(MonitorCleanupAll); p.Confirmation != all.Confirmation {
		t.Fatal("rollback changed preview")
	}

	started := time.Now().UTC().Add(-time.Second)
	for _, claim := range []struct{ id, token string }{{"ordinary-event", "started"}, {"ordinary-json", "waiting"}} {
		if _, err := data.(*storeImpl).client.NotificationOutbox.UpdateOneID(claim.id).
			SetStatus(OutboxSending).SetClaimToken(claim.token).SetLockedUntil(time.Now().Add(time.Minute)).Save(ctx); err != nil {
			t.Fatal(err)
		}
	}
	stop := preview(MonitorCleanupStop)
	queued := make(chan struct{})
	resume := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(queued)
		select {
		case <-resume:
		case <-ctx.Done():
			result <- ctx.Err()
			return
		}
		result <- WithMonitorRepository(ctx, data, repo, started, func(Store) error {
			return errors.New("stale monitoring task reached its write callback")
		})
	}()
	<-queued
	if err := data.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, stop.Mode, stop.Confirmation); err != nil {
		t.Fatal(err)
	}
	if stats, err := data.Dashboard(ctx); err != nil || stats.ReposBaseline != 0 {
		t.Fatalf("disabled organization counted in dashboard: %+v %v", stats, err)
	}
	if trend, err := data.StarTrend(ctx, 1); err != nil || len(trend) != 0 {
		t.Fatalf("disabled organization counted in star trend: %+v %v", trend, err)
	}
	if got, err := data.Outbox().CountByStatus(ctx, OutboxCancelled); err != nil || got != 4 {
		t.Fatalf("cancelled outbox: %d, %v", got, err)
	}
	if active, err := data.Outbox().HasActiveClaim(ctx, "ordinary-json", "waiting"); err != nil || active {
		t.Fatalf("cancelled claim still active: %v %v", active, err)
	}
	current, err := data.Installations().GetByInstallationID(ctx, org.InstallationID)
	if err != nil || current.AllowsMonitor() || !current.AllowsForkSync() {
		t.Fatalf("independent module scope: %+v %v", current, err)
	}
	if err := data.Installations().SetModuleScope(ctx, org.InstallationID, true, true); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if err := <-result; !errors.Is(err, ErrConflict) {
		t.Fatalf("stale monitor write: %v", err)
	}

	all = preview(MonitorCleanupAll)
	if _, _, err := data.WorkItems().UpsertIfNewer(ctx, WorkItem{
		RepositoryID: repo.ID, Number: 1, Kind: WorkItemKindPR, State: "open", SourceUpdatedAt: time.Now().UTC(),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := data.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, all.Mode, all.Confirmation); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed preview should conflict: %v", err)
	}
	all = preview(MonitorCleanupAll)
	if err := data.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, all.Mode, all.Confirmation); err != nil {
		t.Fatal(err)
	}
	if sent, err := data.Outbox().MarkSentWithToken(ctx, "ordinary-event", "started"); err != nil || !sent.Applied {
		t.Fatalf("actual delivery outcome lost after purge: %+v %v", sent, err)
	}
	if _, err := data.Repositories().Get(ctx, repo.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary repository still exists: %v", err)
	}
	if _, err := data.Events().Get(ctx, ordinary.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary event still exists: %v", err)
	}
	if _, err := data.Events().Get(ctx, fork.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Get(ctx, githubID); err != nil {
		t.Fatal(err)
	}
	if got, err := data.Outbox().CountByStatus(ctx, OutboxPending); err != nil || got != 5 {
		t.Fatalf("preserved fork and unassociated outbox: %d, %v", got, err)
	}
	if got, err := data.Outbox().CountByStatus(ctx, OutboxCancelled); err != nil || got != 3 {
		t.Fatalf("preserved cancellation records: %d, %v", got, err)
	}
}

func TestMonitorCleanupHistoricalEvidence(t *testing.T) {
	data := openTestStore(t)
	ctx := t.Context()
	const oldID = 861
	binding := "missing-local-id"
	for _, fixture := range []struct {
		id       string
		fullName string
		githubID int64
	}{
		{"verified", "former/fork", 951},
		{"same-name-other-repo", "former/other", 952},
		{"ambiguous", "former/ambiguous", 953},
	} {
		if _, err := data.Repositories().Upsert(ctx, Repository{
			ID: fixture.id, Type: RepositoryTypeInstallation, InstallationID: &binding,
			GitHubRepoID: &fixture.githubID, FullName: fixture.fullName,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []WebhookDelivery{
		{DeliveryID: "old-created", Payload: []byte(`{"installation":{"id":861,"account":{"id":862,"login":"former","type":"Organization"}},"repositories":[{"id":951,"full_name":"former/fork"},{"id":900,"full_name":"former/other"},{"id":953,"full_name":"former/ambiguous"}]}`)},
		{DeliveryID: "other-created", Payload: []byte(`{"installation":{"id":863,"account":{"id":862,"login":"renamed","type":"Organization"}},"repositories":[{"id":953,"full_name":"former/ambiguous"}]}`)},
	} {
		entry.Status = DeliveryProcessed
		entry.EventType = "installation"
		entry.ReceivedAt = time.Now().UTC()
		if _, err := data.WebhookDeliveries().Create(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	targets, err := data.Repositories().MonitorCleanupTargets(ctx)
	if err != nil || len(targets.Organizations) != 1 || len(targets.Unconfirmed) != 2 ||
		targets.Organizations[0].AccountID != 862 || !targets.Organizations[0].Revoked {
		t.Fatalf("targets: %+v, %v", targets, err)
	}
	preview, err := data.Repositories().PreviewMonitorCleanup(ctx, oldID, MonitorCleanupAll)
	if err != nil || len(preview.Repositories) != 1 || preview.Repositories[0].ID != "verified" {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	if err := data.Repositories().ApplyMonitorCleanup(ctx, oldID, preview.Mode, preview.Confirmation); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"same-name-other-repo", "ambiguous"} {
		if _, err := data.Repositories().Get(ctx, id); err != nil {
			t.Fatalf("unconfirmed repo deleted: %s %v", id, err)
		}
	}
}
