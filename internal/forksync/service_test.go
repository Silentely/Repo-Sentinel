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

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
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
	repoID := int64(2)
	if _, err := data.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, InstallationID: &installation.ID,
		GitHubRepoID: &repoID, FullName: "fork/repo", Owner: "fork", Name: "repo",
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
		if r.Method != http.MethodGet {
			nonGET.Add(1)
		}
		if requireReadToken.Load() && r.Header.Get("Authorization") != "Bearer read-fixture" {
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
			if request.Permissions["contents"] == "read" && request.Permissions["pull_requests"] == "read" {
				fmt.Fprint(w, `{"token":"read-fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read","pull_requests":"read","metadata":"read"}}`)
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
			fmt.Fprint(w, `{"repositories":[{"id":2,"full_name":"fork/repo","fork":true}]}`)
		case r.URL.Path == "/repos/fork/repo":
			fmt.Fprint(w, `{"id":2,"full_name":"fork/repo","fork":true,"default_branch":"main","parent":{"id":3,"full_name":"parent/repo","default_branch":"main"}}`)
		case r.URL.Path == "/repos/fork/repo/branches/main":
			fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, forkSHA)
		case r.URL.Path == "/repos/parent/repo/branches/main":
			fmt.Fprintf(w, `{"commit":{"sha":%q}}`, parentSHA)
		case strings.Contains(r.URL.Path, "/compare/"):
			if readFailures.Load() > 0 {
				readFailures.Add(-1)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fmt.Fprint(w, `{"status":"ahead","ahead_by":1}`)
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
	}{
		{"dry_run", "[]", "skipped", 0},
		{"check", "[2]", "skipped", 0},
		{"sync", "[2]", "synced", 1},
		{"dry_run", "[2]", "would_fast_forward", 1},
		{"sync", "[]", "behind", 1},
		{"check", "[2]", "behind", 1},
	} {
		if tc.wantStatus == "would_fast_forward" {
			if token := service.GitHub.CachedReadInstallationToken(1); token != "" {
				t.Fatal("write token was accepted as a cached read token")
			}
			if _, err := service.GitHub.ReadInstallationToken(ctx, 1); err != nil {
				t.Fatal(err)
			}
		}
		if tc.wantStatus == "behind" {
			if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: PolicyKey(2), ValueJSON: json.RawMessage(`{"strategy":"monitor"}`)}); err != nil {
				t.Fatal(err)
			}
		}
		if tc.mode == "check" && tc.wantStatus != "skipped" {
			readFailures.Store(2)
		}
		before := nonGET.Load()
		requireReadToken.Store(tc.mode != "sync" && tc.wantStatus != "skipped")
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
		if tc.wantStatus == "skipped" && items[0].ErrorCode != "token_unavailable" {
			t.Fatalf("unexpected cold-cache result: %+v", items[0])
		}
		if tc.mode == "check" && tc.wantStatus != "skipped" {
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
	if err != nil || len(alerts) != 4 {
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
		out, err := openSyncPR(ctx, client, "read-token", fork, Outcome{Inspection: inspection}, authorize, beforeWrite, nil,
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
