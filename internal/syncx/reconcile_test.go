package syncx

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

// 伪 GitHub API 路由：Reconciler 经由 AppClient 发出的全部请求都由 httptest 拦截，杜绝真实网络。
var (
	reAccessTokens   = regexp.MustCompile(`^/app/installations/\d+/access_tokens$`)
	reIssues         = regexp.MustCompile(`^/repos/[^/]+/[^/]+/issues$`)
	reRepositoryMeta = regexp.MustCompile(`^/repos/[^/]+/[^/]+$`)
	reActionsRuns    = regexp.MustCompile(`^/repos/[^/]+/[^/]+/actions/runs$`)
	reDependabot     = regexp.MustCompile(`^/repos/[^/]+/[^/]+/dependabot/alerts$`)
	reCodeScanning   = regexp.MustCompile(`^/repos/[^/]+/[^/]+/code-scanning/alerts$`)
	reSecretScan     = regexp.MustCompile(`^/repos/[^/]+/[^/]+/secret-scanning/alerts$`)
	rePRReviews      = regexp.MustCompile(`^/repos/[^/]+/[^/]+/pulls/(\d+)/reviews$`)
	rePRReviewers    = regexp.MustCompile(`^/repos/[^/]+/[^/]+/pulls/(\d+)/requested_reviewers$`)
	rePRDetail       = regexp.MustCompile(`^/repos/[^/]+/[^/]+/pulls/(\d+)$`)
	rePRCheckRuns    = regexp.MustCompile(`^/repos/[^/]+/[^/]+/commits/[^/]+/check-runs$`)
	reGraphQL        = regexp.MustCompile(`/graphql$`)
)

// fakeGitHub 伪 GitHub API 服务：按路由返回可配置响应，并用原子计数器观测请求次数。
type fakeGitHub struct {
	server *httptest.Server
	client *githubx.AppClient

	// issuesFn 按页返回 issues 响应体；用例可定制，默认空页。
	issuesFn func(page int) any
	// issuesHTTPStatus 可选：issues 端点状态码（默认 200），用于模拟仓库已删除（404）等场景。
	issuesHTTPStatus int
	// dependabotFn 按 after 游标返回 dependabot alerts 响应体与下一页游标；
	// 返回的 next 非空时写入 Link header 模拟游标分页；用例可定制，默认空页。
	dependabotFn func(cursor string) (any, string)
	// alertHTTPStatus 可选：code/secret scanning 端点的状态码（默认 200），
	// 用于模拟功能未开启（404）等不可用场景。
	alertHTTPStatus map[string]int
	// codeScanningFn / secretScanningFn 可选：对应端点响应体（缺省空数组），
	// 用于差集对账等需要远端有数据的用例。
	codeScanningFn   func(page int) any
	secretScanningFn func(page int) any
	// rateLimitIssuesRequests 前 N 次 issues 请求返回 429 + Retry-After 响应头；
	// issues429RetryAfter 缺省 "60"。N=0 表示不限流。
	rateLimitIssuesRequests int
	issues429RetryAfter     string
	// repoMetaFn 可选：/repos/{owner}/{repo} 元数据响应体；缺省空对象（stargazers_count=0，不落快照）。
	repoMetaFn func() any
	// repoMetaHTTPStatus 可选：元数据端点状态码（缺省 200），用于覆盖快照软失败路径。
	repoMetaHTTPStatus int
	// prReviewsState 可选：reviews 端点返回的最新评审状态（缺省 APPROVED）。
	prReviewsState string
	// graphqlFn 可选：/graphql 端点响应体；缺省 500（触发 REST 回退路径）。
	graphqlFn func() any

	// 请求计数器（httptest 每个请求独立 goroutine，必须用原子量）。
	prDetailRequests atomic.Int64 // GET /pulls/{n}：enrich 预算观测点
	dependabotPages  atomic.Int64 // dependabot alerts 请求总次数
	issuesPages      atomic.Int64 // issues 请求总次数（能力开关观测点）
	actionsPages     atomic.Int64 // actions runs 请求总次数（能力开关观测点）
	graphqlRequests  atomic.Int64 // /graphql 请求总次数（GraphQL 接入观测点）
}

// ServeHTTP 实现 http.Handler，把 Reconciler 可能触达的端点全部接管。
func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	cursor := r.URL.Query().Get("after")
	path := r.URL.Path
	switch {
	case reAccessTokens.MatchString(path):
		// Installation Token 签发：任意 JWT 都接受，直接返回测试 token。
		write(map[string]any{"token": "test-installation-token", "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	case reIssues.MatchString(path):
		f.issuesPages.Add(1)
		if f.issuesHTTPStatus != 0 {
			http.Error(w, http.StatusText(f.issuesHTTPStatus), f.issuesHTTPStatus)
			return
		}
		if f.rateLimitIssuesRequests > 0 {
			f.rateLimitIssuesRequests--
			ra := f.issues429RetryAfter
			if ra == "" {
				ra = "60"
			}
			w.Header().Set("Retry-After", ra)
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		if f.issuesFn != nil {
			write(f.issuesFn(page))
			return
		}
		write([]any{})
	case reRepositoryMeta.MatchString(path):
		// star 快照元数据端点：默认 200 + 空对象（不落快照）；测试可配置响应体或状态码。
		if f.repoMetaHTTPStatus != 0 {
			http.Error(w, http.StatusText(f.repoMetaHTTPStatus), f.repoMetaHTTPStatus)
			return
		}
		if f.repoMetaFn != nil {
			write(f.repoMetaFn())
			return
		}
		write(map[string]any{})
	case reActionsRuns.MatchString(path):
		f.actionsPages.Add(1)
		write(map[string]any{"workflow_runs": []any{}})
	case reDependabot.MatchString(path):
		f.dependabotPages.Add(1)
		if f.dependabotFn != nil {
			items, next := f.dependabotFn(cursor)
			if next != "" {
				w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/demo/dependabot/alerts?after=%s&per_page=50>; rel="next"`, f.server.URL, next))
			}
			write(items)
			return
		}
		write([]any{})
	case reCodeScanning.MatchString(path):
		if status, ok := f.alertHTTPStatus["code_scanning"]; ok {
			http.Error(w, http.StatusText(status), status)
			return
		}
		if f.codeScanningFn != nil {
			write(f.codeScanningFn(page))
			return
		}
		write([]any{})
	case reSecretScan.MatchString(path):
		if status, ok := f.alertHTTPStatus["secret_scanning"]; ok {
			http.Error(w, http.StatusText(status), status)
			return
		}
		if f.secretScanningFn != nil {
			write(f.secretScanningFn(page))
			return
		}
		write([]any{})
	case rePRReviews.MatchString(path):
		state := f.prReviewsState
		if state == "" {
			state = "APPROVED"
		}
		write([]map[string]any{{
			"id": 1, "state": state, "user": map[string]any{"login": "reviewer"},
			"submitted_at": time.Now().UTC().Format(time.RFC3339),
		}})
	case rePRReviewers.MatchString(path):
		write(map[string]any{"users": []map[string]any{{"login": "octocat"}}, "teams": []any{}})
	case rePRDetail.MatchString(path):
		f.prDetailRequests.Add(1)
		num := rePRDetail.FindStringSubmatch(path)[1]
		write(map[string]any{"head": map[string]any{"sha": "head-sha-" + num}})
	case rePRCheckRuns.MatchString(path):
		write(map[string]any{"check_runs": []map[string]any{
			{"id": 1, "name": "ci", "status": "completed", "conclusion": "success"},
			{"id": 2, "name": "lint", "status": "completed", "conclusion": "success"},
		}})
	case reGraphQL.MatchString(path):
		f.graphqlRequests.Add(1)
		if f.graphqlFn != nil {
			write(f.graphqlFn())
			return
		}
		// 缺省 500：与未知路径一致，触发 REST 回退，保证既有用例路径不变。
		http.Error(w, "graphql not configured", http.StatusInternalServerError)
	default:
		// 未知路径直接 500：让对账流程尽快暴露测试覆盖缺口。
		http.Error(w, "unexpected github api path: "+path, http.StatusInternalServerError)
	}
}

// newReconcileFixture 构建对账测试环境：
// 真实 sqlite store（t.TempDir）+ 伪 GitHub API + 内存 RSA 私钥配置的 AppClient + installation 类型仓。
func newReconcileFixture(t *testing.T) (store.Store, *fakeGitHub, store.Repository) {
	t.Helper()
	data := openSyncStore(t)
	ctx := t.Context()

	// 内存 RSA 私钥（与 githubx 测试同规格），满足 AppClient.Configured 的前置校验。
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	fake := &fakeGitHub{}
	fake.server = httptest.NewServer(fake)
	t.Cleanup(fake.server.Close)
	// 与生产构造路径一致（bootstrap 用 NewAppClient、设置热更新用 Configure）：
	// token 缓存 map 只在这两条路径初始化，裸结构体字面量会在 InstallationToken 赋值时 panic。
	fake.client = githubx.NewAppClient(0, "")
	fake.client.HTTP = fake.server.Client()
	fake.client.BaseURL = fake.server.URL
	fake.client.Configure(12345, "", string(pemBytes))

	inst, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		ID: ulid.Make().String(), InstallationID: 4242,
		AccountLogin: "acme", AccountType: "User", TargetType: "User",
	})
	if err != nil {
		t.Fatal(err)
	}
	instID := inst.ID
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		ID: ulid.Make().String(), Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "acme", Name: "demo", FullName: "acme/demo", InstallationID: &instID,
		HTMLURL: "https://github.com/acme/demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	return data, fake, repo
}

// TestReconcileRepositoryInstallationSuccess 覆盖 installation 仓的完整成功路径：
// 伪 API 返回 1 个纯 issue + 1 个带 PR 链接的条目，断言落库字段、PR enrich 结果与仓库同步时间。
func TestReconcileRepositoryInstallationSuccess(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.issuesFn = func(page int) any {
		return []map[string]any{
			{
				"number": 1, "state": "open", "title": "修复登录崩溃",
				"html_url":   "https://github.com/acme/demo/issues/1",
				"updated_at": updated.Format(time.RFC3339),
				"user":       map[string]any{"login": "alice"},
				"labels":     []any{}, "assignees": []any{},
			},
			{
				"number": 2, "state": "open", "title": "增加缓存层",
				"html_url":     "https://github.com/acme/demo/pull/2",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/2"},
				"updated_at":   updated.Format(time.RFC3339),
				"user":         map[string]any{"login": "bob"},
				"labels":       []map[string]any{{"name": "enhancement"}}, "assignees": []any{},
			},
		}
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("成功路径不应报错: %v", err)
	}

	// 断言 WorkItems 落库：kind/state/html_url 必须忠实于 API 响应。
	items, page1, err := data.WorkItems().List(ctx, store.ListFilter{Page: 1, PerPage: 20, RepositoryID: repo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if page1.Total != 2 || len(items) != 2 {
		t.Fatalf("应落库 2 条 WorkItem，total=%d len=%d", page1.Total, len(items))
	}

	issue, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if issue.Kind != store.WorkItemKindIssue {
		t.Fatalf("#1 应为 issue，got %s", issue.Kind)
	}
	if issue.State != "open" {
		t.Fatalf("#1 state 应为 open，got %s", issue.State)
	}
	if issue.HTMLURL != "https://github.com/acme/demo/issues/1" {
		t.Fatalf("#1 html_url 不符，got %s", issue.HTMLURL)
	}

	pr, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Kind != store.WorkItemKindPR {
		t.Fatalf("#2 带 pull_request 字段应识别为 PR，got %s", pr.Kind)
	}
	if pr.HTMLURL != "https://github.com/acme/demo/pull/2" {
		t.Fatalf("#2 html_url 不符，got %s", pr.HTMLURL)
	}
	// active 状态下 PR 必须走 enrich 并回填审核/检查结论。
	if pr.ReviewState != "APPROVED" || pr.ReviewDecision != "approved" {
		t.Fatalf("#2 审核结论 enrich 失败，state=%s decision=%s", pr.ReviewState, pr.ReviewDecision)
	}
	if pr.CheckStatus != "success" || pr.ChecksTotal != 2 || pr.ChecksPassed != 2 {
		t.Fatalf("#2 检查状态 enrich 失败，status=%s total=%d passed=%d", pr.CheckStatus, pr.ChecksTotal, pr.ChecksPassed)
	}
	if len(pr.Reviewers) != 1 || pr.Reviewers[0] != "octocat" {
		t.Fatalf("#2 评审人 enrich 失败，got %v", pr.Reviewers)
	}

	// 仓库 last_synced_at 必须被刷新，且全链路成功时不留错误码。
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncedAt == nil {
		t.Fatal("last_synced_at 应被更新")
	}
	if got.LastSyncErrorCode != "" {
		t.Fatalf("全成功不应有错误码，got %s", got.LastSyncErrorCode)
	}
	// issues 游标应写盘，供下轮增量同步。
	if _, err := data.Cursors().Get(ctx, repo.ID, "issues"); err != nil {
		t.Fatalf("issues 游标应落库: %v", err)
	}
}

// TestReconcileDependabotAlertsPagination 验证 dependabot 告警游标分页：
// 第一页满 50 条且 Link header 给出下一页游标时必须继续拉取，51 条告警须全部落库
// （防回归"只拉第一页"，且 dependabot 端点不接受 page 参数，必须走 after 游标）。
func TestReconcileDependabotAlertsPagination(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	alert := func(n int) map[string]any {
		return map[string]any{
			"number": n, "state": "open",
			"html_url":   fmt.Sprintf("https://github.com/acme/demo/security/dependabot/%d", n),
			"created_at": updated.Format(time.RFC3339), "updated_at": updated.Format(time.RFC3339),
			"dependency":        map[string]any{"package": map[string]any{"name": "lodash"}},
			"security_advisory": map[string]any{"severity": "high"},
		}
	}
	fake.issuesFn = func(page int) any { return []any{} }
	fake.dependabotFn = func(cursor string) (any, string) {
		switch cursor {
		case "":
			items := make([]map[string]any, 0, 50)
			for i := 1; i <= 50; i++ {
				items = append(items, alert(i))
			}
			return items, "cursor-2"
		case "cursor-2":
			return []map[string]any{alert(51)}, ""
		default:
			return []any{}, ""
		}
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	if got := fake.dependabotPages.Load(); got < 2 {
		t.Fatalf("第一页满 50 条时应按游标继续拉第二页，实际请求 %d 次", got)
	}
	_, pageResult, err := data.SecurityAlerts().List(ctx, store.ListFilter{Page: 1, PerPage: 100, RepositoryID: repo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if pageResult.Total != 51 {
		t.Fatalf("两页共 51 条告警应全部落库，total=%d", pageResult.Total)
	}
	// 抽查第二页唯一一条的字段映射（依赖名与 advisory 严重度回填）。
	last, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindDependabot, 51)
	if err != nil {
		t.Fatal(err)
	}
	if last.RuleOrDependency != "lodash" || last.Severity != "high" {
		t.Fatalf("告警字段映射错误: rule=%s severity=%s", last.RuleOrDependency, last.Severity)
	}
}

// TestReconcileAlertsUnavailableNotPartial 验证仓库未开启 code/secret scanning
// （GitHub 返回 404）时对账静默跳过该类告警，不标记 reconcile_partial：
// 功能未开启是静态状态，反复重试结果不变，不应污染"最后同步"状态。
func TestReconcileAlertsUnavailableNotPartial(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	fake.issuesFn = func(page int) any { return []any{} }
	fake.alertHTTPStatus = map[string]int{
		"code_scanning":   http.StatusNotFound,
		"secret_scanning": http.StatusNotFound,
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncErrorCode != "" {
		t.Fatalf("功能未开启不应标记部分失败，got %s", got.LastSyncErrorCode)
	}
}

// TestReconcilePREnrichBudget 验证单轮 PR enrich 预算上限：
// 30 个待 enrich 的新 PR 只允许 25 次 PR 详情请求，超预算的 PR 仍须正常落库。
// TestReconcileRespectsCapabilityToggles 验证能力开关对对账的分流：
// 关闭 PR/Actions/告警后，仅 Issues 被采集，对应 GitHub API 完全不被请求。
func TestReconcileRespectsCapabilityToggles(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.issuesFn = func(page int) any {
		return []map[string]any{
			{
				"number": 1, "state": "open", "title": "保留的 issue",
				"html_url":   "https://github.com/acme/demo/issues/1",
				"updated_at": updated.Format(time.RFC3339),
				"user":       map[string]any{"login": "alice"},
				"labels":     []any{}, "assignees": []any{},
			},
			{
				"number": 2, "state": "open", "title": "被开关关闭的 PR",
				"html_url":     "https://github.com/acme/demo/pull/2",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/2"},
				"updated_at":   updated.Format(time.RFC3339),
				"user":         map[string]any{"login": "bob"},
				"labels":       []any{}, "assignees": []any{},
			},
		}
	}

	off := false
	if err := data.Repositories().UpdateSettings(ctx, repo.ID, store.RepositorySettings{
		PrEnabled: &off, ActionsEnabled: &off, AlertsEnabled: &off,
	}); err != nil {
		t.Fatal(err)
	}
	// ReconcileRepository 消费的是传入快照：必须取回开关更新后的仓库。
	repo, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	if got := fake.actionsPages.Load(); got != 0 {
		t.Fatalf("Actions 关闭不应请求 actions runs，got %d", got)
	}
	if got := fake.dependabotPages.Load(); got != 0 {
		t.Fatalf("告警关闭不应请求 dependabot，got %d", got)
	}
	if _, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 1); err != nil {
		t.Fatalf("issue 应正常采集: %v", err)
	}
	if _, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 2); err == nil {
		t.Fatal("PR 开关关闭后不应采集 PR")
	}
}

// 全局 feature.actions 关闭：即使仓库级 Actions 开启也不请求 workflow runs。
func TestReconcileRespectsGlobalFeatureActions(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	raw, _ := json.Marshal(false)
	if _, err := data.Settings().Upsert(ctx, store.SystemSetting{
		ID: "feat-actions-off", Key: store.SettingFeatureActions, ValueJSON: raw,
		UpdatedAt: time.Now().UTC(), UpdatedBy: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if !repo.ActionsEnabled {
		t.Fatal("仓库级 Actions 应默认开启")
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	if got := fake.actionsPages.Load(); got != 0 {
		t.Fatalf("全局 Actions 关闭不应请求 actions runs，got %d", got)
	}
}

// TestAlertUnavailableClassification 表驱动守护告警不可用判定：
// 仅 HTTP 状态码按 kind 命中才静默跳过，其余错误视为临时故障参与重试。
func TestAlertUnavailableClassification(t *testing.T) {
	httpErr := func(code int) error { return &githubx.HTTPStatusError{StatusCode: code} }
	cases := []struct {
		name string
		kind string
		err  error
		want bool
	}{
		{"dependabot 400 不可用", store.AlertKindDependabot, httpErr(400), true},
		{"dependabot 403 不可用", store.AlertKindDependabot, httpErr(403), true},
		{"dependabot 500 临时故障", store.AlertKindDependabot, httpErr(500), false},
		{"code_scanning 403 不可用", store.AlertKindCodeScanning, httpErr(403), true},
		{"code_scanning 404 不可用", store.AlertKindCodeScanning, httpErr(404), true},
		{"code_scanning 500 临时故障", store.AlertKindCodeScanning, httpErr(500), false},
		{"secret_scanning 404 不可用", store.AlertKindSecretScanning, httpErr(404), true},
		{"secret_scanning 403 临时故障", store.AlertKindSecretScanning, httpErr(403), false},
		{"非 HTTP 错误临时故障", store.AlertKindDependabot, fmt.Errorf("boom"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := alertUnavailable(c.kind, c.err); got != c.want {
				t.Fatalf("alertUnavailable(%s, %v) = %v, want %v", c.kind, c.err, got, c.want)
			}
		})
	}
}

// 全局 issues 与 pull_requests 开关全关：不请求 Issues API，且不推进 issues 游标。
// 游标保留旧值，重新开启后增量同步仍能拉回关窗期内的变更（防数据缺口回归）。
func TestReconcileSkipsCursorWhenIssuesAndPRsDisabled(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	off, _ := json.Marshal(false)
	for _, key := range []string{store.SettingFeatureIssues, store.SettingFeaturePullRequests} {
		if _, err := data.Settings().Upsert(ctx, store.SystemSetting{
			ID: "feat-" + key, Key: key, ValueJSON: off,
			UpdatedAt: time.Now().UTC(), UpdatedBy: "test",
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Issues API 有数据返回，用于证明「未请求」而非「请求了但没数据」。
	fake.issuesFn = func(page int) any {
		return []map[string]any{{
			"number": 1, "state": "open", "title": "不应被采集",
			"html_url":   "https://github.com/acme/demo/issues/1",
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"user":       map[string]any{"login": "alice"},
			"labels":     []any{}, "assignees": []any{},
		}}
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	if got := fake.issuesPages.Load(); got != 0 {
		t.Fatalf("全局 issues/PR 关闭不应请求 issues API，got %d", got)
	}
	if _, err := data.Cursors().Get(ctx, repo.ID, "issues"); err == nil {
		t.Fatal("issues/PR 全关时不应推进 issues 游标")
	}
	// 仓库最后同步时间仍应刷新（对账确实执行过）。
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncedAt == nil {
		t.Fatal("last_synced_at 应被更新")
	}
}

// 监控总开关关闭的仓库：整仓跳过对账，不产生任何 GitHub 请求。
func TestReconcileSkipsMonitorDisabledRepo(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	off := false
	if err := data.Repositories().UpdateSettings(ctx, repo.ID, store.RepositorySettings{MonitorEnabled: &off}); err != nil {
		t.Fatal(err)
	}
	repo, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("关监控的仓库应静默跳过: %v", err)
	}
	if got := fake.issuesPages.Load(); got != 0 {
		t.Fatalf("关监控不应请求 issues，got %d", got)
	}
	if got := fake.actionsPages.Load(); got != 0 {
		t.Fatalf("关监控不应请求 actions runs，got %d", got)
	}
}

// GitHub 侧已归档（is_archived=true 但状态未联动）的历史不一致仓库：
// 对账轮顺手收口归档并跳过采集。
func TestReconcileAllConvergesArchivedRepo(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	// 模拟历史不一致：is_archived=true 但 sync_status 仍 active、开关全开（Upsert 保留开关）。
	if _, err := data.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: repo.Owner, Name: repo.Name, FullName: repo.FullName,
		InstallationID: repo.InstallationID, IsArchived: true,
		HTMLURL: repo.HTMLURL,
	}); err != nil {
		t.Fatal(err)
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileAll(ctx, 10); err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusArchived {
		t.Fatalf("归档仓应收口为 archived，got %s", got.SyncStatus)
	}
	if got.MonitorEnabled || got.ActionsEnabled {
		t.Fatalf("归档联动应关闭开关: %+v", got)
	}
	if got := fake.issuesPages.Load(); got != 0 {
		t.Fatalf("归档仓不应再采集，got issues 请求 %d 次", got)
	}
}

func TestReconcilePREnrichBudget(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.issuesFn = func(page int) any {
		items := make([]map[string]any, 0, 30)
		for i := 0; i < 30; i++ {
			n := 100 + i
			items = append(items, map[string]any{
				"number": n, "state": "open", "title": fmt.Sprintf("PR %d", n),
				"html_url":     fmt.Sprintf("https://github.com/acme/demo/pull/%d", n),
				"pull_request": map[string]any{"url": fmt.Sprintf("https://api.github.com/repos/acme/demo/pulls/%d", n)},
				"updated_at":   updated.Format(time.RFC3339),
				"user":         map[string]any{"login": "bob"},
				"labels":       []any{}, "assignees": []any{},
			})
		}
		return items
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	// 预算是防打爆 5000 次/时配额的关键约束，回归会直接放大 API 消耗 4 倍。
	if got := fake.prDetailRequests.Load(); got > prEnrichBudgetPerRound {
		t.Fatalf("PR enrich 超出单轮预算：详情请求 %d 次 > 预算 %d", got, prEnrichBudgetPerRound)
	}
	if got := fake.prDetailRequests.Load(); got != prEnrichBudgetPerRound {
		t.Fatalf("30 个新 PR 应恰好耗尽 %d 次预算，实际 %d 次", prEnrichBudgetPerRound, got)
	}
	// 预算外的 PR 不 enrich，但基础字段必须照常落库。
	_, pageResult, err := data.WorkItems().List(ctx, store.ListFilter{Page: 1, PerPage: 50, RepositoryID: repo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if pageResult.Total != 30 {
		t.Fatalf("30 个 PR 应全部落库，total=%d", pageResult.Total)
	}
}

// addSecondRepo 在测试 Store 中追加同一 installation 下的第二个仓库。
func addSecondRepo(t *testing.T, data store.Store, first store.Repository) store.Repository {
	t.Helper()
	second, err := data.Repositories().Upsert(t.Context(), store.Repository{
		ID: ulid.Make().String(), Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: first.Owner, Name: first.Name + "2", FullName: first.FullName + "2",
		InstallationID: first.InstallationID, HTMLURL: first.HTMLURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return second
}

// 限流（Retry-After 超出等待预算）必须立即停止本轮：
// 不再对剩余候选仓库发起请求，避免逐个仓库连环请求放大次限流。
// 回归：原先限流被当单仓故障记日志后继续打 API，几十个仓库各吃一次 429。
func TestReconcileAllStopsRoundOnRateLimit(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	addSecondRepo(t, data, repo)

	fake.rateLimitIssuesRequests = 1 << 30 // 持续限流
	fake.issues429RetryAfter = "3600"      // 超过 maxRateLimitWait（2 分钟）→ 直接停止本轮

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileAll(ctx, 10); err != nil {
		t.Fatalf("限流停止本轮不应视为失败: %v", err)
	}
	if got := fake.issuesPages.Load(); got != 1 {
		t.Fatalf("限流后应只请求 1 个仓库，实际 %d 次", got)
	}
}

// 限流等待时长在预算内：等待上游建议时长后继续处理剩余候选，整轮不因单仓限流夭折。
func TestReconcileAllWaitsAndContinuesOnRateLimit(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	second := addSecondRepo(t, data, repo)

	oldBudget := maxRateLimitWait
	maxRateLimitWait = 2 * time.Second
	t.Cleanup(func() { maxRateLimitWait = oldBudget })

	fake.rateLimitIssuesRequests = 1 // 仅第一个请求限流
	fake.issues429RetryAfter = "1"

	r := &Reconciler{Store: data, GitHub: fake.client}
	start := time.Now()
	if err := r.ReconcileAll(ctx, 10); err != nil {
		t.Fatalf("等待后续航不应失败: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("应等待上游建议的 1s 再继续，实际耗时 %v", elapsed)
	}
	if got := fake.issuesPages.Load(); got != 2 {
		t.Fatalf("等待后应继续对账第二个仓库，实际请求 %d 次", got)
	}
	// 被限流的仓库不刷新同步时间，另一仓库正常落库。
	synced := 0
	for _, id := range []string{repo.ID, second.ID} {
		got, err := data.Repositories().Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.LastSyncedAt != nil {
			synced++
		}
	}
	if synced != 1 {
		t.Fatalf("限流仓不刷新、另一仓刷新，期望恰好 1 个仓库同步，实际 %d", synced)
	}
}

// 告警对账路径的限流不能被软失败吞掉：必须向上传播终止本轮，
// 否则 ReconcileAll 会继续对下一仓库发起请求（次限流是全安装级信号）。
func TestReconcileAlertsRateLimitPropagates(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	fake.alertHTTPStatus = map[string]int{"code_scanning": http.StatusTooManyRequests}
	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); !githubx.IsRateLimited(err) {
		t.Fatalf("告警路径限流应向上返回，got %v", err)
	}
}

// 快照正路径：门禁触发（全局 Stars 与仓库 StarsEnabled 均默认开启）→ GetRepository 成功
// → StargazersCount>0 → Upsert 落库，sample_date 为当日 UTC 日期。
func TestReconcileWritesStarSnapshot(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	fake.repoMetaFn = func() any {
		return map[string]any{"full_name": "acme/demo", "stargazers_count": 123, "forks_count": 4, "open_issues_count": 2}
	}
	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}

	rows, err := data.RepoStatSnapshots().ListInRange(ctx, []string{repo.ID}, "stargazers", "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("应落 1 条 stargazers 快照，got %d", len(rows))
	}
	row := rows[0]
	if row.RepositoryID != repo.ID {
		t.Fatalf("快照应归属仓库 %s，got %s", repo.ID, row.RepositoryID)
	}
	if row.Value != 123 {
		t.Fatalf("快照值应为 123，got %d", row.Value)
	}
	if want := time.Now().UTC().Format("2006-01-02"); row.SampleDate != want {
		t.Fatalf("快照 sample_date 应为当日 UTC %s，got %s", want, row.SampleDate)
	}
}

// 0 值守卫：stargazers_count=0 时不落快照。
func TestReconcileSkipsZeroStarSnapshot(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	fake.repoMetaFn = func() any {
		return map[string]any{"stargazers_count": 0}
	}
	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}

	rows, err := data.RepoStatSnapshots().ListInRange(ctx, []string{repo.ID}, "stargazers", "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("stargazers_count=0 不应落快照，got %d 行", len(rows))
	}
}

// 软失败路径：元数据端点 500 时对账不阻断、不落快照、不污染 last_sync_error_code，
// 仅记录 star_snapshot_failed 日志。
func TestReconcileStarSnapshotSoftFail(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	var buf bytes.Buffer
	r := &Reconciler{Store: data, GitHub: fake.client, Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	fake.repoMetaHTTPStatus = http.StatusInternalServerError
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("快照软失败不应阻断对账: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("star_snapshot_failed")) {
		t.Fatalf("应记录 star_snapshot_failed 软失败日志，got %q", buf.String())
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncErrorCode != "" {
		t.Fatalf("软失败不应污染错误码，got %s", got.LastSyncErrorCode)
	}
	rows, err := data.RepoStatSnapshots().ListInRange(ctx, []string{repo.ID}, "stargazers", "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("软失败不应落快照，got %d 行", len(rows))
	}
}

// TestReconcileMarkUnavailableOn404 对账兜底：上游 issues 返回 404（仓库已删除或不可见）
// 时标记 unavailable 并终止本轮，与外部仓轮询的降级语义一致；webhook repository.deleted
// 漏投递时靠该路径收口，避免每轮对账反复失败。
func TestReconcileMarkUnavailableOn404(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()

	fake.issuesHTTPStatus = http.StatusNotFound

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("404 兜底不应向外报错: %v", err)
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusUnavailable {
		t.Fatalf("404 后应标记 unavailable，got %q", got.SyncStatus)
	}
	// 后续 ReconcileAll 应跳过该仓（不产生新的 issues 请求）。
	if err := r.ReconcileAll(ctx, 10); err != nil {
		t.Fatalf("ReconcileAll 不应报错: %v", err)
	}
	if got := fake.issuesPages.Load(); got != 1 {
		t.Fatalf("unavailable 后不应再请求 issues，got %d", got)
	}
}

// TestReconcileWithdrawsMissingDependabotAlert 验证告警差集对账：
// GitHub 撤回（从列表消失）的本地 open 告警被标记 withdrawn；仍在列表中的告警与
// 已终态（fixed/dismissed）告警不受影响；重复对账幂等，不反复改写 withdrawn 行。
func TestReconcileWithdrawsMissingDependabotAlert(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	seedAlert := func(n int, state string) {
		t.Helper()
		if _, _, err := data.SecurityAlerts().UpsertIfNewer(ctx, store.SecurityAlert{
			RepositoryID: repo.ID, AlertKind: store.AlertKindDependabot, AlertNumber: n, State: state,
			Severity: "high", RuleOrDependency: "lodash",
			HTMLURL:         fmt.Sprintf("https://github.com/acme/demo/security/dependabot/%d", n),
			SourceUpdatedAt: updated,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 本地预置：1/2/3 仍存在于远端列表，4 已被 GitHub 撤回（不再返回）。
	seedAlert(1, "open")
	seedAlert(2, "fixed")
	seedAlert(3, "dismissed")
	seedAlert(4, "open")

	remote := func(n int, state string) map[string]any {
		return map[string]any{
			"number": n, "state": state,
			"html_url":   fmt.Sprintf("https://github.com/acme/demo/security/dependabot/%d", n),
			"created_at": updated.Format(time.RFC3339), "updated_at": updated.Format(time.RFC3339),
			"dependency":        map[string]any{"package": map[string]any{"name": "lodash"}},
			"security_advisory": map[string]any{"severity": "high"},
		}
	}
	fake.issuesFn = func(page int) any { return []any{} }
	fake.dependabotFn = func(cursor string) (any, string) {
		return []map[string]any{remote(1, "open"), remote(2, "fixed"), remote(3, "dismissed")}, ""
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}

	// 仍存在于远端列表的告警保留原状态。
	for _, n := range []int{1, 2, 3} {
		got, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindDependabot, n)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == store.AlertStateWithdrawn {
			t.Fatalf("告警 %d 仍在远端列表，不应被撤回标记", n)
		}
	}
	// 远端已消失的 open 告警被标记 withdrawn。
	got, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindDependabot, 4)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.AlertStateWithdrawn {
		t.Fatalf("远端已消失的 open 告警应标记 withdrawn，got %q", got.State)
	}
	withdrawnAt := got.UpdatedAt

	// 被撤回告警落一条抑制事件：管理台事件流可追溯，但不推送通知、不进定期报告。
	events := listEvents(t, data, repo.ID)
	withdrawn := 0
	var ev store.Event
	for _, e := range events {
		if e.Action == store.AlertStateWithdrawn {
			withdrawn++
			ev = e
		}
	}
	if withdrawn != 1 {
		t.Fatalf("应恰好落 1 条 withdrawn 事件，got %d", withdrawn)
	}
	if ev.Kind != store.AlertKindDependabot || !ev.SuppressNotification || ev.Title != "lodash" {
		t.Fatalf("withdrawn 事件字段错误: kind=%s suppress=%v title=%s", ev.Kind, ev.SuppressNotification, ev.Title)
	}
	if ev.SubjectNumber == nil || *ev.SubjectNumber != 4 {
		t.Fatalf("withdrawn 事件应指向告警 4，got %v", ev.SubjectNumber)
	}
	if ev.HTMLURL != "https://github.com/acme/demo/security/dependabot/4" {
		t.Fatalf("withdrawn 事件应带告警链接，got %s", ev.HTMLURL)
	}

	// 幂等：再次对账 withdrawn 行不被改写（UpdatedAt 不前进），也不再产生新事件。
	time.Sleep(5 * time.Millisecond)
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("第二轮对账应成功: %v", err)
	}
	got2, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindDependabot, 4)
	if err != nil {
		t.Fatal(err)
	}
	if got2.State != store.AlertStateWithdrawn || !got2.UpdatedAt.Equal(withdrawnAt) {
		t.Fatalf("withdrawn 应幂等：state=%s updated_at=%v -> %v", got2.State, withdrawnAt, got2.UpdatedAt)
	}
	if n := countWithdrawnEvents(t, data, repo.ID); n != 1 {
		t.Fatalf("第二轮对账不应重复产生 withdrawn 事件，got %d", n)
	}
}

// listEvents 返回某仓库的事件列表（测试辅助）。
func listEvents(t *testing.T, data store.Store, repoID string) []store.Event {
	t.Helper()
	items, _, err := data.Events().List(t.Context(), store.ListFilter{Page: 1, PerPage: 100, RepositoryID: repoID})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// countWithdrawnEvents 统计某仓库 withdrawn 动作的事件数（测试辅助）。
func countWithdrawnEvents(t *testing.T, data store.Store, repoID string) int {
	t.Helper()
	n := 0
	for _, e := range listEvents(t, data, repoID) {
		if e.Action == store.AlertStateWithdrawn {
			n++
		}
	}
	return n
}

// TestReconcileSkipsDiffWhenAlertPagesTruncated 验证页数预算截断时不执行差集：
// 远端列表未完整拉取时，不能把"还没拉到"误判为"已消失"而误标撤回。
func TestReconcileSkipsDiffWhenAlertPagesTruncated(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	// 本地 open 告警 1：远端每页 50 条、翻页超出 MaxPages 预算时永远拉不到它。
	if _, _, err := data.SecurityAlerts().UpsertIfNewer(ctx, store.SecurityAlert{
		RepositoryID: repo.ID, AlertKind: store.AlertKindDependabot, AlertNumber: 1, State: "open",
		Severity: "high", RuleOrDependency: "lodash",
		HTMLURL: "https://github.com/acme/demo/security/dependabot/1", SourceUpdatedAt: updated,
	}); err != nil {
		t.Fatal(err)
	}

	page := 0
	fake.issuesFn = func(page int) any { return []any{} }
	fake.dependabotFn = func(cursor string) (any, string) {
		page++
		items := make([]map[string]any, 0, 50)
		for i := 1; i <= 50; i++ {
			n := 1000 + page*50 + i
			items = append(items, map[string]any{
				"number": n, "state": "open",
				"html_url":   fmt.Sprintf("https://github.com/acme/demo/security/dependabot/%d", n),
				"created_at": updated.Format(time.RFC3339), "updated_at": updated.Format(time.RFC3339),
				"dependency":        map[string]any{"package": map[string]any{"name": "lodash"}},
				"security_advisory": map[string]any{"severity": "high"},
			})
		}
		return items, "cursor-next"
	}

	r := &Reconciler{Store: data, GitHub: fake.client, MaxPages: 3}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	if got := fake.dependabotPages.Load(); got != 3 {
		t.Fatalf("MaxPages=3 应恰好请求 3 页，got %d", got)
	}
	got, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindDependabot, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "open" {
		t.Fatalf("截断轮不应执行差集，本地告警应保持 open，got %q", got.State)
	}
}

// TestReconcileWithdrawsMissingCodeScanningAlert 验证 page 分页告警（code_scanning）
// 同样执行差集对账：远端消失的 open 告警被标记 withdrawn。
func TestReconcileWithdrawsMissingCodeScanningAlert(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	if _, _, err := data.SecurityAlerts().UpsertIfNewer(ctx, store.SecurityAlert{
		RepositoryID: repo.ID, AlertKind: store.AlertKindCodeScanning, AlertNumber: 5, State: "open",
		Severity: "error", RuleOrDependency: "injection",
		HTMLURL: "https://github.com/acme/demo/security/code-scanning/5", SourceUpdatedAt: updated,
	}); err != nil {
		t.Fatal(err)
	}

	fake.issuesFn = func(page int) any { return []any{} }
	// 远端仅返回 6：5 已被撤回。
	fake.codeScanningFn = func(page int) any {
		return []map[string]any{{
			"number": 6, "state": "open", "html_url": "https://github.com/acme/demo/security/code-scanning/6",
			"created_at": updated.Format(time.RFC3339), "updated_at": updated.Format(time.RFC3339),
			"rule": map[string]any{"id": "injection", "severity": "error"},
		}}
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}
	got, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindCodeScanning, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.AlertStateWithdrawn {
		t.Fatalf("远端消失的 code_scanning open 告警应标记 withdrawn，got %q", got.State)
	}
	if _, err := data.SecurityAlerts().GetByIdentity(ctx, repo.ID, store.AlertKindCodeScanning, 6); err != nil {
		t.Fatalf("远端存在的告警 6 应落库: %v", err)
	}
}

// TestReconcileRepository评审非终态清空决策 守护：旧行带 changes_requested 时，
// 最新评审为 COMMENTED（非终态）应清空 ReviewDecision，而非残留旧终态形成
// COMMENTED + changes_requested 的自矛盾字段对。
func TestReconcileRepository评审非终态清空决策(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)
	// 预置旧行：曾被要求修改（CHANGES_REQUESTED 终态）。
	if _, _, err := data.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-pr-2", RepositoryID: repo.ID, Number: 2, Kind: store.WorkItemKindPR,
		State: "open", Title: "增加缓存层", HTMLURL: "https://github.com/acme/demo/pull/2",
		SourceUpdatedAt: updated.Add(-time.Hour),
		ReviewState:     "CHANGES_REQUESTED", ReviewDecision: "changes_requested",
	}, nil); err != nil {
		t.Fatal(err)
	}
	fake.prReviewsState = "COMMENTED"
	fake.issuesFn = func(page int) any {
		return []map[string]any{
			{
				"number": 2, "state": "open", "title": "增加缓存层",
				"html_url":     "https://github.com/acme/demo/pull/2",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/2"},
				"updated_at":   updated.Format(time.RFC3339),
				"user":         map[string]any{"login": "bob"},
				"labels":       []any{}, "assignees": []any{},
			},
		}
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("成功路径不应报错: %v", err)
	}
	pr, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if pr.ReviewState != "COMMENTED" {
		t.Fatalf("ReviewState 应更新为 COMMENTED，got %s", pr.ReviewState)
	}
	if pr.ReviewDecision != "" {
		t.Fatalf("非终态评审应清空 ReviewDecision，got %q", pr.ReviewDecision)
	}
}

// upsertFailingWorkItems 包装真实 WorkItemStore：UpsertIfNewer 恒定返回存储错误，
// 模拟数据库写入失败（磁盘错误、约束冲突等）。
type upsertFailingWorkItems struct {
	store.WorkItemStore
}

func (s upsertFailingWorkItems) UpsertIfNewer(context.Context, store.WorkItem, *store.WorkItem) (store.WorkItem, bool, error) {
	return store.WorkItem{}, false, errors.New("simulated disk I/O error")
}

// readFailingWorkItems 包装真实 WorkItemStore：GetByRepoNumber 恒定返回非 NotFound 错误，
// 模拟瞬时读失败（数据库锁竞争、连接中断）。
type readFailingWorkItems struct {
	store.WorkItemStore
}

func (s readFailingWorkItems) GetByRepoNumber(context.Context, string, int) (store.WorkItem, error) {
	return store.WorkItem{}, errors.New("simulated read failure")
}

// workItemsFailingStore 仅替换 WorkItems()，其余存储能力委派给真实 store。
type workItemsFailingStore struct {
	store.Store
	wrapWorkItems func(store.WorkItemStore) store.WorkItemStore
}

func (s workItemsFailingStore) WorkItems() store.WorkItemStore {
	return s.wrapWorkItems(s.Store.WorkItems())
}

func (s workItemsFailingStore) WithTx(ctx context.Context, callback func(store.Store) error) error {
	return s.Store.WithTx(ctx, func(tx store.Store) error {
		return callback(workItemsFailingStore{Store: tx, wrapWorkItems: s.wrapWorkItems})
	})
}

// 写入失败不得静默吞掉：必须标记仓库部分失败、记录 error_code 日志，
// 且不推进 issues 游标（否则失败条目被 since 过滤永久跳过，下轮无从补齐）。
func TestReconcileWorkItemUpsertFailureNotSilent(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	fake.issuesFn = func(page int) any {
		return []map[string]any{{
			"number": 1, "state": "open", "title": "写入将失败",
			"html_url":   "https://github.com/acme/demo/issues/1",
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"user":       map[string]any{"login": "alice"},
			"labels":     []any{}, "assignees": []any{},
		}}
	}
	failing := workItemsFailingStore{Store: data, wrapWorkItems: func(items store.WorkItemStore) store.WorkItemStore { return upsertFailingWorkItems{items} }}

	var buf bytes.Buffer
	r := &Reconciler{Store: failing, GitHub: fake.client, Logger: slog.New(slog.NewJSONHandler(&buf, nil))}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("单条写入失败不应让整轮对账报错: %v", err)
	}
	items, _, err := data.WorkItems().List(ctx, store.ListFilter{Page: 1, PerPage: 20, RepositoryID: repo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("写入失败时不应有 WorkItem 落库，got %d", len(items))
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncErrorCode != "reconcile_partial" {
		t.Fatalf("写入失败应标记部分失败，got %q", got.LastSyncErrorCode)
	}
	if !strings.Contains(buf.String(), "reconcile_upsert_failed") {
		t.Fatalf("写入失败应记录 error_code=reconcile_upsert_failed 日志，got: %s", buf.String())
	}
	if _, err := data.Cursors().Get(ctx, repo.ID, "issues"); err == nil {
		t.Fatal("存在写入失败时不应推进 issues 游标")
	}
}

func TestReconcileBaselineWorkItemFailureDoesNotFinishBaseline(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	if err := data.Repositories().UpdateSettings(ctx, repo.ID, store.RepositorySettings{}); err != nil {
		t.Fatal(err)
	}
	// 直接更新状态，保留 fixture 的其它字段。
	repo.SyncStatus = store.SyncStatusBaseline
	if _, err := data.Repositories().Upsert(ctx, repo); err != nil {
		t.Fatal(err)
	}
	fake.issuesFn = func(page int) any {
		return []map[string]any{{
			"number": 1, "state": "open", "title": "基线写入失败",
			"html_url":   "https://github.com/acme/demo/issues/1",
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"user":       map[string]any{"login": "alice"}, "labels": []any{}, "assignees": []any{},
		}}
	}
	failing := workItemsFailingStore{Store: data, wrapWorkItems: func(items store.WorkItemStore) store.WorkItemStore { return upsertFailingWorkItems{items} }}
	r := &Reconciler{Store: failing, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("基线单条写入失败不应让整轮报错: %v", err)
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusBaseline || got.BaselineFinishedAt != nil {
		t.Fatalf("基线软失败不应标记完成: status=%s finished_at=%v", got.SyncStatus, got.BaselineFinishedAt)
	}
}

// PR 旧行读取失败不得把零值当作"不存在"：既不能白烧一轮 enrich（4 次 API），
// 也不能让 UpsertIfNewer 内查再次失败后撞唯一索引；必须计入部分失败并留痕。
func TestReconcileWorkItemReadFailureSkipsEnrich(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	fake.issuesFn = func(page int) any {
		return []map[string]any{{
			"number": 7, "state": "open", "title": "读取将失败",
			"html_url":     "https://github.com/acme/demo/pull/7",
			"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/7"},
			"updated_at":   time.Now().UTC().Format(time.RFC3339),
			"user":         map[string]any{"login": "alice"},
			"labels":       []any{}, "assignees": []any{},
		}}
	}
	failing := workItemsFailingStore{Store: data, wrapWorkItems: func(items store.WorkItemStore) store.WorkItemStore { return readFailingWorkItems{items} }}

	var buf bytes.Buffer
	r := &Reconciler{Store: failing, GitHub: fake.client, Logger: slog.New(slog.NewJSONHandler(&buf, nil))}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("单条读取失败不应让整轮对账报错: %v", err)
	}
	if got := fake.prDetailRequests.Load(); got != 0 {
		t.Fatalf("读取失败不应触发 PR enrich（浪费 API 配额），got %d 次 PR 详情请求", got)
	}
	got, err := data.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncErrorCode != "reconcile_partial" {
		t.Fatalf("读取失败应标记部分失败，got %q", got.LastSyncErrorCode)
	}
	if !strings.Contains(buf.String(), "work_item_read_failed") {
		t.Fatalf("读取失败应记录 error_code=work_item_read_failed 日志，got: %s", buf.String())
	}
	if _, err := data.Cursors().Get(ctx, repo.ID, "issues"); err == nil {
		t.Fatal("存在读取失败时不应推进 issues 游标")
	}
}

// graphQLPRBatch 生成一份 GraphQL 批量响应：单条 OPEN PR + 两个 Check 上下文（1 成功 1 失败）。
func graphQLPRBatch(prNumber int) map[string]any {
	return map[string]any{
		"data": map[string]any{
			"repository": map[string]any{
				"pullRequests": map[string]any{
					"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
					"nodes": []map[string]any{
						{
							"id": "PR_2", "number": prNumber, "title": "增加缓存层",
							"state": "OPEN", "isDraft": false, "mergeable": "MERGEABLE", "headRefOid": "abc123",
							"commits": map[string]any{"nodes": []map[string]any{
								{"commit": map[string]any{
									"oid": "abc123",
									"statusCheckRollup": map[string]any{
										"contexts": map[string]any{
											"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
											"nodes": []map[string]any{
												{"__typename": "CheckRun", "id": "cr1", "name": "ci", "status": "COMPLETED", "conclusion": "SUCCESS", "detailsUrl": "https://github.com/acme/demo/actions/runs/1"},
												{"__typename": "CheckRun", "id": "cr2", "name": "lint", "status": "COMPLETED", "conclusion": "FAILURE", "detailsUrl": "https://github.com/acme/demo/actions/runs/2"},
											},
										},
									},
								}},
							}},
						},
					},
				},
			},
		},
	}
}

// TestReconcileGraphQLBatchEnrich 验证 GraphQL 批量上下文被用于 PR enrich：
// 检查统计由一次 /graphql 调用回填，REST 的 PR 详情与 check-runs 被跳过（prDetailRequests == 0）。
func TestReconcileGraphQLBatchEnrich(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.graphqlFn = func() any { return graphQLPRBatch(2) }
	fake.issuesFn = func(page int) any {
		return []map[string]any{
			{
				"number": 2, "state": "open", "title": "增加缓存层",
				"html_url":     "https://github.com/acme/demo/pull/2",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/2"},
				"updated_at":   updated.Format(time.RFC3339),
				"user":         map[string]any{"login": "bob"},
				"labels":       []map[string]any{{"name": "enhancement"}}, "assignees": []any{},
			},
		}
	}

	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}

	if got := fake.graphqlRequests.Load(); got != 1 {
		t.Fatalf("应发起一次 /graphql 批量请求，got %d", got)
	}
	if got := fake.prDetailRequests.Load(); got != 0 {
		t.Fatalf("GraphQL 命中后不应再走 REST PR 详情，got %d 次", got)
	}

	pr, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	// 检查统计由 GraphQL 上下文回填：1 成功 + 1 失败。
	if pr.CheckStatus != "failure" || pr.ChecksTotal != 2 || pr.ChecksPassed != 1 {
		t.Fatalf("GraphQL 检查统计回填错误，status=%s total=%d passed=%d", pr.CheckStatus, pr.ChecksTotal, pr.ChecksPassed)
	}
	// review/reviewers 仍走 REST（GraphQL 不返回该字段）。
	if pr.ReviewState != "APPROVED" || len(pr.Reviewers) != 1 {
		t.Fatalf("评审信息应仍走 REST enrich，state=%s reviewers=%v", pr.ReviewState, pr.Reviewers)
	}
}

// TestReconcileGraphQLPermissionDeniedNoFallback 验证权限缺失时严禁回退 REST：
// GraphQL 返回 FORBIDDEN 后本轮跳过 PR enrich，REST 详情请求计数为 0。
func TestReconcileGraphQLPermissionDeniedNoFallback(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.graphqlFn = func() any {
		return map[string]any{"errors": []map[string]any{{"type": "FORBIDDEN", "message": "not accessible"}}}
	}
	fake.issuesFn = func(page int) any {
		return []map[string]any{
			{
				"number": 2, "state": "open", "title": "增加缓存层",
				"html_url":     "https://github.com/acme/demo/pull/2",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/2"},
				"updated_at":   updated.Format(time.RFC3339),
				"user":         map[string]any{"login": "bob"},
				"labels":       []any{}, "assignees": []any{},
			},
		}
	}

	var buf bytes.Buffer
	r := &Reconciler{Store: data, GitHub: fake.client, Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("对账应成功: %v", err)
	}

	if got := fake.prDetailRequests.Load(); got != 0 {
		t.Fatalf("权限缺失严禁回退 REST，got %d 次 PR 详情请求", got)
	}
	if !strings.Contains(buf.String(), "graphql_permission_denied") {
		t.Fatalf("应记录 graphql_permission_denied 日志，got: %s", buf.String())
	}
}

type mockReconcileEvaluator struct {
	mu     sync.Mutex
	events []normalizer.Result
}

type failedReconcileEvaluator struct{}

func (failedReconcileEvaluator) Evaluate(context.Context, normalizer.Result, string) error {
	return errors.New("transient outbox error")
}

func (m *mockReconcileEvaluator) Evaluate(ctx context.Context, res normalizer.Result, repoName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, res)
	return nil
}

func TestReconciler_CompensatoryNotificationDispatched(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.issuesFn = func(page int) any {
		return []map[string]any{
			{
				"number": 42, "state": "open", "title": "Missed Webhook Bug",
				"html_url":   "https://github.com/acme/demo/issues/42",
				"updated_at": updated.Format(time.RFC3339),
				"created_at": updated.Add(-time.Minute).Format(time.RFC3339),
				"body":       "Issue 正文供自动分诊",
				"user":       map[string]any{"login": "alice"},
				"labels":     []any{}, "assignees": []any{},
			},
		}
	}

	eval := &mockReconcileEvaluator{}
	r := &Reconciler{Store: data, GitHub: fake.client, Evaluator: eval}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}

	eval.mu.Lock()
	defer eval.mu.Unlock()
	if len(eval.events) != 1 {
		t.Fatalf("expected 1 compensatory notification, got %d", len(eval.events))
	}
	if eval.events[0].Event == nil || eval.events[0].Event.Title != "Missed Webhook Bug" {
		t.Errorf("unexpected event: %+v", eval.events[0].Event)
	}
	if event := eval.events[0].Event; event.Action != "opened" || event.PayloadSummary["body"] != "Issue 正文供自动分诊" {
		t.Fatalf("对账应创建带正文的 opened 事件: %+v", event)
	}
	// 同一 Issue 的真实 Webhook 即使带有另一份更新时间与标题，也只补一次。
	raw := []byte(`{"action":"opened","installation":{"id":4242},"repository":{"name":"demo","full_name":"acme/demo","owner":{"login":"acme"}},"issue":{"number":42,"title":"Earlier title","state":"open","updated_at":"2026-12-13T17:54:15Z","user":{"login":"alice"}}}`)
	res, err := (&normalizer.Processor{Store: data}).Process(ctx, "issues", "late-webhook", raw)
	if err != nil || res.Event != nil {
		t.Fatalf("晚到的 opened 不应重复生成事件: %+v, %v", res, err)
	}
}

func TestReconciler_CompensatoryNotificationRateLimit(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	updated := time.Now().UTC().Truncate(time.Second)

	fake.issuesFn = func(page int) any {
		var list []map[string]any
		for i := 1; i <= 15; i++ {
			list = append(list, map[string]any{
				"number": 100 + i, "state": "open", "title": fmt.Sprintf("Missed Issue %d", i),
				"html_url":   fmt.Sprintf("https://github.com/acme/demo/issues/%d", 100+i),
				"updated_at": updated.Format(time.RFC3339),
				"user":       map[string]any{"login": "alice"},
				"labels":     []any{}, "assignees": []any{},
			})
		}
		return list
	}

	eval := &mockReconcileEvaluator{}
	r := &Reconciler{Store: data, GitHub: fake.client, Evaluator: eval}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}

	eval.mu.Lock()
	defer eval.mu.Unlock()
	if len(eval.events) != maxCompensatoryNotificationsPerRound {
		t.Fatalf("expected rate-limited %d notifications, got %d", maxCompensatoryNotificationsPerRound, len(eval.events))
	}
}

func TestReconciler_CompensatesOpenedAfterWorkItemSnapshotExists(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	createdAt := time.Now().UTC().Truncate(time.Second)
	baselineAt := createdAt.Add(-time.Hour)
	repo.BaselineFinishedAt = &baselineAt
	repo, err := data.Repositories().Upsert(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf(`{"action":"status_changed","installation":{"id":4242},"repository":{"name":"demo","full_name":"acme/demo","owner":{"login":"acme"}},"issue":{"number":42,"title":"Missed opened","state":"open","updated_at":%q,"user":{"login":"alice"}}}`, createdAt.Format(time.RFC3339)))
	if _, err := (&normalizer.Processor{Store: data}).Process(t.Context(), "issues", "status", raw); err != nil {
		t.Fatal(err)
	}
	fake.issuesFn = func(int) any {
		return []map[string]any{{
			"number": 42, "state": "open", "title": "Missed opened", "body": "Steps to reproduce",
			"html_url": "https://github.com/acme/demo/issues/42", "created_at": createdAt, "updated_at": createdAt,
			"user": map[string]any{"login": "alice"},
		}}
	}
	eval := &mockReconcileEvaluator{}
	r := &Reconciler{Store: data, GitHub: fake.client, Evaluator: eval}
	for range 2 {
		if err := r.ReconcileRepository(t.Context(), repo); err != nil {
			t.Fatal(err)
		}
	}
	if len(eval.events) != 1 || eval.events[0].Event.Action != "opened" {
		t.Fatalf("应补发且仅补发一次 opened 事件，实际 %+v", eval.events)
	}
}

func TestReconciler_RetriesCompensationAfterEvaluatorFailure(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	createdAt := time.Now().UTC().Truncate(time.Second)
	fake.issuesFn = func(int) any {
		return []map[string]any{{
			"number": 42, "state": "open", "title": "Retry", "created_at": createdAt, "updated_at": createdAt,
			"html_url": "https://github.com/acme/demo/issues/42", "user": map[string]any{"login": "alice"},
		}}
	}
	first := &Reconciler{Store: data, GitHub: fake.client, Evaluator: failedReconcileEvaluator{}}
	if err := first.ReconcileRepository(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	events := listEvents(t, data, repo.ID)
	if len(events) != 1 || events[0].Action != "opened" {
		t.Fatalf("失败后应保留持久事件: %+v", events)
	}
	// GitHub 不再返回该 Issue，重启后的对账也应继续已保存的通知评估。
	fake.issuesFn = func(int) any { return []any{} }
	eval := &mockReconcileEvaluator{}
	r := &Reconciler{Store: data, GitHub: fake.client, Evaluator: eval}
	for range 2 {
		if err := r.ReconcileRepository(t.Context(), repo); err != nil {
			t.Fatal(err)
		}
	}
	if len(eval.events) != 1 || eval.events[0].Event.ID != events[0].ID {
		t.Fatalf("应使用持久化 Event ID 仅重试一次通知，实际 %+v", eval.events)
	}
}

func TestReconciler_CompensatesPullRequestCloseOnce(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	closedAt := time.Now().UTC().Truncate(time.Second)
	openedAt := closedAt.Add(-time.Hour)
	if _, _, err := data.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		RepositoryID: repo.ID, Kind: store.WorkItemKindPR, Number: 7, Title: "Pending review",
		State: "open", Author: "alice", SourceUpdatedAt: openedAt, StateHash: "open",
	}, nil); err != nil {
		t.Fatal(err)
	}
	fake.issuesFn = func(int) any {
		return []map[string]any{{
			"number": 7, "state": "closed", "title": "Close PR", "updated_at": closedAt.Add(time.Second), "closed_at": closedAt,
			"html_url": "https://github.com/acme/demo/pull/7", "user": map[string]any{"login": "alice"},
			"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/demo/pulls/7"},
		}}
	}
	eval := &mockReconcileEvaluator{}
	r := &Reconciler{Store: data, GitHub: fake.client, Evaluator: eval}
	if err := r.ReconcileRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if len(eval.events) != 1 || eval.events[0].Event.Action != "closed" || !eval.events[0].Event.OccurredAt.Equal(closedAt) {
		t.Fatalf("应生成可定时去重的 PR 关闭通知，实际 %+v", eval.events)
	}

	raw := []byte(fmt.Sprintf(`{"action":"closed","installation":{"id":4242},"repository":{"name":"demo","full_name":"acme/demo","owner":{"login":"acme"}},"pull_request":{"number":7,"title":"Old title","state":"closed","updated_at":%q,"closed_at":%q,"user":{"login":"alice"}}}`, closedAt.Format(time.RFC3339), closedAt.Format(time.RFC3339)))
	res, err := (&normalizer.Processor{Store: data}).Process(ctx, "pull_request", "late-close", raw)
	if err != nil || res.Event != nil || res.ExistingEvent == nil || res.ExistingEvent.ID != eval.events[0].Event.ID {
		t.Fatalf("迟到的 PR 关闭 Webhook 应命中补偿事件: %+v, %v", res, err)
	}
}

func TestReconcileRejectsRepositoryWithRemovedInstallation(t *testing.T) {
	data, fake, repo := newReconcileFixture(t)
	ctx := t.Context()
	if err := data.Installations().Uninstall(ctx, 4242); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 4243, AccountLogin: "personal", AccountType: "User",
	}); err != nil {
		t.Fatal(err)
	}
	r := &Reconciler{Store: data, GitHub: fake.client}
	if err := r.ReconcileRepository(ctx, repo); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected missing installation, got %v", err)
	}
	if fake.issuesPages.Load() != 0 {
		t.Fatal("reconciliation must not use the remaining account's installation")
	}
}
