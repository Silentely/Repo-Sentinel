package forksync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

type Outcome struct {
	Inspection
	Result     string
	AfterSHA   string
	PRNumber   int
	PRURL      string
	PRCreated  bool
	Permission string
}

type writeAccess func(context.Context, string) (string, error)
type prIntentRecorder func(context.Context, githubx.ForkDetails, Inspection) (string, error)
type prRefresher func(context.Context, githubx.ForkSyncPullRequest, githubx.ForkSyncPullRequestInput, Inspection) error

// execute inspects before considering any mutation. write access must recheck
// live configuration, cancellation, repository scope and installation grants.
func execute(ctx context.Context, client *githubx.AppClient, readToken string, fork githubx.ForkDetails, branches branchPair, strategy Strategy, mode string, authorize writeAccess, beforeWrite func(context.Context) error, recordIntent prIntentRecorder, refreshPR prRefresher) (Outcome, error) {
	if fork.Archived || fork.Disabled || strategy == Disabled {
		return Outcome{Result: "skipped"}, nil
	}
	inspection, err := inspectBranches(ctx, client, readToken, fork, branches)
	out := Outcome{Inspection: inspection, Result: string(inspection.Status), AfterSHA: inspection.ForkSHA}
	if err != nil {
		return out, err
	}
	if inspection.Behind == 0 || strategy == Monitor || mode == "check" {
		return out, nil
	}

	directFastForward := strategy == Direct && inspection.Status == Behind && inspection.ProtectionKnown && !inspection.Protected
	directMergeUpstream := strategy == Direct && inspection.Status == Diverged && branches.Source == branches.Target && inspection.ProtectionKnown && !inspection.Protected
	direct := directFastForward || directMergeUpstream
	if direct {
		rules, err := client.GetEffectiveBranchRules(ctx, readToken, fork.FullName, branches.Target)
		var limit *githubx.RateLimitError
		if errors.As(err, &limit) || ctx.Err() != nil {
			return out, err
		}
		if err != nil || len(rules) != 0 {
			direct, directFastForward, directMergeUpstream = false, false, false
		}
	}
	if mode == "dry_run" {
		out.Result = "would_open_pr"
		if directFastForward {
			out.Result = "would_fast_forward"
		} else if directMergeUpstream {
			out.Result = "would_merge_upstream"
		}
		return out, nil
	}
	if mode != "sync" || !strategy.Valid() || authorize == nil || beforeWrite == nil {
		return out, errors.New("invalid Fork Sync execution mode")
	}

	if direct {
		permission := "contents"
		if inspection.WorkflowChanged {
			permission = "workflows"
		}
		token, err := authorize(ctx, permission)
		if err != nil {
			return out, err
		}
		if token == "" {
			out.Permission = permission + "_write_required"
		} else {
			if err := verifyHeads(ctx, client, readToken, fork, branches, inspection); err != nil {
				return out, err
			}
			rules, err := client.GetEffectiveBranchRules(ctx, readToken, fork.FullName, branches.Target)
			if err != nil {
				return out, err
			}
			if len(rules) != 0 {
				return openSyncPR(ctx, client, readToken, fork, branches, out, authorize, beforeWrite, recordIntent, refreshPR)
			}
			if err := beforeWrite(ctx); err != nil {
				return out, err
			}
			if directMergeUpstream {
				_, err = client.MergeUpstream(ctx, token, fork.FullName, branches.Target)
				if err == nil {
					afterSHA := inspection.ParentSHA
					if head, headErr := client.GetBranchHead(ctx, readToken, fork.FullName, branches.Target); headErr == nil && head.Commit.SHA != "" {
						afterSHA = head.Commit.SHA
					}
					out.Result, out.AfterSHA = "synced", afterSHA
					return out, nil
				}
			} else {
				err = client.UpdateBranchFastForward(ctx, token, fork.FullName, branches.Target, inspection.ParentSHA)
				if err == nil {
					out.Result, out.AfterSHA = "synced", inspection.ParentSHA
					return out, nil
				}
			}
			var status *githubx.HTTPStatusError
			if !errors.As(err, &status) || (status.StatusCode != http.StatusConflict && status.StatusCode != http.StatusUnprocessableEntity && status.StatusCode != http.StatusForbidden) {
				if directMergeUpstream {
					return out, fmt.Errorf("merge upstream branch: %w", err)
				}
				return out, fmt.Errorf("update fork ref: %w", err)
			}
		}
	}
	return openSyncPR(ctx, client, readToken, fork, branches, out, authorize, beforeWrite, recordIntent, refreshPR)
}

func verifyHeads(ctx context.Context, client *githubx.AppClient, token string, fork githubx.ForkDetails, branches branchPair, expected Inspection) error {
	target, err := client.GetBranchHead(ctx, token, fork.FullName, branches.Target)
	if err != nil {
		return &branchReadError{branch: branches.Target, cause: err}
	}
	upstream, err := client.GetBranchHead(ctx, token, fork.Parent.FullName, branches.Source)
	if err != nil {
		return &branchReadError{branch: branches.Source, source: true, cause: err}
	}
	if target.Commit.SHA != expected.ForkSHA || upstream.Commit.SHA != expected.ParentSHA {
		return errHeadsChanged
	}
	if (target.Protected != nil) != expected.ProtectionKnown ||
		(target.Protected != nil && *target.Protected != expected.Protected) {
		return errHeadsChanged
	}
	return nil
}

var errHeadsChanged = errors.New("fork or upstream changed during inspection")

func syncPRBody(in githubx.ForkSyncPullRequestInput, baseSHA, headSHA string) string {
	return fmt.Sprintf("RepoSentinel upstream synchronization.\n\nSource: `%s:%s` at `%s`\n\nTarget: `%s:%s` at `%s`",
		in.ParentRepository, in.Head, headSHA, in.Repository, in.Base, baseSHA)
}

const pullRequestsReadRequired = "pull_requests_read_required"

func openSyncPR(ctx context.Context, client *githubx.AppClient, readToken string, fork githubx.ForkDetails, branches branchPair, out Outcome, authorize writeAccess, beforeWrite func(context.Context) error, recordIntent prIntentRecorder, refreshPR prRefresher) (Outcome, error) {
	in := githubx.ForkSyncPullRequestInput{
		Repository: fork.FullName, Base: branches.Target,
		ParentRepository: fork.Parent.FullName, Head: branches.Source,
		Title: "Sync upstream " + fork.Parent.FullName,
	}
	in.Body = syncPRBody(in, out.ForkSHA, out.ParentSHA)
	find := func() (githubx.ForkSyncPullRequest, error) {
		items, err := client.ListForkSyncPullRequests(ctx, readToken, in)
		if err != nil {
			return githubx.ForkSyncPullRequest{}, err
		}
		for _, pr := range items {
			if pr.Number > 0 && pr.State == "open" && pr.Base.Repository.ID == fork.ID &&
				pr.Head.Repository.ID == fork.Parent.ID && pr.Base.Ref == in.Base &&
				pr.Head.Ref == in.Head {
				return pr, nil
			}
		}
		return githubx.ForkSyncPullRequest{}, nil
	}
	pr, err := find()
	if err != nil {
		var status *githubx.HTTPStatusError
		if errors.As(err, &status) && (status.StatusCode == http.StatusForbidden || status.StatusCode == http.StatusNotFound) {
			// The relationship is unknown. Creating a PR without a successful lookup risks duplicates.
			out.Permission = pullRequestsReadRequired
			return out, nil
		}
		return out, err
	}
	if pr.Number == 0 {
		token, err := authorize(ctx, "pull_requests")
		if err != nil {
			return out, err
		}
		if token == "" {
			out.Permission = "pull_requests_write_required"
			return out, nil
		}
		if err := verifyHeads(ctx, client, readToken, fork, branches, out.Inspection); err != nil {
			return out, err
		}
		if recordIntent == nil {
			return out, errors.New("Fork Sync PR attribution unavailable")
		}
		marker, err := recordIntent(ctx, fork, out.Inspection)
		if err != nil {
			return out, err
		}
		createInput := in
		createInput.Body += "\n\n" + marker
		if err := beforeWrite(ctx); err != nil {
			return out, err
		}
		pr, err = client.CreateForkSyncPullRequest(ctx, token, createInput)
		if err != nil {
			// Reconcile a possible duplicate or lost response with a read. A
			// failed verification never triggers another create in this attempt.
			pr, _ = find()
			if pr.Number == 0 {
				return out, fmt.Errorf("create sync pull request: %w", err)
			}
		} else {
			out.PRCreated = true
		}
	}
	if pr.Number <= 0 || !strings.HasPrefix(pr.URL, "https://github.com/") {
		return out, errors.New("invalid GitHub pull request response")
	}
	out.Result, out.PRNumber, out.PRURL = "pending_pr", pr.Number, pr.URL
	if !out.PRCreated && refreshPR != nil {
		if err := refreshPR(ctx, pr, in, out.Inspection); err != nil {
			return out, err
		}
	}
	if pr.Mergeable == nil {
		if details, err := client.GetForkSyncPullRequest(ctx, readToken, in.Repository, pr.Number); err == nil {
			pr.Mergeable = details.Mergeable
		}
	}
	if pr.Mergeable != nil && !*pr.Mergeable {
		out.Result = "conflict"
	}
	return out, nil
}
