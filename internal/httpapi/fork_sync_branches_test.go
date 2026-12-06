package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Silentely/Repo-Sentinel/internal/auth"
	"github.com/Silentely/Repo-Sentinel/internal/forksync"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func mappingRequest(t *testing.T, method, body string, params map[string]string) *http.Request {
	t.Helper()
	route := chi.NewRouteContext()
	for key, value := range params {
		route.URLParams.Add(key, value)
	}
	ctx := context.WithValue(t.Context(), chi.RouteCtxKey, route)
	ctx = context.WithValue(ctx, sessionContextKey, auth.Session{AdminID: "admin"})
	request := httptest.NewRequest(method, "/api/v1/fork-sync", strings.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	return request
}

func TestForkSyncBranchListPaginationSearchAndCache(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 91}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.store.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 910, InstallationID: 91, FullName: "fork/repo", Authorized: true}); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	calls, requests := 0, 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/app/installations/91/access_tokens":
			var request struct {
				Permissions map[string]string `json:"permissions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Permissions["contents"] != "read" {
				t.Errorf("branch list requested a write credential: %+v %v", request, err)
			}
			fmt.Fprint(w, `{"token":"read","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read"}}`)
		case "/repos/fork/repo":
			fmt.Fprint(w, `{"id":910,"full_name":"fork/repo","fork":true,"parent":{"id":911,"full_name":"parent/repo"}}`)
		case "/repos/parent/repo/branches":
			calls++
			if r.URL.Query().Get("per_page") != "100" {
				t.Errorf("unbounded branch request: %s", r.URL)
			}
			type branch struct {
				Name string `json:"name"`
			}
			rows := []branch{{Name: "release/next"}}
			if r.URL.Query().Get("page") == "1" {
				for i := 1; i < 100; i++ {
					rows = append(rows, branch{Name: fmt.Sprintf("dev-%d", i)})
				}
			}
			_ = json.NewEncoder(w).Encode(rows)
		case "/repos/fork/repo/branches":
			http.Error(w, "untrusted credential material", http.StatusForbidden)
		default:
			t.Errorf("unexpected branch-list request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client := &githubx.AppClient{AppID: 42, PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), BaseURL: upstream.URL, HTTP: upstream.Client()}
	srv := &server{dependencies: Dependencies{Store: fixture.store, AppClient: client}}
	get := func(query string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := mappingRequest(t, http.MethodGet, "", map[string]string{"repoID": "910"})
		r.URL.RawQuery = query
		w := httptest.NewRecorder()
		srv.listForkSyncBranches(w, r)
		if w.Code != status {
			t.Fatalf("branch list status=%d body=%s", w.Code, w.Body.String())
		}
		return w
	}
	for _, page := range []int{1, 2, 1} {
		w := get(fmt.Sprintf("side=source&page=%d&q=release", page), http.StatusOK)
		var result struct {
			Items    []string `json:"items"`
			NextPage int      `json:"next_page"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || !reflect.DeepEqual(result.Items, []string{"release/next"}) ||
			(page == 1 && result.NextPage != 2) || (page == 2 && result.NextPage != 0) {
			t.Fatalf("branch search: %+v %v", result, err)
		}
	}
	if calls != 2 {
		t.Fatalf("branch pages were not cached: %d requests", calls)
	}
	w := get("side=target", http.StatusBadGateway)
	if strings.Contains(w.Body.String(), "untrusted credential") || !strings.Contains(w.Body.String(), "fork_sync_branches_unavailable") {
		t.Fatalf("unsafe upstream error: %s", w.Body.String())
	}
	before := requests
	pause := httptest.NewRecorder()
	srv.setForkSyncRepositoriesUserDisabled(pause, mappingRequest(t, http.MethodPut, `{"repository_ids":[910]}`, nil), true)
	if pause.Code != http.StatusOK {
		t.Fatal(pause.Body.String())
	}
	if w := get("side=source", http.StatusConflict); !strings.Contains(w.Body.String(), "fork_sync_repository_disabled") || requests != before {
		t.Fatalf("disabled branch request: %s, upstream requests=%d", w.Body.String(), requests-before)
	}
	for _, handler := range []http.HandlerFunc{srv.getForkSyncMappings, srv.getForkSyncMappingHistory} {
		w := httptest.NewRecorder()
		handler(w, mappingRequest(t, http.MethodGet, "", map[string]string{"repoID": "910", "mappingID": "default"}))
		if w.Code != http.StatusOK || requests != before {
			t.Fatalf("disabled local history: status=%d body=%s, upstream requests=%d", w.Code, w.Body.String(), requests-before)
		}
	}
	if err := fixture.store.Installations().SetModuleScope(ctx, 91, true, false); err != nil {
		t.Fatal(err)
	}
	get("side=source", http.StatusNotFound)
}

func TestForkSyncMappingConfigurationAPI(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 91}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.store.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 910, InstallationID: 91, Authorized: true}); err != nil {
		t.Fatal(err)
	}
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	read := func() store.ForkSyncMappingSnapshot {
		t.Helper()
		w := httptest.NewRecorder()
		srv.getForkSyncMappings(w, mappingRequest(t, http.MethodGet, "", map[string]string{"repoID": "910"}))
		var snapshot store.ForkSyncMappingSnapshot
		if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil || w.Code != http.StatusOK || snapshot.Revision == "" {
			t.Fatalf("GET status=%d body=%s, error=%v", w.Code, w.Body.String(), err)
		}
		return snapshot
	}
	put := func(body string, status int) []store.ForkSyncBranchMapping {
		t.Helper()
		r := mappingRequest(t, http.MethodPut, body, map[string]string{"repoID": "910"})
		w := httptest.NewRecorder()
		srv.putForkSyncMappings(w, r)
		if w.Code != status {
			t.Fatalf("PUT status=%d body=%s, want %d", w.Code, w.Body.String(), status)
		}
		if status != http.StatusOK {
			return nil
		}
		var output struct {
			Mappings []store.ForkSyncBranchMapping `json:"mappings"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &output); err != nil {
			t.Fatal(err)
		}
		return output.Mappings
	}
	initial := read()
	put(`{"mappings":[]}`, http.StatusBadRequest)
	for _, body := range []string{
		`{"mappings":null}`,
		`{"mappings":[{"source_branch":"../main","target_branch":"dev","enabled":true}]}`,
		`{"mappings":[{"source_branch":"main","target_branch":"dev","enabled":true},{"source_branch":"dev","target_branch":"dev","enabled":true}]}`,
		`{"mappings":[{"source_branch":"dev","target_branch":"dev","enabled":true,"strategy":"invalid"}]}`,
	} {
		put(strings.Replace(body, "{", `{"revision":"`+initial.Revision+`",`, 1), http.StatusBadRequest)
	}
	rows := put(`{"revision":"`+initial.Revision+`","mappings":[{"source_branch":"dev","target_branch":"dev","enabled":true,"strategy":"pr"},{"source_branch":"release/next","target_branch":"upstream/next","enabled":false}]}`, http.StatusOK)
	if len(rows) != 2 || rows[0].ID == "" || rows[0].ConfigVersion == "" || rows[0].InstallationID != 91 {
		t.Fatalf("saved mappings: %+v", rows)
	}
	first := read()
	stale, _ := json.Marshal(map[string]any{"revision": first.Revision, "mappings": rows})
	rows[0].SourceBranch = "unstable"
	rows[0].TargetBranch = "upstream-unstable"
	body, _ := json.Marshal(map[string]any{"revision": first.Revision, "mappings": rows})
	edited := put(string(body), http.StatusOK)
	if edited[0].ID != rows[0].ID || edited[0].ConfigVersion == rows[0].ConfigVersion {
		t.Fatalf("mapping edit lost identity or version: %+v", edited)
	}
	put(string(stale), http.StatusConflict)
	for _, operation := range []string{"disable", "restore"} {
		r := mappingRequest(t, http.MethodPut, `{"repository_ids":[910]}`, nil)
		w := httptest.NewRecorder()
		srv.setForkSyncRepositoriesUserDisabled(w, r, operation == "disable")
		if w.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", operation, w.Code, w.Body.String())
		}
	}
	retained, err := fixture.store.ForkSyncBranchMappings().List(ctx, 910)
	if err != nil || !reflect.DeepEqual(retained, edited) {
		t.Fatalf("pause/restore changed branch settings: %+v %v", retained, err)
	}
	put(`{"revision":"`+initial.Revision+`","mappings":[]}`, http.StatusConflict)
	current := read()
	if !reflect.DeepEqual(current.Mappings, edited) {
		t.Fatalf("stale replacement erased mappings: %+v", current.Mappings)
	}
	addition := append([]store.ForkSyncBranchMapping{}, current.Mappings...)
	addition = append(addition, store.ForkSyncBranchMapping{SourceBranch: "next", TargetBranch: "next", Enabled: true})
	body, _ = json.Marshal(store.ForkSyncMappingSnapshot{Revision: current.Revision, Mappings: addition})
	put(string(body), http.StatusOK)
	body, _ = json.Marshal(current)
	put(string(body), http.StatusConflict)
	withAddition := read()
	if len(withAddition.Mappings) != 3 {
		t.Fatalf("stale replacement erased concurrent addition: %+v", withAddition.Mappings)
	}
	// Simulate an upgrade from the version that saved the aggregate as repository state.
	now := time.Now().UTC()
	if _, err := fixture.store.ForkSyncStates().Upsert(ctx, store.ForkSyncState{
		GitHubRepoID: 910, InstallationID: 91, Authorized: true, ParentRepoID: 911,
		Status: "failed", ErrorCode: "target_branch_unavailable", ErrorMessage: "branch missing",
		Ahead: 3, Behind: 4, PRNumber: 7, PRURL: "https://github.com/fork/repo/pull/7",
		ForkSHA: "old", UpstreamSHA: "new", LastCheckedAt: &now, LastSyncedAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	if rows := put(`{"revision":"`+withAddition.Revision+`","mappings":[]}`, http.StatusOK); len(rows) != 0 {
		t.Fatalf("restore default did not clear mappings: %+v", rows)
	}
	reset, err := fixture.store.ForkSyncStates().Get(ctx, 910)
	if err != nil || reset.ParentRepoID != 911 || !reset.Authorized || reset.Status != "unchecked" ||
		reset.Ahead != 0 || reset.Behind != 0 || reset.PRNumber != 0 || reset.PRURL != "" ||
		reset.ForkSHA != "" || reset.UpstreamSHA != "" || reset.ErrorCode != "" || reset.ErrorMessage != "" ||
		reset.LastCheckedAt != nil || reset.LastSyncedAt != nil {
		t.Fatalf("legacy repository snapshot after restore-default: %+v, %v", reset, err)
	}
	put(`{"revision":"`+initial.Revision+`","mappings":[]}`, http.StatusConflict)
	audits, err := fixture.store.Audits().List(ctx, 10, 0)
	if err != nil || len(audits) != 6 {
		t.Fatalf("mapping audit: %+v %v", audits, err)
	}
	if err := fixture.store.Installations().SetModuleScope(ctx, 91, true, false); err != nil {
		t.Fatal(err)
	}
	put(`{"revision":"`+current.Revision+`","mappings":[]}`, http.StatusNotFound)
}

func TestForkSyncRetryKeepsMappingSelection(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	data := fixture.store
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 91}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 910, InstallationID: 91, Authorized: true}); err != nil {
		t.Fatal(err)
	}
	if err := data.ForkSyncBranchMappings().Replace(ctx, 910, 91, []store.ForkSyncBranchMapping{
		{SourceBranch: "main", TargetBranch: "main", Enabled: true},
		{SourceBranch: "dev", TargetBranch: "dev", Enabled: true},
		{SourceBranch: "unstable", TargetBranch: "upstream-unstable", Enabled: false},
	}); err != nil {
		t.Fatal(err)
	}
	mappings, err := data.ForkSyncBranchMappings().List(ctx, 910)
	if err != nil {
		t.Fatal(err)
	}
	runs := data.ForkSyncRuns()
	if _, err := runs.Enqueue(ctx, store.ForkSyncRun{Mode: "sync", Trigger: "manual"}); err != nil {
		t.Fatal(err)
	}
	run, err := runs.ClaimNext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	items := []store.ForkSyncRunItem{
		{ID: "success", GitHubRepoID: 910, MappingID: mappings[0].ID, Status: "synced"},
		{ID: "failure", GitHubRepoID: 910, MappingID: mappings[1].ID, Status: "failed"},
		{ID: "disabled", GitHubRepoID: 910, MappingID: mappings[2].ID, Status: "failed"},
	}
	if err := runs.AddItems(ctx, run.ID, run.ClaimToken, items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if err := runs.StartItem(ctx, run.ID, run.ClaimToken, item.ID); err != nil {
			t.Fatal(err)
		}
		if err := runs.FinishItem(ctx, run.ID, run.ClaimToken, item); err != nil {
			t.Fatal(err)
		}
	}
	if err := runs.Finish(ctx, run.ID, run.ClaimToken, "partial_success"); err != nil {
		t.Fatal(err)
	}
	srv := &server{dependencies: Dependencies{Store: data}}
	w := httptest.NewRecorder()
	srv.retryForkSyncRun(w, mappingRequest(t, http.MethodPost, "{}", map[string]string{"id": run.ID}))
	if w.Code != http.StatusAccepted {
		t.Fatalf("retry status=%d body=%s", w.Code, w.Body.String())
	}
	queued, err := runs.ClaimNext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var request forksync.RunRequest
	if err := json.Unmarshal(queued.Config, &request); err != nil {
		t.Fatal(err)
	}
	want := []forksync.RunTarget{{RepositoryID: 910, MappingID: mappings[1].ID}}
	if !request.Valid() || !reflect.DeepEqual(request.Targets, want) {
		t.Fatalf("retry selected other mappings: %+v", request)
	}
}

func TestForkSyncPendingPRFilterIncludesFailedRepositories(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	data := fixture.store
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 91}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 910, InstallationID: 91, Authorized: true, ParentRepoID: 911}); err != nil {
		t.Fatal(err)
	}
	mappings := data.ForkSyncBranchMappings()
	if err := mappings.Replace(ctx, 910, 91, []store.ForkSyncBranchMapping{
		{SourceBranch: "main", TargetBranch: "main", Enabled: true},
		{SourceBranch: "dev", TargetBranch: "dev", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := mappings.List(ctx, 910)
	if err != nil || len(rows) != 2 {
		t.Fatalf("list mappings: %v %v", rows, err)
	}
	for i, mapping := range rows {
		item := store.ForkSyncRunItem{GitHubRepoID: 910, MappingID: mapping.ID, SourceBranch: mapping.SourceBranch, TargetBranch: mapping.TargetBranch, Status: []string{"failed", "pending_pr"}[i]}
		if i == 1 {
			item.PRNumber, item.PRURL = 7, "https://github.com/fork/repo/pull/7"
		}
		if err := mappings.SaveResult(ctx, mapping, item); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			item.Status, item.PRNumber, item.PRURL = "behind", 0, ""
			if err := mappings.SaveResult(ctx, mapping, item); err != nil {
				t.Fatal(err)
			}
		}
	}
	srv := &server{dependencies: Dependencies{Store: data}}
	request := mappingRequest(t, http.MethodGet, "", nil)
	request.URL.RawQuery = "status=pending_pr"
	assertPending := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.listForkSyncRepositories(w, request)
		var result struct {
			Total int
			Items []struct {
				HasPendingPR bool `json:"has_pending_pr"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); w.Code != http.StatusOK || err != nil ||
			result.Total != want || (want > 0 && !result.Items[0].HasPendingPR) {
			t.Fatalf("pending PR filter: %s (%v)", w.Body.String(), err)
		}
		w = httptest.NewRecorder()
		srv.getForkSyncOverview(w, request)
		var overview map[string]int
		if err := json.Unmarshal(w.Body.Bytes(), &overview); w.Code != http.StatusOK || err != nil || overview["pending_pr"] != want || overview["failed"] != 1 {
			t.Fatalf("overview: %s (%v)", w.Body.String(), err)
		}
	}
	observe := func(action, updatedAt string) {
		t.Helper()
		body := fmt.Appendf(nil, `{"action":%q,"repository":{"id":910},"installation":{"id":91},"pull_request":{"number":7,"updated_at":%q}}`, action, updatedAt)
		if err := forksync.ObservePullRequestLifecycle(ctx, data, body, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	assertPending(1)
	rows[1].Enabled = false
	if err := mappings.Replace(ctx, 910, 91, rows); err != nil {
		t.Fatal(err)
	}
	assertPending(1)
	observe("closed", "2026-12-05T10:30:01Z")
	assertPending(0)
	observe("reopened", "2026-12-05T10:30:00Z")
	assertPending(0)
	observe("reopened", "2026-12-05T10:30:02Z")
	assertPending(1)
}

func TestForkSyncOverviewFindsFinishedSyncBeyondFirstPage(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	runs := fixture.store.ForkSyncRuns()
	enqueue := func(mode string) store.ForkSyncRun {
		t.Helper()
		run, err := runs.Enqueue(ctx, store.ForkSyncRun{Mode: mode, Trigger: "manual"})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	earlier := enqueue("sync")
	later := enqueue("check")
	for _, want := range []store.ForkSyncRun{earlier, later} {
		run, err := runs.ClaimNext(ctx)
		if err != nil || run.ID != want.ID {
			t.Fatalf("claim run %s: %+v, %v", want.ID, run, err)
		}
		if err := runs.Finish(ctx, run.ID, run.ClaimToken, "success"); err != nil {
			t.Fatal(err)
		}
	}
	for range 101 {
		enqueue("check")
	}
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	w := httptest.NewRecorder()
	srv.getForkSyncOverview(w, mappingRequest(t, http.MethodGet, "", nil))
	var overview struct {
		LatestSync forkSyncRunView `json:"latest_finished_sync"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &overview); w.Code != http.StatusOK || err != nil || overview.LatestSync.ID != earlier.ID {
		t.Fatalf("latest finished sync: %s (%v)", w.Body.String(), err)
	}
}

func TestForkSyncUpstreamUnavailableClassification(t *testing.T) {
	for _, code := range []string{"github_http_403", "github_http_404", "github_http_410", "timeout", "github_network_error", "upstream_unavailable"} {
		state := store.ForkSyncState{Authorized: true, Status: "failed", ErrorCode: code}
		if got := forkSyncDisplayStatus(state, forksync.RepositoryPolicy{Strategy: forksync.Monitor}); got != "upstream_unavailable" {
			t.Errorf("%s classified as %s", code, got)
		}
	}
	for _, code := range []string{"target_branch_not_found", "heads_changed", "pull_requests_write_required"} {
		state := store.ForkSyncState{Authorized: true, Status: "failed", ErrorCode: code}
		if got := forkSyncDisplayStatus(state, forksync.RepositoryPolicy{Strategy: forksync.Monitor}); got != "sync_failed" {
			t.Errorf("%s classified as %s", code, got)
		}
	}
}
