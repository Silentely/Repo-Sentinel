package githubx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var (
	repositoryFullName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)
	commitSHA          = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

func validRepositoryFullName(name string) bool {
	return repositoryFullName.MatchString(name) && !strings.HasSuffix(name, "/.") && !strings.HasSuffix(name, "/..")
}

type RepositoryIdentity struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

type ForkDetails struct {
	RepositoryIdentity
	Fork       bool                `json:"fork"`
	Archived   bool                `json:"archived"`
	Disabled   bool                `json:"disabled"`
	Visibility string              `json:"visibility"`
	Parent     *RepositoryIdentity `json:"parent"`
	Source     *RepositoryIdentity `json:"source"`
}

// GetForkDetails reads the canonical metadata for a repository from its installation inventory name.
func (c *AppClient) GetForkDetails(ctx context.Context, token, name string) (ForkDetails, error) {
	if !validRepositoryFullName(name) {
		return ForkDetails{}, errors.New("invalid GitHub repository name")
	}
	var details ForkDetails
	_, err := c.DoJSON(ctx, http.MethodGet, fmt.Sprintf("/repos/%s", name), token, &details)
	return details, err
}

type BranchHead struct {
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
	Protected *bool `json:"protected"`
}

// GetBranchHead resolves a named branch to a commit without treating the branch
// name as an API path or query.
func (c *AppClient) GetBranchHead(ctx context.Context, token, repository, branch string) (BranchHead, error) {
	if !validRepositoryFullName(repository) || !validForkBranch(branch) {
		return BranchHead{}, errors.New("invalid GitHub branch location")
	}
	var head BranchHead
	_, err := c.DoJSON(ctx, http.MethodGet, "/repos/"+repository+"/branches/"+url.PathEscape(branch), token, &head)
	if err == nil && !commitSHA.MatchString(head.Commit.SHA) {
		err = errors.New("GitHub branch response lacks a valid commit SHA")
	}
	return head, err
}

type CommitComparison struct {
	Status string `json:"status"`
	Ahead  int    `json:"ahead_by"`
	Behind int    `json:"behind_by"`
	Files  []struct {
		Filename         string `json:"filename"`
		PreviousFilename string `json:"previous_filename"`
	} `json:"files"`
}

// CompareForkCommits compares fixed commits in a single fork network.
// Ahead and Behind describe the parent commit relative to the fork commit.
func (c *AppClient) CompareForkCommits(ctx context.Context, token, fork, forkSHA, parent, parentSHA string) (CommitComparison, error) {
	if !validRepositoryFullName(fork) || !validRepositoryFullName(parent) ||
		!commitSHA.MatchString(forkSHA) || !commitSHA.MatchString(parentSHA) {
		return CommitComparison{}, errors.New("invalid GitHub commit comparison")
	}
	parentOwner, _, _ := strings.Cut(parent, "/")
	path := "/repos/" + fork + "/compare/" + forkSHA + "..." + parentOwner + ":" + parentSHA
	var result CommitComparison
	_, err := c.DoJSON(ctx, http.MethodGet, path+"?per_page=1", token, &result)
	return result, err
}
