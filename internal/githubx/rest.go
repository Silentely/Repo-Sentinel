package githubx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// IssueItem GitHub issues API 条目（含 PR）。
type IssueItem struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	ClosedAt  time.Time `json:"closed_at"`
	User      struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	PullRequest *struct {
		URL      string    `json:"url"`
		MergedAt time.Time `json:"merged_at"`
	} `json:"pull_request"`
	Draft  bool `json:"draft"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	Milestone *struct {
		Title string `json:"title"`
	} `json:"milestone"`
}

// WorkflowRunItem Actions run。
type WorkflowRunItem struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	WorkflowID int64     `json:"workflow_id"`
	RunNumber  int       `json:"run_number"`
	Event      string    `json:"event"`
	Status     string    `json:"status"`
	Conclusion *string   `json:"conclusion"`
	HTMLURL    string    `json:"html_url"`
	HeadBranch string    `json:"head_branch"`
	HeadSHA    string    `json:"head_sha"`
	RunAttempt int       `json:"run_attempt"`
	UpdatedAt  time.Time `json:"updated_at"`
	CreatedAt  time.Time `json:"created_at"`
	Actor      struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"actor"`
}

// AlertItem 安全告警通用结构。
type AlertItem struct {
	Number          int       `json:"number"`
	State           string    `json:"state"`
	HTMLURL         string    `json:"html_url"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Severity        string    `json:"severity"`
	DismissedReason string    `json:"dismissed_reason"`
	Dependency      *struct {
		Package struct {
			Name string `json:"name"`
		} `json:"package"`
	} `json:"dependency"`
	SecurityAdvisory *struct {
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
	} `json:"security_advisory"`
	Rule *struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
	} `json:"rule"`
	SecretType            string `json:"secret_type"`
	SecretTypeDisplayName string `json:"secret_type_display_name"`
}

// RepositoryMeta 仓库元数据（star 快照等用途）。
type RepositoryMeta struct {
	StargazersCount int64 `json:"stargazers_count"`
	ForksCount      int64 `json:"forks_count"`
	OpenIssuesCount int   `json:"open_issues_count"`
}

// ReleaseItem GitHub release 条目（star 仓库 release 追踪用）。
type ReleaseItem struct {
	ID          int64     `json:"id"`
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	Author      struct {
		Login string `json:"login"`
	} `json:"author"`
}

// ReleaseListPerPage 轮询 release 列表的每页条数：单页覆盖数条新 release 的补拉窗口
// （中断后中间版本补发），同时控制响应体大小（release body 随列表一并返回）。
const ReleaseListPerPage = 30

// ListReleases 拉取仓库 release 列表指定页（按发布时间倒序，每页 ReleaseListPerPage 条）。
// page=1 且 ifNoneMatch 非空时带 If-None-Match 条件请求；304 时 modified=false、items 为空。
// page>1 忽略 ifNoneMatch（存储的 ETag 仅对应列表资源第 1 页，翻页不做条件请求）。
// 返回第 1 页的响应 ETag 供下次条件请求；错误分类复用 doJSONReq（限流 / HTTPStatusError），
// 避免与其他 REST 调用两套错误行为漂移。
func (c *AppClient) ListReleases(ctx context.Context, token, owner, repo string, page int, ifNoneMatch string) ([]ReleaseItem, string, bool, int, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/repos/%s/%s/releases?per_page=%d&page=%d", owner, repo, ReleaseListPerPage, page)
	var items []ReleaseItem
	if page > 1 {
		remaining, err := c.DoJSON(ctx, http.MethodGet, path, token, &items)
		if err != nil {
			return nil, "", false, remaining, err
		}
		return items, "", true, remaining, nil
	}
	remaining, etag, err := c.doJSONConditional(ctx, http.MethodGet, path, token, ifNoneMatch, &items)
	if err != nil {
		if errors.Is(err, errNotModified) {
			return nil, etag, false, remaining, nil
		}
		return nil, etag, false, remaining, err
	}
	return items, etag, true, remaining, nil
}

// ListIssues 分页拉取 issues（含 PR）。
func (c *AppClient) ListIssues(ctx context.Context, token, owner, repo string, since *time.Time, page int) ([]IssueItem, int, error) {
	q := url.Values{}
	q.Set("state", "all")
	q.Set("per_page", "100")
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("sort", "updated")
	q.Set("direction", "desc")
	if since != nil {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	path := fmt.Sprintf("/repos/%s/%s/issues?%s", owner, repo, q.Encode())
	var items []IssueItem
	remaining, err := c.DoJSON(ctx, "GET", path, token, &items)
	return items, remaining, err
}

// ListWorkflowRuns 拉取 workflow runs。
func (c *AppClient) ListWorkflowRuns(ctx context.Context, token, owner, repo string, page int) ([]WorkflowRunItem, int, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/repos/%s/%s/actions/runs?per_page=50&page=%d", owner, repo, page)
	var payload struct {
		WorkflowRuns []WorkflowRunItem `json:"workflow_runs"`
	}
	remaining, err := c.DoJSON(ctx, "GET", path, token, &payload)
	return payload.WorkflowRuns, remaining, err
}

// GetRepository 拉取仓库元数据（含 stargazers_count）。
func (c *AppClient) GetRepository(ctx context.Context, token, owner, repo string) (RepositoryMeta, int, error) {
	path := fmt.Sprintf("/repos/%s/%s", owner, repo)
	var meta RepositoryMeta
	remaining, err := c.DoJSON(ctx, "GET", path, token, &meta)
	return meta, remaining, err
}

// ListDependabotAlerts 拉取 dependabot alerts（游标分页）。
// Dependabot 端点不接收 page 参数（GitHub 返回 400），必须用 after 游标翻页；
// cursor 为空表示第一页，返回的 next 为下一页游标（来自 Link header rel="next"），空表示已到最后一页。
func (c *AppClient) ListDependabotAlerts(ctx context.Context, token, owner, repo, cursor string) ([]AlertItem, string, int, error) {
	path := fmt.Sprintf("/repos/%s/%s/dependabot/alerts?per_page=50", owner, repo)
	if cursor != "" {
		path += "&after=" + url.QueryEscape(cursor)
	}
	var items []AlertItem
	remaining, link, err := c.DoJSONPage(ctx, "GET", path, token, &items)
	if err != nil {
		return nil, "", remaining, err
	}
	return items, parseNextAfter(link), remaining, nil
}

// parseNextAfter 从 Link header 提取 rel="next" 指向 URL 中的 after 游标参数。
// GitHub 游标分页端点（如 dependabot alerts）的 Link 形如：
// <https://api.github.com/repos/o/r/dependabot/alerts?after=xxx&per_page=50>; rel="next"
func parseNextAfter(linkHeader string) string {
	linkHeader = strings.TrimSpace(linkHeader)
	if linkHeader == "" {
		return ""
	}
	for _, part := range strings.Split(linkHeader, ",") {
		seg := strings.SplitN(part, ";", 2)
		if len(seg) != 2 || !strings.Contains(seg[1], `rel="next"`) {
			continue
		}
		u, err := url.Parse(strings.Trim(strings.TrimSpace(seg[0]), "<>"))
		if err != nil {
			continue
		}
		if after := u.Query().Get("after"); after != "" {
			return after
		}
	}
	return ""
}

// ListCodeScanningAlerts 拉取 code scanning alerts。
func (c *AppClient) ListCodeScanningAlerts(ctx context.Context, token, owner, repo string, page int) ([]AlertItem, int, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/repos/%s/%s/code-scanning/alerts?per_page=50&page=%d", owner, repo, page)
	var items []AlertItem
	remaining, err := c.DoJSON(ctx, "GET", path, token, &items)
	return items, remaining, err
}

// ListSecretScanningAlerts 拉取 secret scanning alerts。
func (c *AppClient) ListSecretScanningAlerts(ctx context.Context, token, owner, repo string, page int) ([]AlertItem, int, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/repos/%s/%s/secret-scanning/alerts?per_page=50&page=%d", owner, repo, page)
	var items []AlertItem
	remaining, err := c.DoJSON(ctx, "GET", path, token, &items)
	return items, remaining, err
}

// PRReviewItem PR 评估条目。
type PRReviewItem struct {
	ID    int64  `json:"id"`
	State string `json:"state"`
	User  struct {
		Login string `json:"login"`
	} `json:"user"`
	Body        string    `json:"body"`
	SubmittedAt time.Time `json:"submitted_at"`
}

// ListPRReviews 拉取 PR 的评估意见列表。
func (c *AppClient) ListPRReviews(ctx context.Context, token, owner, repo string, prNumber int) ([]PRReviewItem, error) {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", owner, repo, prNumber)
	var items []PRReviewItem
	_, err := c.DoJSON(ctx, "GET", path, token, &items)
	return items, err
}

// CheckRunItem 校验运行条目。
type CheckRunItem struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Output     struct {
		Title string `json:"title"`
	} `json:"output"`
}

// WorkflowJobStep 工作流 Job 的单步执行记录。
type WorkflowJobStep struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Number     int    `json:"number"`
}

// WorkflowJobItem 工作流运行的单个 Job 条目。
type WorkflowJobItem struct {
	ID         int64             `json:"id"`
	Name       string            `json:"name"`
	Status     string            `json:"status"`
	Conclusion string            `json:"conclusion"`
	Steps      []WorkflowJobStep `json:"steps"`
}

// ListWorkflowJobs 拉取指定 workflow run 的 jobs 列表。
func (c *AppClient) ListWorkflowJobs(ctx context.Context, token, owner, repo string, runID int64) ([]WorkflowJobItem, error) {
	const perPage = 100
	const maxPages = 20
	var all []WorkflowJobItem
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/jobs?per_page=%d&page=%d", owner, repo, runID, perPage, page)
		var payload struct {
			Jobs []WorkflowJobItem `json:"jobs"`
		}
		_, link, err := c.DoJSONPage(ctx, http.MethodGet, path, token, &payload)
		if err != nil {
			return nil, err
		}
		all = append(all, payload.Jobs...)
		if !strings.Contains(link, `rel="next"`) || len(payload.Jobs) == 0 {
			return all, nil
		}
	}
	return all, nil
}

// ListCheckRuns 拉取 commit 的校验运行列表。
func (c *AppClient) ListCheckRuns(ctx context.Context, token, owner, repo, ref string) ([]CheckRunItem, error) {
	path := fmt.Sprintf("/repos/%s/%s/commits/%s/check-runs", owner, repo, ref)
	var payload struct {
		CheckRuns []CheckRunItem `json:"check_runs"`
	}
	_, err := c.DoJSON(ctx, "GET", path, token, &payload)
	return payload.CheckRuns, err
}

// ListRequestedReviewers 拉取 PR 的协同评定人列表。
func (c *AppClient) ListRequestedReviewers(ctx context.Context, token, owner, repo string, prNumber int) ([]string, error) {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, prNumber)
	var payload struct {
		Users []struct {
			Login string `json:"login"`
		} `json:"users"`
		Teams []struct {
			Slug string `json:"slug"`
		} `json:"teams"`
	}
	_, err := c.DoJSON(ctx, "GET", path, token, &payload)
	if err != nil {
		return nil, err
	}

	var reviewers []string
	for _, u := range payload.Users {
		reviewers = append(reviewers, u.Login)
	}
	for _, t := range payload.Teams {
		reviewers = append(reviewers, t.Slug)
	}
	return reviewers, nil
}

// PRDetailItem PR 详情条目（用于获取 head SHA）。
type PRDetailItem struct {
	Head struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

// GetPRDetail 拉取 PR 详情（获取 head SHA）。
func (c *AppClient) GetPRDetail(ctx context.Context, token, owner, repo string, prNumber int) (PRDetailItem, error) {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, prNumber)
	var item PRDetailItem
	_, err := c.DoJSON(ctx, "GET", path, token, &item)
	return item, err
}

// InstallationRepo 是 GET /installation/repositories 的条目。
type InstallationRepo struct {
	Fork     bool   `json:"fork"`
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Private  bool   `json:"private"`
	HTMLURL  string `json:"html_url"`
	Archived bool   `json:"archived"`
	Disabled bool   `json:"disabled"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	DefaultBranch string `json:"default_branch"`
}

// repoSource 使 InstallationRepo 满足 normalizer.repoSource 接口，
// 以便直接传给 NormalizeRepository 复用仓库规范化逻辑。
func (r *InstallationRepo) GetFullName() string      { return r.FullName }
func (r *InstallationRepo) GetID() int64             { return r.ID }
func (r *InstallationRepo) GetName() string          { return r.Name }
func (r *InstallationRepo) GetHTMLURL() string       { return r.HTMLURL }
func (r *InstallationRepo) GetArchived() bool        { return r.Archived }
func (r *InstallationRepo) GetPrivate() bool         { return r.Private }
func (r *InstallationRepo) GetDefaultBranch() string { return r.DefaultBranch }
func (r *InstallationRepo) GetOwnerLogin() string    { return r.Owner.Login }

// ListInstallationRepositories 分页列出当前 Installation 可访问的仓库。
func (c *AppClient) ListInstallationRepositories(ctx context.Context, token string, page int) ([]InstallationRepo, int, error) {
	if page <= 0 {
		page = 1
	}
	path := fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page)
	var payload struct {
		Repositories []InstallationRepo `json:"repositories"`
	}
	remaining, err := c.DoJSON(ctx, "GET", path, token, &payload)
	return payload.Repositories, remaining, err
}

// PublicClient 用于外部公开仓轮询（可选 PAT，支持热更新回调）。
type PublicClient struct {
	PAT         string
	PATProvider func() string
	HTTP        *http.Client
	BaseURL     string
}

func (c *PublicClient) effectivePAT() string {
	if c == nil {
		return ""
	}
	// 配置了热更新回调时完全以运行时值为准：运行时显式清空即按匿名请求处理，
	// 不再回退到启动时的静态 PAT，否则管理台移除 PAT 后旧凭据仍会被继续发送。
	if c.PATProvider != nil {
		return strings.TrimSpace(c.PATProvider())
	}
	return c.PAT
}

// StarredRepoItem 用户 star 列表条目（匿名公开枚举用）。
type StarredRepoItem struct {
	FullName string `json:"full_name"`
	Private  bool   `json:"private"`
	Fork     bool   `json:"fork"`
	Archived bool   `json:"archived"`
}

// appClient 透出同源 AppClient 供复用其 JSON 请求实现；
// HTTP/BaseURL 未配置时由 AppClient 请求路径只读回退（共享包级默认客户端，连接池复用）。
func (c *PublicClient) appClient() *AppClient {
	return &AppClient{
		HTTP:    c.HTTP,
		BaseURL: c.BaseURL,
	}
}

// ValidGitHubUsername 判断是否为可安全用于 API 路径的 GitHub 用户名。
// 规则对齐 GitHub 用户名规范：1-39 位字母/数字/连字符，且不以连字符起止。
// 采用 ASCII 线性扫描代替正则，消除正则匹配开销。
func ValidGitHubUsername(username string) bool {
	n := len(username)
	if n < 1 || n > 39 {
		return false
	}
	isAlphaNum := func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	}
	if !isAlphaNum(username[0]) {
		return false
	}
	if n > 1 && !isAlphaNum(username[n-1]) {
		return false
	}
	for i := 1; i < n-1; i++ {
		c := username[i]
		if !isAlphaNum(c) && c != '-' {
			return false
		}
	}
	return true
}

// ListUserStarred 拉取用户公开 star 单页（per_page=100）。
// 返回 link（Link 响应头）供翻页：是否还有下一页须以 rel="next" 是否存在为准
// （末页仍可能带 rel="prev"/"first"），不能以头是否非空判断。
func (c *PublicClient) ListUserStarred(ctx context.Context, username string, page int) ([]StarredRepoItem, string, int, error) {
	if page <= 0 {
		page = 1
	}
	// 用户名来自管理台配置，写入侧已校验字符集；此处再转义，避免历史脏值或其他写入
	// 路径漏校验时把 "/"、空格拼进路径造成路径注入或请求构造失败。
	path := fmt.Sprintf("/users/%s/starred?per_page=100&page=%d", url.PathEscape(username), page)
	var items []StarredRepoItem
	remaining, link, err := c.appClient().DoJSONPage(ctx, "GET", path, c.effectivePAT(), &items)
	return items, link, remaining, err
}

// ListPublicIssues 列出公开仓 issues。
func (c *PublicClient) ListPublicIssues(ctx context.Context, owner, repo string, since *time.Time, page int) ([]IssueItem, int, error) {
	return c.appClient().ListIssues(ctx, c.effectivePAT(), owner, repo, since, page)
}

// GetRepository 拉取公开仓元数据（可选 PAT）。
func (c *PublicClient) GetRepository(ctx context.Context, owner, repo string) (RepositoryMeta, int, error) {
	return c.appClient().GetRepository(ctx, c.effectivePAT(), owner, repo)
}

// MaxPRDiffBytes PR Diff 读取上限（50KB），防止大 PR 耗尽内存或超出 LLM 上下文。
const MaxPRDiffBytes = 50 * 1024

// GetPRDiff 拉取 PR 的 diff 文本。
func (c *AppClient) GetPRDiff(ctx context.Context, token, owner, repo string, prNumber int) (string, error) {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, prNumber)
	full := path
	if strings.HasPrefix(path, "/") {
		full = c.baseURL() + path
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", githubClientUA())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/vnd.github.v3.diff")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	// 统一按 MaxPRDiffBytes+1 读取：正常 diff 足够；错误响应体（含速率限制说明）也远小于此，
	// 避免为判断错误类型而读满大响应。
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxPRDiffBytes+1))
	if readErr != nil {
		return "", readErr
	}
	if ok, rle := parseRateLimitError(resp, body); ok {
		return "", rle
	}
	if resp.StatusCode >= 300 {
		return "", statusError(resp.StatusCode, body)
	}

	if len(body) > MaxPRDiffBytes {
		body = body[:MaxPRDiffBytes]
	}
	return string(body), nil
}

// CreateIssueComment 为指定 Issue 或 PR 创建评论。
func (c *AppClient) CreateIssueComment(ctx context.Context, token, owner, repo string, number int, body string) error {
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, number)
	full := path
	if strings.HasPrefix(path, "/") {
		full = c.baseURL() + path
	}
	payload := map[string]string{"body": body}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, full, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", githubClientUA())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if ok, rle := parseRateLimitError(resp, b); ok {
			return rle
		}
		return statusError(resp.StatusCode, b)
	}
	return nil
}

// CreatePullRequestReview 向 GitHub PR 提交核验结论（如 "APPROVE" 或 "COMMENT"）。
func (c *AppClient) CreatePullRequestReview(ctx context.Context, token, owner, repo string, prNumber int, event, body string) error {
	normEvent := strings.ToUpper(strings.TrimSpace(event))
	if normEvent != "APPROVE" && normEvent != "COMMENT" && normEvent != "REQUEST_CHANGES" {
		return fmt.Errorf("invalid review event: %s", event)
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", url.PathEscape(owner), url.PathEscape(repo), prNumber)
	full := path
	if strings.HasPrefix(path, "/") {
		full = c.baseURL() + path
	}
	payload := map[string]string{
		"event": normEvent,
	}
	if body != "" {
		payload["body"] = body
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, full, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", githubClientUA())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if ok, rle := parseRateLimitError(resp, b); ok {
			return rle
		}
		return statusError(resp.StatusCode, b)
	}
	return nil
}

// CloseIssue 关闭指定的 Issue，支持传递可选的关闭原因（如 "not_planned" 或 "completed"）。
func (c *AppClient) CloseIssue(ctx context.Context, token, owner, repo string, number int, reason string) error {
	path := fmt.Sprintf("/repos/%s/%s/issues/%d", owner, repo, number)
	full := path
	if strings.HasPrefix(path, "/") {
		full = c.baseURL() + path
	}
	payload := map[string]string{
		"state": "closed",
	}
	if reason != "" {
		payload["state_reason"] = reason
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, full, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", githubClientUA())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if ok, rle := parseRateLimitError(resp, b); ok {
			return rle
		}
		return statusError(resp.StatusCode, b)
	}
	return nil
}

// DownloadWorkflowJobLogs 下载指定 Workflow Job 的日志原始文本流。
// 遵循 GitHub API 重定向规范：当发生跨主机重定向（302 重定向至 S3 / Azure 签名地址）时，
// 必须剥离 Authorization 请求头，避免对象存储因冲突鉴权机制而拒绝请求。
// 调用方需负责关闭返回的 ReadCloser。
func (c *AppClient) DownloadWorkflowJobLogs(ctx context.Context, token, owner, repo string, jobID int64) (io.ReadCloser, error) {
	path := fmt.Sprintf("/repos/%s/%s/actions/jobs/%d/logs", url.PathEscape(owner), url.PathEscape(repo), jobID)
	full := path
	if strings.HasPrefix(path, "/") {
		full = c.baseURL() + path
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", githubClientUA())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	baseClient := c.httpClient()
	client := *baseClient
	origCheckRedirect := baseClient.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 && req.URL.Host != via[0].URL.Host {
			req.Header.Del("Authorization")
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if ok, rle := parseRateLimitError(resp, b); ok {
			return nil, rle
		}
		return nil, statusError(resp.StatusCode, b)
	}

	return resp.Body, nil
}
