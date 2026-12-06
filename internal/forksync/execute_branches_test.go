package forksync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

func TestExecuteUsesConfiguredBranches(t *testing.T) {
	for _, tc := range []struct {
		name, source, target, mode, want                                         string
		protected, gateChanged, missingSource, missingTarget, changedHead, reuse bool
	}{
		{name: "dev direct", source: "dev", target: "dev", mode: "sync", want: "synced"},
		{name: "different branch names", source: "unstable", target: "upstream-unstable", mode: "sync", want: "synced"},
		{name: "slash branches", source: "release/next", target: "upstream/next", mode: "sync", want: "synced"},
		{name: "protected target PR", source: "dev", target: "dev", mode: "sync", protected: true, want: "pending_pr"},
		{name: "reuse matching PR", source: "unstable", target: "upstream-unstable", mode: "sync", protected: true, reuse: true, want: "pending_pr"},
		{name: "dry run direct", source: "dev", target: "dev", mode: "dry_run", want: "would_fast_forward"},
		{name: "dry run protected", source: "dev", target: "dev", mode: "dry_run", protected: true, want: "would_open_pr"},
		{name: "source missing", source: "gone", target: "dev", mode: "sync", missingSource: true},
		{name: "target missing", source: "dev", target: "gone", mode: "sync", missingTarget: true},
		{name: "config changed before direct", source: "dev", target: "dev", mode: "sync", gateChanged: true},
		{name: "config changed before PR", source: "dev", target: "dev", mode: "sync", protected: true, gateChanged: true},
		{name: "head changed", source: "dev", target: "dev", mode: "sync", changedHead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forkSHA, upstreamSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
			targetReads, mutations, prCreates, gateChecks := 0, 0, 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mutations++
					if gateChecks == 0 {
						t.Error("mutation was not gated")
					}
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/branches/"+tc.target:
					targetReads++
					if tc.missingTarget {
						http.NotFound(w, r)
						return
					}
					sha := forkSHA
					if tc.changedHead && targetReads > 1 {
						sha = strings.Repeat("c", 40)
					}
					fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":%t}`, sha, tc.protected)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/parent/repo/branches/"+tc.source:
					if tc.missingSource {
						http.NotFound(w, r)
						return
					}
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, upstreamSHA)
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/fork/repo/compare/"):
					fmt.Fprint(w, `{"status":"ahead","ahead_by":2}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/rules/branches/"+tc.target:
					fmt.Fprint(w, `[]`)
				case r.Method == http.MethodPatch && r.URL.Path == "/repos/fork/repo/git/refs/heads/"+tc.target:
					var input struct {
						SHA   string `json:"sha"`
						Force *bool  `json:"force"`
					}
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.SHA != upstreamSHA || input.Force == nil || *input.Force {
						t.Errorf("unsafe ref update: %+v %v", input, err)
					}
					fmt.Fprintf(w, `{"object":{"sha":%q}}`, upstreamSHA)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/pulls":
					if r.URL.Query().Get("base") != tc.target || r.URL.Query().Get("head") != "parent:"+tc.source {
						t.Errorf("lookup has wrong branches: %s", r.URL)
					}
					pull := func(number int, source, target string) map[string]any {
						return map[string]any{"number": number, "state": "open", "html_url": fmt.Sprintf("https://github.com/fork/repo/pull/%d", number),
							"mergeable": true, "base": map[string]any{"ref": target, "repo": map[string]any{"id": 1}},
							"head": map[string]any{"ref": source, "repo": map[string]any{"id": 2}}}
					}
					rows := []map[string]any{pull(5, "main", "main")}
					if tc.reuse {
						rows = append(rows, pull(6, tc.source, tc.target))
					}
					_ = json.NewEncoder(w).Encode(rows)
				case r.Method == http.MethodPost && r.URL.Path == "/repos/fork/repo/pulls":
					prCreates++
					var raw map[string]any
					if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if raw["base"] != tc.target || raw["head"] != "parent:"+tc.source {
						t.Errorf("create has wrong branches: %+v", raw)
					}
					fmt.Fprint(w, `{"number":7,"html_url":"https://github.com/fork/repo/pull/7","mergeable":true}`)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := &githubx.AppClient{HTTP: server.Client(), BaseURL: server.URL}
			fork := githubx.ForkDetails{
				Fork: true, RepositoryIdentity: githubx.RepositoryIdentity{ID: 1, FullName: "fork/repo", DefaultBranch: "main"},
				Parent: &githubx.RepositoryIdentity{ID: 2, FullName: "parent/repo", DefaultBranch: "main"},
			}
			out, err := execute(t.Context(), client, "read", fork, branchPair{Source: tc.source, Target: tc.target}, Direct, tc.mode,
				func(context.Context, string) (string, error) { return "write", nil },
				func(context.Context) error {
					gateChecks++
					if tc.gateChanged {
						return errBranchPolicyChanged
					}
					return nil
				},
				func(_ context.Context, observed githubx.ForkDetails, in Inspection) (string, error) {
					if observed.DefaultBranch != "main" || observed.Parent.DefaultBranch != "main" || in.ParentSHA != upstreamSHA {
						t.Error("GitHub metadata mutated")
					}
					return "<!-- fixture -->", nil
				}, nil)
			if tc.want == "" {
				if err == nil || mutations != 0 {
					t.Fatalf("unsafe failure: %+v %v mutations=%d", out, err, mutations)
				}
				if tc.gateChanged && !errors.Is(err, errBranchPolicyChanged) {
					t.Fatalf("wrong gate error: %v", err)
				}
				return
			}
			if err != nil || out.Result != tc.want {
				t.Fatalf("outcome %+v %v", out, err)
			}
			if tc.mode == "dry_run" && (mutations != 0 || gateChecks != 0) {
				t.Fatalf("dry run mutated GitHub: %d %d", mutations, gateChecks)
			}
			if tc.reuse && (prCreates != 0 || out.PRNumber != 6) {
				t.Fatalf("failed to reuse branch-specific PR: %+v", out)
			}
		})
	}
}

func TestExecuteDivergedMergeUpstream(t *testing.T) {
	forkSHA := strings.Repeat("a", 40)
	upstreamSHA := strings.Repeat("b", 40)
	mergedSHA := strings.Repeat("d", 40)

	for _, tc := range []struct {
		name, source, target, mode, want string
		protected, conflict              bool
		wantMergeCalls, wantPRCalls      int
	}{
		{name: "same branch clean merge", source: "main", target: "main", mode: "sync", want: "synced", wantMergeCalls: 1},
		{name: "same branch conflict falls back to PR", source: "main", target: "main", mode: "sync", conflict: true, want: "conflict", wantMergeCalls: 1, wantPRCalls: 1},
		{name: "same branch dry run", source: "main", target: "main", mode: "dry_run", want: "would_merge_upstream"},
		{name: "same branch protected falls back to PR", source: "main", target: "main", mode: "sync", protected: true, want: "pending_pr", wantPRCalls: 1},
		{name: "different branch names falls back to PR", source: "canary", target: "main", mode: "sync", want: "pending_pr", wantPRCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mergeCalls, prCalls, merged := 0, 0, false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/branches/"+tc.target:
					sha := forkSHA
					if merged {
						sha = mergedSHA
					}
					fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":%t}`, sha, tc.protected)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/parent/repo/branches/"+tc.source:
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, upstreamSHA)
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/fork/repo/compare/"):
					fmt.Fprint(w, `{"status":"diverged","ahead_by":3,"behind_by":2}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/rules/branches/"+tc.target:
					fmt.Fprint(w, `[]`)
				case r.Method == http.MethodPost && r.URL.Path == "/repos/fork/repo/merge-upstream":
					mergeCalls++
					var input struct {
						Branch string `json:"branch"`
					}
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Branch != tc.target {
						t.Errorf("unexpected merge-upstream body: %+v %v", input, err)
					}
					if tc.conflict {
						w.WriteHeader(http.StatusConflict)
						fmt.Fprint(w, `{"message":"Merge conflict"}`)
						return
					}
					merged = true
					fmt.Fprint(w, `{"message":"Successfully fetched and merged","merge_type":"merge","base_branch":"parent:main"}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/pulls":
					fmt.Fprint(w, `[]`)
				case r.Method == http.MethodPost && r.URL.Path == "/repos/fork/repo/pulls":
					prCalls++
					mergeable := !tc.conflict
					fmt.Fprintf(w, `{"number":9,"html_url":"https://github.com/fork/repo/pull/9","mergeable":%t}`, mergeable)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := &githubx.AppClient{HTTP: server.Client(), BaseURL: server.URL}
			fork := githubx.ForkDetails{
				Fork: true, RepositoryIdentity: githubx.RepositoryIdentity{ID: 1, FullName: "fork/repo", DefaultBranch: "main"},
				Parent: &githubx.RepositoryIdentity{ID: 2, FullName: "parent/repo", DefaultBranch: "main"},
			}
			out, err := execute(t.Context(), client, "read", fork, branchPair{Source: tc.source, Target: tc.target}, Direct, tc.mode,
				func(context.Context, string) (string, error) { return "write", nil },
				func(context.Context) error { return nil },
				func(context.Context, githubx.ForkDetails, Inspection) (string, error) { return "<!-- fixture -->", nil },
				nil)
			if err != nil {
				t.Fatalf("execute failed: %v", err)
			}
			if out.Result != tc.want {
				t.Fatalf("got result %q, want %q", out.Result, tc.want)
			}
			if mergeCalls != tc.wantMergeCalls || prCalls != tc.wantPRCalls {
				t.Fatalf("calls merge=%d (want %d), pr=%d (want %d)", mergeCalls, tc.wantMergeCalls, prCalls, tc.wantPRCalls)
			}
			if tc.want == "synced" && out.AfterSHA != mergedSHA {
				t.Fatalf("got AfterSHA %q, want %q", out.AfterSHA, mergedSHA)
			}
		})
	}
}
