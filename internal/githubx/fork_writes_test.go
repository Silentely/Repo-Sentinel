package githubx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestForkFastForward(t *testing.T) {
	sha := strings.Repeat("a", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.EscapedPath() != "/repos/acme/fork/git/refs/heads/release%2Fnext" || r.Header.Get("Authorization") != "Bearer installation" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		var body struct {
			SHA   string `json:"sha"`
			Force *bool  `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SHA != sha || body.Force == nil || *body.Force {
			t.Errorf("expected explicit fast-forward request, got %+v, %v", body, err)
		}
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"message":"third-party secret"}`))
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	err := client.UpdateBranchFastForward(context.Background(), "installation", "acme/fork", "release/next", sha)
	var status *HTTPStatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusConflict || strings.Contains(err.Error(), "third-party secret") {
		t.Fatalf("expected redacted structured conflict, got %v", err)
	}
	if err := client.UpdateBranchFastForward(context.Background(), "installation", "acme/fork", "release/../main", sha); err == nil {
		t.Fatal("accepted invalid branch")
	}
}

func TestForkSyncPullRequests(t *testing.T) {
	input := ForkSyncPullRequestInput{Repository: "acme/fork", Base: "release/current", ParentRepository: "acme/original", Head: "main", Title: "Sync", Body: "Details"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/fork/pulls" {
			t.Errorf("unexpected path %s", r.URL)
		}
		const pull = `{"number":7,"state":"open","html_url":"https://github.com/acme/fork/pull/7","user":{"login":"app[bot]"},"performed_via_github_app":{"id":42},"base":{"ref":"release/current","repo":{"id":1}},"head":{"ref":"main","repo":{"id":2}}}`
		if r.Method == http.MethodGet {
			query := r.URL.Query()
			if query.Get("head") != "acme:main" || query.Get("base") != "release/current" || query.Get("state") != "open" {
				t.Errorf("unexpected query: %s", r.URL.RawQuery)
			}
			if query.Get("page") == "1" {
				w.Header().Set("Link", `<https://example.invalid/?page=2>; rel="next"`)
				w.Write([]byte("[]"))
				return
			}
			w.Write([]byte("[" + pull + "]"))
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method: %s", r.Method)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["head"] != "acme:main" || body["head_repo"] != "original" || body["base"] != "release/current" || body["maintainer_can_modify"] != false {
			t.Errorf("invalid cross-fork request: %+v, %v", body, err)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(pull))
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	items, err := client.ListForkSyncPullRequests(context.Background(), "installation", input)
	if err != nil || len(items) != 1 || items[0].Author != "app[bot]" || items[0].AppID != 42 || items[0].Head.Repository.ID != 2 {
		t.Fatalf("unexpected list result: %+v, %v", items, err)
	}
	pull, err := client.CreateForkSyncPullRequest(context.Background(), "installation", input)
	if err != nil || pull.Number != 7 || pull.Base.Repository.ID != 1 {
		t.Fatalf("unexpected create result: %+v, %v", pull, err)
	}
}

func TestForkSyncPullRequestDetails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/fork/pulls/7" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Write([]byte(`{"number":7,"mergeable":false}`))
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	pull, err := client.GetForkSyncPullRequest(context.Background(), "installation", "acme/fork", 7)
	if err != nil || pull.Number != 7 || pull.Mergeable == nil || *pull.Mergeable {
		t.Fatalf("expected a non-mergeable PR: %+v, %v", pull, err)
	}
}

func TestForkFastForwardRejectsRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/fork/git/refs/heads/main" {
			t.Errorf("unexpected redirected request: %s", r.URL)
			return
		}
		w.Header().Set("Location", "/repos/acme/moved/git/refs/heads/main")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	err := client.UpdateBranchFastForward(context.Background(), "installation", "acme/fork", "main", strings.Repeat("a", 40))
	var status *HTTPStatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected a structured redirect error, got %v", err)
	}
}

func TestForkEffectiveBranchRules(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/repos/acme/fork/rules/branches/release%2Fnext" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Write([]byte(`[{"type":"pull_request"}]`))
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	rules, err := client.GetEffectiveBranchRules(context.Background(), "installation", "acme/fork", "release/next")
	if err != nil || len(rules) != 1 || rules[0].Type != "pull_request" {
		t.Fatalf("expected a rule, got %+v, %v", rules, err)
	}
}

func TestForkFastForwardRateLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	err := client.UpdateBranchFastForward(context.Background(), "installation", "acme/fork", "main", strings.Repeat("a", 40))
	if !IsRateLimited(err) || RetryAfterOf(err).Seconds() != 7 {
		t.Fatalf("expected a rate limit with a retry delay, got %v (%s)", err, RetryAfterOf(err))
	}
}

func TestForkFastForwardCancelledContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("made a request with a cancelled context")
	}))
	defer server.Close()
	client := &AppClient{BaseURL: server.URL}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := client.UpdateBranchFastForward(ctx, "installation", "acme/fork", "main", strings.Repeat("a", 40))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
