package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/auth"
	"github.com/Silentely/Repo-Sentinel/internal/forksync"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/go-chi/chi/v5"
)

func TestForkSyncRetryQueuesOnlyEligibleRepositories(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	for _, id := range []int64{41, 42} {
		if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range []store.ForkSyncState{
		{GitHubRepoID: 1, InstallationID: 41, Authorized: true},
		{GitHubRepoID: 2, InstallationID: 42, Authorized: true},
		{GitHubRepoID: 3, InstallationID: 41, Authorized: true, Disabled: true},
		{GitHubRepoID: 4, InstallationID: 41, Authorized: true, ErrorCode: "github_http_404"},
		{GitHubRepoID: 6, InstallationID: 41, Authorized: true},
	} {
		if _, err := fixture.store.ForkSyncStates().Upsert(ctx, state); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.store.Installations().SetModuleScope(ctx, 42, true, false); err != nil {
		t.Fatal(err)
	}
	settings := forksync.DefaultSettings()
	rawSettings, _ := json.Marshal(settings)
	if _, err := fixture.store.Settings().Upsert(ctx, store.SystemSetting{Key: forksync.SettingsKey, ValueJSON: rawSettings}); err != nil {
		t.Fatal(err)
	}
	paused := (forksync.RepositoryPolicy{Strategy: forksync.PR}).Disable("paused", time.Now())
	rawPolicy, _ := json.Marshal(paused)
	if _, err := fixture.store.Settings().Upsert(ctx, store.SystemSetting{Key: forksync.PolicyKey(1), ValueJSON: rawPolicy}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/fork-sync/runs/retry", strings.NewReader("{}")).WithContext(ctx)
	response := httptest.NewRecorder()
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	srv.writeQueuedForkSyncRun(response, request, forksync.RunRequest{Mode: "check", RepositoryIDs: []int64{1, 2, 3, 4, 5, 6}}, "retry")
	if response.Code != http.StatusAccepted {
		t.Fatalf("retry status=%d body=%s", response.Code, response.Body.String())
	}
	run, err := fixture.store.ForkSyncRuns().ClaimNext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var payload forksync.RunRequest
	if err := json.Unmarshal(run.Config, &payload); err != nil || !reflect.DeepEqual(payload.RepositoryIDs, []int64{6}) {
		t.Fatalf("queued repositories=%v err=%v", payload.RepositoryIDs, err)
	}
}

func TestForkSyncDisableAndRestorePreservesPolicyAndAudits(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 91}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.store.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 910, InstallationID: 91, Authorized: true, ErrorCode: "github_http_404"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.store.Settings().Upsert(ctx, store.SystemSetting{Key: forksync.PolicyKey(910), ValueJSON: json.RawMessage(`{"strategy":"pr","period_minutes":45}`)}); err != nil {
		t.Fatal(err)
	}
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	request := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, "/api/v1/fork-sync/repositories/"+path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		ctxWithSession := context.WithValue(r.Context(), sessionContextKey, auth.Session{AdminID: "admin"})
		r = r.WithContext(ctxWithSession)
		response := httptest.NewRecorder()
		if path == "disable" {
			srv.setForkSyncRepositoriesDisabled(response, r)
		} else {
			srv.setForkSyncRepositoriesRestored(response, r)
		}
		return response
	}
	if response := request("disable", `{"repository_ids":[910],"reason":"历史备份"}`); response.Code != http.StatusOK {
		t.Fatalf("disable status=%d body=%s", response.Code, response.Body.String())
	}
	config := forksync.DefaultSettings()
	policy, err := forksync.LoadPolicy(ctx, fixture.store.Settings(), config, 910)
	if err != nil || !policy.UserDisabled() || policy.DisabledPreviousStrategy != forksync.PR {
		t.Fatalf("disabled policy=%+v err=%v", policy, err)
	}
	if response := request("restore", `{"repository_ids":[910]}`); response.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", response.Code, response.Body.String())
	}
	policy, err = forksync.LoadPolicy(ctx, fixture.store.Settings(), config, 910)
	if err != nil || policy.Strategy != forksync.PR || policy.PeriodMinutes != 45 || policy.UserDisabled() {
		t.Fatalf("restored policy=%+v err=%v", policy, err)
	}
	state, err := fixture.store.ForkSyncStates().Get(ctx, 910)
	if err != nil || state.Disabled {
		t.Fatalf("user pause altered GitHub Disabled state: %+v err=%v", state, err)
	}
	audits, err := fixture.store.Audits().List(ctx, 10, 0)
	if err != nil || len(audits) != 2 || audits[0].Action != "fork_sync.repositories.restore" || audits[1].Action != "fork_sync.repositories.disable" {
		t.Fatalf("unexpected audits: %+v err=%v", audits, err)
	}
}

func TestSaveInstallationScopeBackfillsVerifiedAccountID(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 42, AccountLogin: "old"}); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/app/installations" {
			t.Errorf("unexpected GitHub request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[{"id":42,"account":{"id":84,"login":"renamed","type":"Organization"}}]`))
	}))
	defer mock.Close()
	client := githubx.NewAppClient(42, "")
	client.Configure(42, "", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))
	client.BaseURL, client.HTTP = mock.URL, mock.Client()
	route := chi.NewRouteContext()
	route.URLParams.Add("id", "42")
	request := httptest.NewRequest(http.MethodPut, "/api/v1/github/installations/42/scope",
		strings.NewReader(`{"monitor_enabled":false,"fork_sync_enabled":true}`)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, route))
	response := httptest.NewRecorder()
	srv := &server{dependencies: Dependencies{Store: fixture.store, AppClient: client}}
	srv.handleInstallationScope(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("save scope status=%d body=%s", response.Code, response.Body.String())
	}
	installation, err := fixture.store.Installations().GetByInstallationID(ctx, 42)
	if err != nil || installation.AccountID != 84 || installation.AccountLogin != "renamed" ||
		installation.MonitorEnabled || !installation.ForkSyncEnabled {
		t.Fatalf("unexpected installation: %+v (%v)", installation, err)
	}
}
