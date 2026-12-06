package forksync

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestSyncWithAutomaticSchedulingDisabled(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	installation, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1})
	if err != nil {
		t.Fatal(err)
	}
	repoID := int64(99)
	if _, err := data.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, InstallationID: &installation.ID,
		GitHubRepoID: &repoID, FullName: "ordinary/repo", Owner: "ordinary", Name: "repo",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Channels().Upsert(ctx, store.NotificationChannel{ID: "summary", ChannelType: "telegram", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	forkSHA, parentSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
	var writes atomic.Int32
	var nonGET atomic.Int32
	var requireReadToken atomic.Bool
	var readFailures atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.URL.Path != "/app/installations/1/access_tokens" {
			nonGET.Add(1)
		}
		if r.Method == http.MethodGet && requireReadToken.Load() && r.Header.Get("Authorization") != "Bearer read-fixture" {
			t.Errorf("read-only operation used an unexpected credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/app/installations/1/access_tokens" && r.Method == http.MethodPost:
			var request struct {
				Permissions map[string]string
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			if request.Permissions["contents"] == "read" && len(request.Permissions) == 1 {
				fmt.Fprint(w, `{"token":"read-fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read","metadata":"read"}}`)
				return
			}
			fmt.Fprint(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"write"}}`)
		case r.URL.Path == "/repos/fork/repo/git/refs/heads/main" && r.Method == http.MethodPatch:
			writes.Add(1)
			fmt.Fprintf(w, `{"object":{"sha":%q}}`, parentSHA)
		case r.Method != http.MethodGet:
			t.Errorf("unexpected write: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		case r.URL.Path == "/installation/repositories":
			fmt.Fprint(w, `{"repositories":[{"id":2,"full_name":"fork/repo","fork":true},{"id":99,"full_name":"ordinary/repo","fork":false}]}`)
		case r.URL.Path == "/repos/fork/repo":
			fmt.Fprint(w, `{"id":2,"full_name":"fork/repo","fork":true,"default_branch":"main","parent":{"id":3,"full_name":"parent/repo","default_branch":"main"}}`)
		case r.URL.Path == "/repos/fork/repo/branches/main":
			fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, forkSHA)
		case r.URL.Path == "/repos/fork/repo/branches/dev":
			fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":true}`, forkSHA)
		case r.URL.Path == "/repos/fork/repo/branches/upstream-unstable":
			http.NotFound(w, r)
		case r.URL.Path == "/repos/parent/repo/branches/main":
			fmt.Fprintf(w, `{"commit":{"sha":%q}}`, parentSHA)
		case r.URL.Path == "/repos/parent/repo/branches/dev":
			fmt.Fprintf(w, `{"commit":{"sha":%q}}`, parentSHA)
		case strings.Contains(r.URL.Path, "/compare/"):
			if readFailures.Load() > 0 {
				readFailures.Add(-1)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fmt.Fprint(w, `{"status":"ahead","ahead_by":1}`)
		case r.URL.Path == "/repos/fork/repo/pulls":
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/repos/fork/repo/rules/branches/main":
			fmt.Fprint(w, `[]`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	service := &Service{Store: data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), GitHub: &githubx.AppClient{
		AppID: 42, PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		HTTP: server.Client(), BaseURL: server.URL,
	}}
	if err := service.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if runs, _, err := data.ForkSyncRuns().List(ctx, store.ListFilter{}); err != nil || len(runs) != 0 {
		t.Fatalf("automatic scheduling with Enabled=false: %v (%v)", runs, err)
	}
	if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: SettingsKey, ValueJSON: json.RawMessage(`{"default_strategy":"direct","notify_summary":true}`)}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode       string
		ids        string
		wantStatus string
		wantWrites int32
		strategy   string
	}{
		{"dry_run", "[]", "would_fast_forward", 0, ""},
		{"check", "[2]", "behind", 0, ""},
		{"sync", "[2]", "synced", 1, ""},
		{"dry_run", "[2]", "would_fast_forward", 1, ""},
		{"sync", "[2]", "behind", 1, "pr"},
		{"sync", "[]", "behind", 1, "monitor"},
		{"check", "[2]", "behind", 1, ""},
	} {
		if tc.strategy != "" {
			policy := json.RawMessage(fmt.Sprintf(`{"strategy":%q}`, tc.strategy))
			if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: PolicyKey(2), ValueJSON: policy}); err != nil {
				t.Fatal(err)
			}
		}
		if tc.mode == "check" {
			readFailures.Store(2)
		}
		before := nonGET.Load()
		requireReadToken.Store(tc.mode != "sync")
		run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: tc.mode, Config: json.RawMessage(fmt.Sprintf(`{"mode":%q,"repository_ids":%s}`, tc.mode, tc.ids))})
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		requireReadToken.Store(false)
		items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
		if err != nil || len(items) != 1 || items[0].Status != tc.wantStatus || writes.Load() != tc.wantWrites {
			t.Fatalf("%s: items=%+v, writes=%d, err=%v", tc.mode, items, writes.Load(), err)
		}
		if tc.mode != "sync" && nonGET.Load() != before {
			t.Fatalf("%s made a non-GET request", tc.mode)
		}
		if items[0].GitHubRepoID != 2 {
			t.Fatalf("expected only the verified fork: %+v", items)
		}
		if tc.strategy == "pr" {
			row, err := data.ForkSyncStates().Get(ctx, 2)
			if err != nil || row.Status != "behind" || row.ErrorCode != "pull_requests_read_required" ||
				row.PRNumber != 0 || row.PRURL != "" || items[0].ErrorCode != row.ErrorCode {
				t.Fatalf("PR access denial must keep the inspection and mark the PR unknown: row=%+v item=%+v err=%v", row, items[0], err)
			}
		}
		if tc.mode == "check" {
			history := items[0].AttemptHistory
			if len(history) != 3 || items[0].Attempts != 3 {
				t.Fatalf("expected initial attempt and two retries: %+v", items[0])
			}
			for i, attempt := range history {
				wantResult := "failed"
				if i == 2 {
					wantResult = "behind"
				}
				if attempt.Number != i+1 || attempt.Result != wantResult ||
					(attempt.ErrorCode == "") != (i == 2) || attempt.StartedAt.IsZero() ||
					attempt.DurationMS != attempt.FinishedAt.Sub(attempt.StartedAt).Milliseconds() {
					t.Fatalf("invalid attempt: %+v", attempt)
				}
			}
		}
	}
	// A subsequent scheduler tick must not deliver either completed run again.
	if err := service.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	alerts, _, err := data.Outbox().List(ctx, store.ListFilter{})
	if err != nil || len(alerts) != 5 {
		t.Fatalf("expected one summary for each non-preview run: %+v (%v)", alerts, err)
	}
	seen := make(map[any]bool)
	for _, alert := range alerts {
		runID := alert.BodyJSON["run_id"]
		if alert.BodyJSON["action"] != "summary" || runID == nil || seen[runID] {
			t.Fatalf("unexpected or duplicate summary: %+v", alert)
		}
		seen[runID] = true
	}
	if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: SettingsKey, ValueJSON: json.RawMessage(`{"enabled":true}`)}); err != nil {
		t.Fatal(err)
	}
	if err := service.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if scheduled, _, err := data.ForkSyncRuns().List(ctx, store.ListFilter{Kind: "scheduled"}); err != nil || len(scheduled) != 1 || scheduled[0].FinishedAt == nil {
		t.Fatalf("recent manual run prevented due scheduled run: %+v (%v)", scheduled, err)
	}
	mappings := data.ForkSyncBranchMappings()
	if err := mappings.Replace(ctx, 2, 1, []store.ForkSyncBranchMapping{
		{SourceBranch: "dev", TargetBranch: "dev", Enabled: true, Strategy: "direct"},
		{SourceBranch: "unstable", TargetBranch: "upstream-unstable", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"dry_run", "check"} {
		before := nonGET.Load()
		run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{
			Trigger: "manual", Mode: mode, Config: json.RawMessage(fmt.Sprintf(`{"mode":%q,"repository_ids":[2]}`, mode)),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
		if err != nil || len(items) != 2 || nonGET.Load() != before {
			t.Fatalf("mapped %s: %+v, %v", mode, items, err)
		}
		for _, item := range items {
			want := "failed"
			if item.TargetBranch == "dev" {
				want = "behind"
				if mode == "dry_run" {
					want = "would_open_pr"
				}
			}
			if item.MappingID == "" || item.Status != want {
				t.Fatalf("mapped %s item: %+v", mode, item)
			}
		}
	}
	rows, err := mappings.List(ctx, 2)
	if err != nil || len(rows) != 2 || rows[0].LastResult == nil || rows[1].LastResult == nil ||
		rows[0].LastResult.Status != "behind" || rows[1].LastResult.Status != "failed" {
		t.Fatalf("independent mapping state: %+v, %v", rows, err)
	}
}

type abortRunCommitStore struct {
	store.Store
}

var errSimulatedCrash = errors.New("simulated crash before commit")

func (s abortRunCommitStore) WithTx(ctx context.Context, fn func(store.Store) error) error {
	return s.Store.WithTx(ctx, func(tx store.Store) error {
		if err := fn(tx); err != nil {
			return err
		}
		return errSimulatedCrash
	})
}

func TestForkSyncSummarySurvivesRunCommitAndRecovery(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "recovery.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	if _, err := data.Channels().Upsert(ctx, store.NotificationChannel{ID: "summary", ChannelType: "telegram", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: SettingsKey, ValueJSON: json.RawMessage(`{"notify_summary":true}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "check"}); err != nil {
		t.Fatal(err)
	}
	run, err := data.ForkSyncRuns().ClaimNext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.NotifySummary = true
	service := &Service{Store: abortRunCommitStore{data}}
	if err := service.finishRun(ctx, settings, run, "completed"); !errors.Is(err, errSimulatedCrash) {
		t.Fatalf("expected simulated crash, got %v", err)
	}
	assertStored := func(status string, summaries int) {
		t.Helper()
		got, err := data.ForkSyncRuns().Get(ctx, run.ID)
		if err != nil || got.Status != status {
			t.Fatalf("run=%+v, err=%v", got, err)
		}
		alerts, _, err := data.Outbox().List(ctx, store.ListFilter{})
		if err != nil || len(alerts) != summaries {
			t.Fatalf("outbox=%+v, err=%v", alerts, err)
		}
		if summaries > 0 && (alerts[0].BodyJSON["run_id"] != run.ID || alerts[0].BodyJSON["status"] != status) {
			t.Fatalf("unexpected summary: %+v", alerts[0])
		}
	}
	assertStored("running", 0)
	// Recover the abandoned run, then restart again immediately after commit.
	for range 2 {
		recovered := &Service{Store: data}
		if err := recovered.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		assertStored("interrupted", 1)
	}
}

func TestReuseSyncPRRefreshesOnlyGeneratedText(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "pr.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	oldSHA, baseSHA, headSHA := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	intent := syncPRIntent{Nonce: "test", AppID: 42, BotLogin: "sync[bot]", InstallationID: 1, RepositoryID: 2,
		ParentID: 3, BaseRef: "main", HeadRef: "trunk", BaseSHA: baseSHA, HeadSHA: oldSHA}
	input := githubx.ForkSyncPullRequestInput{Repository: "fork/repo", ParentRepository: "parent/repo", Base: "main", Head: "trunk"}
	title := "Sync upstream parent/repo"
	var body atomic.Value
	body.Store(syncPRBody(input, baseSHA, oldSHA) + "\n\n" + intent.marker())
	var updates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/fork/repo/branches/main":
			fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, baseSHA)
		case "/repos/parent/repo/branches/trunk":
			fmt.Fprintf(w, `{"commit":{"sha":%q}}`, headSHA)
		case "/repos/fork/repo/pulls", "/repos/fork/repo/pulls/7":
			if r.Method == http.MethodPatch && r.URL.Path == "/repos/fork/repo/pulls/7" {
				var patch syncPRText
				if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || patch.Title != title {
					t.Errorf("invalid update: %+v (%v)", patch, err)
				}
				body.Store(patch.Body)
				updates.Add(1)
			} else if r.Method != http.MethodGet {
				t.Errorf("unexpected write: %s %s", r.Method, r.URL.Path)
			}
			payload := fmt.Sprintf(`{"number":7,"state":"open","title":%q,"body":%q,"html_url":"https://github.com/fork/repo/pull/7","user":{"login":"sync[bot]"},"mergeable":true,"base":{"ref":"main","repo":{"id":2}},"head":{"ref":"trunk","repo":{"id":3}}}`, title, body.Load())
			if r.URL.Path == "/repos/fork/repo/pulls" {
				payload = "[" + payload + "]"
			}
			fmt.Fprint(w, payload)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := &githubx.AppClient{AppID: 42, HTTP: server.Client(), BaseURL: server.URL}
	svc := &Service{Store: data, GitHub: client}
	if err := svc.saveSyncPRIntent(ctx, intent); err != nil {
		t.Fatal(err)
	}
	fork := githubx.ForkDetails{RepositoryIdentity: githubx.RepositoryIdentity{ID: 2, FullName: "fork/repo", DefaultBranch: "main"},
		Parent: &githubx.RepositoryIdentity{ID: 3, FullName: "parent/repo", DefaultBranch: "trunk"}}
	inspection := Inspection{ForkSHA: baseSHA, ParentSHA: headSHA, ProtectionKnown: true}
	authorize := func(context.Context, string) (string, error) { return "write-token", nil }
	beforeWrite := func(context.Context) error { return nil }
	reuse := func() {
		t.Helper()
		out, err := openSyncPR(ctx, client, "read-token", fork, defaultBranches(fork), Outcome{Inspection: inspection}, authorize, beforeWrite, nil,
			func(ctx context.Context, pr githubx.ForkSyncPullRequest, input githubx.ForkSyncPullRequestInput, inspection Inspection) error {
				return svc.refreshSyncPR(ctx, 1, "read-token", fork, inspection, pr, input, authorize, beforeWrite)
			})
		if err != nil || out.PRNumber != 7 || out.PRCreated {
			t.Fatalf("expected reused PR: %+v (%v)", out, err)
		}
	}
	body.Store(body.Load().(string) + "\nHuman notes")
	reuse()
	if updates.Load() != 0 {
		t.Fatal("updated manually edited PR")
	}
	body.Store(syncPRBody(input, baseSHA, oldSHA) + "\n\n" + intent.marker())
	reuse()
	reuse()
	if updates.Load() != 1 || body.Load() != syncPRBody(input, baseSHA, headSHA)+"\n\n"+intent.marker() {
		t.Fatalf("expected exactly one update with new SHA, got %d: %s", updates.Load(), body.Load())
	}
}

func TestColdStartWithoutTokenOrInventoryPersistsSkippedRun(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1}); err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "check", Config: json.RawMessage("{}")})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	run, err = data.ForkSyncRuns().Get(ctx, run.ID)
	if err != nil || run.Status != "skipped" || run.FinishedAt == nil {
		t.Fatalf("expected persisted skipped run, got %+v (%v)", run, err)
	}
	items, meta, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
	if err != nil || len(items) != 0 || meta.Total != 0 {
		t.Fatalf("empty inventory must not produce fabricated items: %+v (%v)", items, err)
	}
}

func TestCollectClearsInactivePermissionsOutsideRunSelection(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/1/access_tokens":
			fmt.Fprint(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"write"}}`)
		case "/installation/repositories":
			fmt.Fprint(w, `{"repositories":[{"id":2,"fork":true,"archived":true},{"id":3,"fork":true,"disabled":true},{"id":4,"fork":true}]}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	service := &Service{Store: data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), GitHub: &githubx.AppClient{
		AppID: 42, PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		HTTP: server.Client(), BaseURL: server.URL,
	}}
	installation, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, id := range []int64{2, 3, 4, 5} {
		if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{
			GitHubRepoID: id, InstallationID: 1, Authorized: true, LastCheckedAt: &now,
			ContentsRead: true, ContentsWrite: true, PullRequestsRead: true, PullRequestsWrite: true, WorkflowsRead: true, WorkflowsWrite: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	assertPermissions := func(id int64, authorized, archived, disabled, contents bool) {
		t.Helper()
		row, err := data.ForkSyncStates().Get(ctx, id)
		if err != nil || row.Authorized != authorized || row.Archived != archived || row.Disabled != disabled ||
			row.ContentsRead != contents || row.ContentsWrite != contents ||
			row.PullRequestsRead || row.PullRequestsWrite || row.WorkflowsRead || row.WorkflowsWrite {
			t.Fatalf("stale permissions or lifecycle state: %+v (%v)", row, err)
		}
	}
	work, _, err := service.collect(ctx, []store.GitHubInstallation{installation}, []int64{4}, DefaultSettings(), true, "sync")
	if err != nil || len(work) != 0 {
		t.Fatalf("expected no due work, got %+v (%v)", work, err)
	}
	assertPermissions(2, true, true, false, false)
	assertPermissions(3, true, false, true, false)
	assertPermissions(4, true, false, false, true)
	assertPermissions(5, false, false, false, false)

	if err := data.Installations().Uninstall(ctx, installation.InstallationID); err != nil {
		t.Fatal(err)
	}
	run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "check", Config: json.RawMessage(`{"repository_ids":[4]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	assertPermissions(4, false, false, false, false)
	items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
	if err != nil || len(items) != 1 || items[0].ErrorCode != "repository_not_authorized" {
		t.Fatalf("revoked selection must retain a terminal item: %+v (%v)", items, err)
	}
}

func TestUninstallWhileForkBatchIsRunning(t *testing.T) {
	testRevocationWhileForkBatchIsRunning(t, "installation", `{"action":"deleted","installation":{"id":42}}`, "unauthorized", true)
}

func TestRepositoryRemovalWhileForkBatchIsRunning(t *testing.T) {
	const payload = `{"action":"removed","installation":{"id":42},"repositories_removed":[{"id":2,"full_name":"fork/repo"}]}`
	t.Run("known fork", func(t *testing.T) {
		testRevocationWhileForkBatchIsRunning(t, "installation_repositories", payload, "unauthorized", true)
	})
	t.Run("first discovery", func(t *testing.T) {
		testRevocationWhileForkBatchIsRunning(t, "installation_repositories", payload, "unauthorized", false)
	})
}

func TestTargetInstallationChangesWhileForkBatchIsRunning(t *testing.T) {
	t.Run("target uninstalled before rebinding", func(t *testing.T) {
		testForkBatchScopeChange(t, "installation", `{"action":"deleted","installation":{"id":42}}`,
			"unauthorized", 43, false, "/installation/repositories")
	})
	t.Run("target version changed before rebinding", func(t *testing.T) {
		testForkBatchScopeChange(t, "installation", `{"action":"new_permissions_accepted","installation":{"id":42}}`,
			"unauthorized", 43, false, "/installation/repositories")
	})
	t.Run("bound installation suspended during inspection", func(t *testing.T) {
		testForkBatchScopeChange(t, "installation", `{"action":"suspend","installation":{"id":42,"suspended":"true"}}`,
			"unauthorized", 42, false, "/repos/fork/repo")
	})
}

func TestInactiveForkWhileBatchIsRunning(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
	}{
		{"archived", `{"action":"archived","installation":{"id":42},"repository":{"id":2,"full_name":"fork/repo","archived":true}}`},
		{"disabled", `{"action":"edited","installation":{"id":42},"repository":{"id":2,"full_name":"fork/repo","disabled":true}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testRevocationWhileForkBatchIsRunning(t, "repository", tc.payload, tc.name, true)
		})
	}
}

func testRevocationWhileForkBatchIsRunning(t *testing.T, event, payload, want string, known bool) {
	var binding int64
	if known {
		binding = 42
	}
	testForkBatchScopeChange(t, event, payload, want, binding, true, "/installation/repositories", "/repos/fork/repo")
}

func testForkBatchScopeChange(t *testing.T, event, payload, want string, binding int64, expectImmediate bool, pausePaths ...string) {
	t.Helper()
	for _, pauseAt := range pausePaths {
		t.Run(pauseAt, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork.db")})
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 42}); err != nil {
				t.Fatal(err)
			}
			if binding == 43 {
				if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: binding}); err != nil {
					t.Fatal(err)
				}
			}
			if binding != 0 {
				if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{
					GitHubRepoID: 2, InstallationID: binding, FullName: "fork/repo", Authorized: true, ContentsRead: true,
					ContentsWrite: true, PullRequestsRead: true, PullRequestsWrite: true, WorkflowsRead: true, WorkflowsWrite: true,
				}); err != nil {
					t.Fatal(err)
				}
			}
			assertScope := func() {
				t.Helper()
				state, err := data.ForkSyncStates().Get(ctx, 2)
				if binding == 0 {
					if !errors.Is(err, store.ErrNotFound) {
						t.Fatalf("stale inventory created a fork state: %+v (%v)", state, err)
					}
					return
				}
				status := "skipped"
				if want == "unauthorized" {
					status = want
				}
				if err != nil || state.InstallationID != binding || state.Authorized != (want != "unauthorized") || state.Status != status ||
					state.Archived != (want == "archived") || state.Disabled != (want == "disabled") ||
					state.ContentsRead || state.ContentsWrite || state.PullRequestsRead || state.PullRequestsWrite ||
					state.WorkflowsRead || state.WorkflowsWrite {
					t.Fatalf("revoked fork scope: %+v (%v)", state, err)
				}
			}
			key, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			reached, released := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == pauseAt && r.Header.Get("Authorization") != "Bearer previous-installation" {
					close(reached)
					select {
					case <-released:
					case <-r.Context().Done():
						return
					}
				}
				switch r.URL.Path {
				case "/app/installations/42/access_tokens":
					fmt.Fprint(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read"}}`)
				case "/app/installations/43/access_tokens":
					fmt.Fprint(w, `{"token":"previous-installation","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read"}}`)
				case "/installation/repositories":
					if r.Header.Get("Authorization") == "Bearer previous-installation" {
						fmt.Fprint(w, `{"repositories":[]}`)
						return
					}
					fmt.Fprint(w, `{"repositories":[{"id":2,"full_name":"fork/repo","fork":true}]}`)
				case "/repos/fork/repo":
					if pauseAt == "/installation/repositories" {
						t.Error("repository inspection used stale installation inventory")
					}
					fmt.Fprint(w, `{"id":2,"full_name":"fork/repo","fork":true,"default_branch":"main","parent":{"id":3,"full_name":"parent/repo","default_branch":"main"}}`)
				case "/repos/fork/repo/branches/main", "/repos/parent/repo/branches/main":
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, strings.Repeat("a", 40))
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			// Always release or cancel the blocked HTTP request before closing the server.
			defer cancel()
			service := &Service{Store: data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), GitHub: &githubx.AppClient{
				AppID: 42, PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
				HTTP: server.Client(), BaseURL: server.URL,
			}}
			run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "check"})
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- service.Tick(ctx) }()
			select {
			case <-reached:
			case err := <-done:
				t.Fatalf("batch ended before uninstall: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			live, err := data.ForkSyncRuns().Get(ctx, run.ID)
			if err != nil || live.Status != "running" {
				t.Fatalf("expected running batch before uninstall: %+v (%v)", live, err)
			}
			proc := &normalizer.Processor{Store: data}
			if _, err := proc.Process(ctx, event, "revocation", []byte(payload)); err != nil {
				t.Fatal(err)
			}
			if expectImmediate {
				assertScope()
			}
			close(released)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			assertScope()
			finished, err := data.ForkSyncRuns().Get(ctx, run.ID)
			if err != nil || finished.Status != "failed" || finished.FinishedAt == nil {
				t.Fatalf("unexpected batch result: %+v (%v)", finished, err)
			}
			items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
			if err != nil || len(items) != 1 || items[0].Status != "failed" || items[0].ErrorCode != "repository_not_authorized" {
				t.Fatalf("unexpected item result: %+v (%v)", items, err)
			}
		})
	}
}

type rebindConflictStore struct {
	store.Store
	repoID int64
}

func (s rebindConflictStore) ForkSyncBranchMappings() store.ForkSyncBranchMappingStore {
	return rebindConflictMappings{s.Store.ForkSyncBranchMappings(), s.Store.Installations(), s.repoID}
}

type rebindConflictMappings struct {
	store.ForkSyncBranchMappingStore
	installations store.InstallationStore
	repoID        int64
}

func (s rebindConflictMappings) RebindDiscovered(ctx context.Context, repoID, installationID int64, observed store.ForkSyncObservation) error {
	if repoID == s.repoID {
		if err := s.installations.SetModuleScope(ctx, installationID, false, false); err != nil {
			return err
		}
	}
	return s.ForkSyncBranchMappingStore.RebindDiscovered(ctx, repoID, installationID, observed)
}

func TestDiscoveryRebindsBranchMappingsOnlyForSameAccount(t *testing.T) {
	for _, tc := range []struct {
		name      string
		accountID int64
		listed    bool
		rebind    bool
		conflict  bool
		disabled  bool
	}{
		{"reinstall and rename", 101, true, true, false, false},
		{"repository transferred", 102, true, false, false, false},
		{"repository outside grant", 101, false, false, false, false},
		{"one rebind conflict leaves another account runnable", 101, true, false, true, false},
		{"rebind conflict with every mapping disabled", 101, true, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork.db")})
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
				InstallationID: 1, AccountID: 101, AccountType: "Organization", AccountLogin: "before",
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 2, InstallationID: 1}); err != nil {
				t.Fatal(err)
			}
			mappings := data.ForkSyncBranchMappings()
			if err := mappings.Replace(ctx, 2, 1, []store.ForkSyncBranchMapping{
				{SourceBranch: "dev", TargetBranch: "upstream-dev", Strategy: string(Direct), Enabled: !tc.disabled},
			}); err != nil {
				t.Fatal(err)
			}
			old, err := mappings.Snapshot(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			m := old.Mappings[0]
			finished := time.Now().UTC().Truncate(time.Second)
			if err := mappings.SaveResult(ctx, m, store.ForkSyncRunItem{
				GitHubRepoID: 2, MappingID: m.ID, MappingVersion: m.ConfigVersion, SourceBranch: m.SourceBranch,
				TargetBranch: m.TargetBranch, Status: "pending_pr", PRNumber: 42, FinishedAt: &finished,
			}); err != nil {
				t.Fatal(err)
			}
			if err := data.Installations().Uninstall(ctx, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
				InstallationID: 3, AccountID: tc.accountID, AccountType: "Organization", AccountLogin: "after",
			}); err != nil {
				t.Fatal(err)
			}
			if err := data.Installations().SetModuleScope(ctx, 3, false, true); err != nil {
				t.Fatal(err)
			}
			inst, err := data.Installations().GetByInstallationID(ctx, 3)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
				InstallationID: 4, AccountID: 104, AccountType: "User",
			}); err != nil {
				t.Fatal(err)
			}
			key, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/app/installations/3/access_tokens":
					fmt.Fprint(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read"}}`)
				case "/app/installations/4/access_tokens":
					fmt.Fprint(w, `{"token":"personal","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read"}}`)
				case "/installation/repositories":
					if r.Header.Get("Authorization") == "Bearer personal" {
						fmt.Fprint(w, `{"repositories":[{"id":6,"full_name":"personal/repo","fork":true}]}`)
					} else if tc.listed {
						fmt.Fprint(w, `{"repositories":[{"id":2,"full_name":"after/repo","fork":true}]}`)
					} else {
						fmt.Fprint(w, `{"repositories":[]}`)
					}
				case "/repos/after/repo":
					fmt.Fprint(w, `{"id":2,"full_name":"after/repo","fork":true,"default_branch":"main","parent":{"id":5,"full_name":"parent/repo","default_branch":"main"}}`)
				case "/repos/personal/repo":
					fmt.Fprint(w, `{"id":6,"full_name":"personal/repo","fork":true,"default_branch":"main","parent":{"id":5,"full_name":"parent/repo","default_branch":"main"}}`)
				case "/repos/after/repo/pulls/43":
					fmt.Fprint(w, `{"number":43,"state":"open"}`)
				case "/repos/after/repo/pulls/44":
					fmt.Fprint(w, `{"number":44,"state":"closed"}`)
				case "/repos/after/repo/branches/upstream-dev", "/repos/parent/repo/branches/dev",
					"/repos/personal/repo/branches/main", "/repos/parent/repo/branches/main":
					fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, strings.Repeat("a", 40))
				default:
					t.Errorf("unexpected GitHub request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer mock.Close()
			service := &Service{Store: data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), GitHub: &githubx.AppClient{
				AppID: 42, PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
				HTTP: mock.Client(), BaseURL: mock.URL,
			}}
			if tc.conflict {
				service.Store = rebindConflictStore{data, 2}
				request := RunRequest{Mode: "dry_run", RepositoryIDs: []int64{2, 6}}
				if tc.disabled {
					request.Targets = []RunTarget{{RepositoryID: 2, MappingID: m.ID}, {RepositoryID: 6}}
				}
				config, err := json.Marshal(request)
				if err != nil {
					t.Fatal(err)
				}
				run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{
					Trigger: "manual", Mode: request.Mode, Config: config,
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := service.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
				byRepo := make(map[int64]store.ForkSyncRunItem, len(items))
				for _, item := range items {
					byRepo[item.GitHubRepoID] = item
				}
				wantMappingID := m.ID
				if tc.disabled {
					wantMappingID = ""
				}
				if err != nil || len(items) != 2 || byRepo[2].Status != "skipped" ||
					byRepo[2].ErrorCode != "branch_mapping_rebind_conflict" || byRepo[2].Attempts != 0 ||
					byRepo[2].MappingID != wantMappingID || byRepo[6].Status != "already_current" {
					t.Fatalf("rebind conflict interrupted the batch or lost its reason: %+v (%v)", items, err)
				}
				return
			}
			work, _, err := service.collect(ctx, []store.GitHubInstallation{inst}, nil, DefaultSettings(), false, "check")
			if err != nil {
				t.Fatal(err)
			}
			current, err := mappings.Snapshot(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			got := current.Mappings[0]
			if !tc.rebind {
				if len(work) != 0 || got.InstallationID != 1 || current.Revision != old.Revision {
					t.Fatalf("unrelated grant inherited mapping: work=%+v snapshot=%+v", work, current)
				}
				return
			}
			if len(work) != 1 || work[0].policy.Strategy != Direct || work[0].item.TargetBranch != "upstream-dev" ||
				work[0].item.MappingVersion != got.ConfigVersion || got.InstallationID != 3 || got.ID != m.ID ||
				got.ConfigVersion == m.ConfigVersion || current.Revision == old.Revision || got.LastResult == nil ||
				got.LastResult.PRNumber != 42 || got.LastResult.MappingVersion != m.ConfigVersion {
				t.Fatalf("mapping or its history did not survive reinstall: work=%+v snapshot=%+v", work, current)
			}
			// A result from a request already sent by the old worker still
			// belongs to its old run, but cannot replace the active PR link.
			if err := mappings.SaveResult(ctx, m, *got.LastResult); err != nil {
				t.Fatal(err)
			}
			prs, err := mappings.PullRequests(ctx, 2)
			if err != nil || !prs[42].Open || prs[42].InstallationID != 3 || prs[42].MappingID != m.ID {
				t.Fatalf("open PR association lost: %+v (%v)", prs, err)
			}
			late := store.ForkSyncPullRequest{
				Number: 43, InstallationID: 1, MappingID: m.ID, SourceBranch: m.SourceBranch,
				TargetBranch: m.TargetBranch, Open: true, ObservedAt: finished,
			}
			if err := mappings.SaveConfirmedPullRequest(ctx, 2, late); err != nil {
				t.Fatal(err)
			}
			prs, err = mappings.PullRequests(ctx, 2)
			if pr := prs[43]; err != nil || !pr.Open || pr.Orphaned || pr.InstallationID != 3 ||
				pr.MappingID != m.ID || pr.SourceBranch != m.SourceBranch || pr.TargetBranch != m.TargetBranch {
				t.Errorf("first late PR result lost its mapping: %+v (%v)", pr, err)
			}
			closed := late
			closed.Number, closed.Open, closed.ObservedAt = 46, false, finished.Add(time.Second)
			if err := mappings.SavePullRequest(ctx, 2, closed, false); err != nil {
				t.Fatal(err)
			}
			delayedOpen := late
			delayedOpen.Number = closed.Number
			if err := mappings.SaveConfirmedPullRequest(ctx, 2, delayedOpen); err != nil {
				t.Fatal(err)
			}
			prs, err = mappings.PullRequests(ctx, 2)
			if pr := prs[closed.Number]; err != nil || pr.Open || pr.InstallationID != 3 ||
				pr.MappingID != m.ID || !pr.ObservedAt.Equal(closed.ObservedAt) {
				t.Fatalf("late open replaced the newer closed observation during rebind: %+v (%v)", pr, err)
			}

			legacy := late
			legacy.Number = 44
			if err := mappings.SavePullRequest(ctx, 2, legacy, false); err != nil {
				t.Fatal(err)
			}
			if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
				InstallationID: 7, AccountID: 107, AccountType: "Organization",
			}); err != nil {
				t.Fatal(err)
			}
			if err := data.Installations().Uninstall(ctx, 7); err != nil {
				t.Fatal(err)
			}
			foreign := legacy
			foreign.Number, foreign.InstallationID = 45, 7
			if err := mappings.SavePullRequest(ctx, 2, foreign, false); err != nil {
				t.Fatal(err)
			}
			item := work[0].item
			item.PRNumber = 42 // This is the one already inspected by the sync attempt.
			if err := service.reconcileTrackedPullRequests(ctx, work[0], branchPair{m.SourceBranch, m.TargetBranch}, item); err != nil {
				t.Fatal(err)
			}
			prs, err = mappings.PullRequests(ctx, 2)
			if pr := prs[44]; err != nil || pr.Open || pr.InstallationID != 3 || pr.MappingID != m.ID || prs[45].InstallationID != foreign.InstallationID || !prs[45].Open {
				t.Fatalf("legacy PR was not reconciled or a foreign account was changed: pr=%+v foreign=%+v (%v)", pr, prs[45], err)
			}

			run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{
				Trigger: "manual", Mode: "dry_run", Config: json.RawMessage(`{"repository_ids":[2]}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := service.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
			if err != nil || len(items) != 1 || items[0].MappingID != m.ID ||
				items[0].MappingVersion != got.ConfigVersion || items[0].Status != "already_current" ||
				items[0].SourceBranch != "dev" || items[0].TargetBranch != "upstream-dev" {
				t.Fatalf("restored mapping was not executed: %+v (%v)", items, err)
			}

		})
	}
}
