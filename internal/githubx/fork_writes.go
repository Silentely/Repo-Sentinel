package githubx

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const forkSyncPageSize = 100

func validForkBranch(branch string) bool {
	if branch == "" || branch == "@" || strings.HasPrefix(branch, "-") ||
		strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") ||
		strings.Contains(branch, "@{") || strings.ContainsAny(branch, " ~^:?*[\\") {
		return false
	}
	for _, character := range branch {
		if character < 32 || character == 127 {
			return false
		}
	}
	for _, component := range strings.Split(branch, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

func ValidForkBranch(branch string) bool {
	return len(branch) <= 255 && validForkBranch(branch)
}

// UpdateBranchFastForward moves an existing branch using GitHub's non-forced
// ref update. GitHub checks fast-forward ancestry against the current ref at
// write time. The endpoint does not accept an expected old SHA.
func (c *AppClient) UpdateBranchFastForward(ctx context.Context, token, repository, branch, sha string) error {
	if token == "" || !validRepositoryFullName(repository) || !validForkBranch(branch) || !commitSHA.MatchString(sha) {
		return errors.New("invalid GitHub fast-forward request")
	}
	input := struct {
		SHA   string `json:"sha"`
		Force bool   `json:"force"`
	}{SHA: sha, Force: false}
	path := "/repos/" + repository + "/git/refs/heads/" + url.PathEscape(branch)
	var updated struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	_, _, _, err := c.doJSONWithBody(ctx, http.MethodPatch, path, token, "", input, &updated)
	if err == nil && updated.Object.SHA != sha {
		return errors.New("GitHub did not confirm the requested branch SHA")
	}
	return err
}

// MergeUpstreamResult captures GitHub's response from POST /repos/{owner}/{repo}/merge-upstream.
type MergeUpstreamResult struct {
	Message    string `json:"message"`
	MergeType  string `json:"merge_type"`
	BaseBranch string `json:"base_branch"`
}

// MergeUpstream syncs a fork branch with the same-named upstream branch using
// GitHub's official merge-upstream endpoint (equivalent to the "Sync fork" UI action).
// It performs a fast-forward when possible or creates a clean merge commit when
// the fork has diverged without conflicts. Conflicts return HTTP 409.
func (c *AppClient) MergeUpstream(ctx context.Context, token, repository, branch string) (MergeUpstreamResult, error) {
	if token == "" || !validRepositoryFullName(repository) || !validForkBranch(branch) {
		return MergeUpstreamResult{}, errors.New("invalid GitHub merge-upstream request")
	}
	input := struct {
		Branch string `json:"branch"`
	}{Branch: branch}
	path := "/repos/" + repository + "/merge-upstream"
	var result MergeUpstreamResult
	_, _, _, err := c.doJSONWithBody(ctx, http.MethodPost, path, token, "", input, &result)
	return result, err
}

type BranchRule struct {
	Type string `json:"type"`
}

// GetEffectiveBranchRules reports active repository and organization rules
// for a branch, including rules the installation may be allowed to bypass.
func (c *AppClient) GetEffectiveBranchRules(ctx context.Context, token, repository, branch string) ([]BranchRule, error) {
	if !validRepositoryFullName(repository) || !validForkBranch(branch) {
		return nil, errors.New("invalid GitHub branch rules request")
	}
	path := "/repos/" + repository + "/rules/branches/" + url.PathEscape(branch)
	query := url.Values{"per_page": {strconv.Itoa(forkSyncPageSize)}}
	var rules []BranchRule
	for page := 1; page <= 100; page++ {
		query.Set("page", strconv.Itoa(page))
		var items []BranchRule
		_, link, err := c.DoJSONPage(ctx, http.MethodGet, path+"?"+query.Encode(), token, &items)
		if err != nil {
			return nil, err
		}
		rules = append(rules, items...)
		if len(items) < forkSyncPageSize && !strings.Contains(link, `rel="next"`) {
			return rules, nil
		}
	}
	return nil, errors.New("GitHub branch rules exceeded pagination limit")
}

type ForkSyncPullRequestInput struct {
	Repository       string
	Base             string
	ParentRepository string
	Head             string
	Title            string
	Body             string
}

type ForkSyncPullRequestRef struct {
	Ref        string             `json:"ref"`
	SHA        string             `json:"sha"`
	Repository RepositoryIdentity `json:"repo"`
}

type ForkSyncPullRequest struct {
	Number    int                    `json:"number"`
	URL       string                 `json:"html_url"`
	State     string                 `json:"state"`
	Body      string                 `json:"body"`
	Title     string                 `json:"title"`
	Mergeable *bool                  `json:"mergeable"`
	Base      ForkSyncPullRequestRef `json:"base"`
	Head      ForkSyncPullRequestRef `json:"head"`
	Author    string                 `json:"-"`
	AppID     int64                  `json:"-"`
}

type forkSyncPullRequestResponse struct {
	ForkSyncPullRequest
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	App struct {
		ID int64 `json:"id"`
	} `json:"performed_via_github_app"`
}

func (p forkSyncPullRequestResponse) result() ForkSyncPullRequest {
	result := p.ForkSyncPullRequest
	result.Author = p.User.Login
	result.AppID = p.App.ID
	return result
}

func (p ForkSyncPullRequestInput) valid() bool {
	return validRepositoryFullName(p.Repository) && validRepositoryFullName(p.ParentRepository) &&
		!strings.EqualFold(p.Repository, p.ParentRepository) && validForkBranch(p.Base) && validForkBranch(p.Head)
}

// ListForkSyncPullRequests finds open PRs between the requested branches.
// Callers must verify repository IDs and ownership before reusing a PR.
func (c *AppClient) ListForkSyncPullRequests(ctx context.Context, token string, input ForkSyncPullRequestInput) ([]ForkSyncPullRequest, error) {
	if !input.valid() {
		return nil, errors.New("invalid GitHub pull request branches")
	}
	parentOwner, _, _ := strings.Cut(input.ParentRepository, "/")
	query := url.Values{
		"base": {input.Base}, "head": {parentOwner + ":" + input.Head},
		"state": {"open"}, "per_page": {strconv.Itoa(forkSyncPageSize)},
	}
	path := "/repos/" + input.Repository + "/pulls"
	var pulls []ForkSyncPullRequest
	for page := 1; page <= 100; page++ {
		query.Set("page", strconv.Itoa(page))
		var items []forkSyncPullRequestResponse
		_, link, err := c.DoJSONPage(ctx, http.MethodGet, path+"?"+query.Encode(), token, &items)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			pulls = append(pulls, item.result())
		}
		if !strings.Contains(link, `rel="next"`) {
			return pulls, nil
		}
	}
	return nil, errors.New("GitHub pull request search exceeded pagination limit")
}

// CreateForkSyncPullRequest opens a cross-fork PR in the installation's fork.
// It writes no branch refs and does not grant the base maintainer edit access.
func (c *AppClient) CreateForkSyncPullRequest(ctx context.Context, token string, input ForkSyncPullRequestInput) (ForkSyncPullRequest, error) {
	if token == "" || !input.valid() || strings.TrimSpace(input.Title) == "" {
		return ForkSyncPullRequest{}, errors.New("invalid GitHub pull request creation")
	}
	parentOwner, parentRepo, _ := strings.Cut(input.ParentRepository, "/")
	forkOwner, _, _ := strings.Cut(input.Repository, "/")
	payload := struct {
		Base                string `json:"base"`
		Head                string `json:"head"`
		HeadRepo            string `json:"head_repo,omitempty"`
		Title               string `json:"title"`
		Body                string `json:"body"`
		MaintainerCanModify bool   `json:"maintainer_can_modify"`
	}{
		Base: input.Base, Head: parentOwner + ":" + input.Head, Title: input.Title, Body: input.Body,
	}
	if strings.EqualFold(forkOwner, parentOwner) {
		payload.HeadRepo = parentRepo
	}
	var response forkSyncPullRequestResponse
	path := "/repos/" + input.Repository + "/pulls"
	_, _, _, err := c.doJSONWithBody(ctx, http.MethodPost, path, token, "", payload, &response)
	if err != nil {
		return ForkSyncPullRequest{}, err
	}
	if response.Number <= 0 {
		return ForkSyncPullRequest{}, errors.New("GitHub pull request response lacks a valid number")
	}
	return response.result(), nil
}

// GetForkSyncPullRequest fetches details GitHub omits on the list endpoint.
// Mergeable is nil while GitHub is still computing mergeability.
func (c *AppClient) GetForkSyncPullRequest(ctx context.Context, token, repository string, number int) (ForkSyncPullRequest, error) {
	if !validRepositoryFullName(repository) || number <= 0 {
		return ForkSyncPullRequest{}, errors.New("invalid GitHub pull request location")
	}
	var response forkSyncPullRequestResponse
	path := "/repos/" + repository + "/pulls/" + strconv.Itoa(number)
	if _, err := c.DoJSON(ctx, http.MethodGet, path, token, &response); err != nil {
		return ForkSyncPullRequest{}, err
	}
	if response.Number != number {
		return ForkSyncPullRequest{}, errors.New("GitHub pull request response has unexpected number")
	}
	return response.result(), nil
}

func (c *AppClient) UpdateForkSyncPullRequest(ctx context.Context, token, repository string, number int, title, body string) error {
	if token == "" || !validRepositoryFullName(repository) || number <= 0 || strings.TrimSpace(title) == "" {
		return errors.New("invalid GitHub pull request update")
	}
	payload := struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{Title: title, Body: body}
	path := "/repos/" + repository + "/pulls/" + strconv.Itoa(number)
	_, _, _, err := c.doJSONWithBody(ctx, http.MethodPatch, path, token, "", payload, nil)
	return err
}
