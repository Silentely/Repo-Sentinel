package forksync

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func recordDefaultPullRequests(ctx context.Context, data store.Store, task candidate, item store.ForkSyncRunItem) error {
	save := func(number int, url string, branches branchPair, observed time.Time) error {
		if number <= 0 {
			return nil
		}
		return data.ForkSyncBranchMappings().SavePullRequest(ctx, item.GitHubRepoID, store.ForkSyncPullRequest{
			Number: number, URL: url, InstallationID: task.install.InstallationID,
			SourceBranch: branches.Source, TargetBranch: branches.Target, Open: true, ObservedAt: observed.Truncate(time.Second),
		}, false)
	}
	previous := task.previous
	if previous.PRNumber > 0 && previous.InstallationID == task.install.InstallationID && (previous.Status == "pending_pr" || previous.Status == "conflict") {
		prs, err := data.ForkSyncBranchMappings().PullRequests(ctx, item.GitHubRepoID)
		if err != nil {
			return err
		}
		if _, tracked := prs[previous.PRNumber]; !tracked {
			if err := save(previous.PRNumber, previous.PRURL, branchPair{Source: previous.ParentDefaultBranch, Target: previous.DefaultBranch}, previous.UpdatedAt); err != nil {
				return err
			}
		}
	}
	observed := item.UpdatedAt
	if len(item.AttemptHistory) > 0 {
		observed = item.AttemptHistory[len(item.AttemptHistory)-1].StartedAt
	}
	return save(item.PRNumber, item.PRURL, branchPair{Source: item.SourceBranch, Target: item.TargetBranch}, observed)
}

// Reconcile a known open PR when GitHub allows the existing read token to
// inspect it. Missing permissions or a failed read leave the last observation intact.
func (s *Service) reconcileTrackedPullRequests(ctx context.Context, task candidate, branches branchPair, item store.ForkSyncRunItem) error {
	mappings := s.Store.ForkSyncBranchMappings()
	prs, err := mappings.PullRequests(ctx, item.GitHubRepoID)
	if err != nil {
		return err
	}
	for _, pr := range prs {
		if !pr.Open || pr.Number == item.PRNumber || pr.MappingID != task.mapping.ID ||
			pr.SourceBranch != branches.Source || pr.TargetBranch != branches.Target {
			continue
		}
		if err := checkRepositoryObservation(ctx, s.Store, task); err != nil {
			return err
		}
		if err := checkRepositoryPolicy(ctx, s.Store.Settings(), item.GitHubRepoID); err != nil {
			return err
		}
		if pr.InstallationID != task.install.InstallationID {
			if task.mapping.ID == "" {
				continue
			}
			var matched bool
			pr, matched, err = mappings.RebindTrackedPullRequest(ctx, task.mapping, pr.Number)
			if err != nil {
				return err
			}
			if !matched {
				continue
			}
		}
		observed := time.Now().UTC().Truncate(time.Second)
		live, err := s.GitHub.GetForkSyncPullRequest(ctx, task.token, item.Repository, pr.Number)
		if err != nil {
			return err
		}
		if live.Number == pr.Number && live.State == "closed" {
			pr.Open, pr.ObservedAt = false, observed
			if err := mappings.SavePullRequest(ctx, item.GitHubRepoID, pr, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// ObservePullRequestLifecycle tracks verified sync PRs and records early closes
// so they survive a delayed API result. The caller
// processes a verified GitHub webhook even when ordinary monitoring is disabled.
func ObservePullRequestLifecycle(ctx context.Context, data store.Store, body []byte, receivedAt time.Time) error {
	var event syncPRWebhook
	if json.Unmarshal(body, &event) != nil || (event.Action != "closed" && event.Action != "reopened" && event.Action != "opened") ||
		event.Repository.ID <= 0 || event.Installation.ID <= 0 || event.PullRequest.Number <= 0 {
		return nil
	}
	observed := event.PullRequest.UpdatedAt
	if observed.IsZero() {
		observed = receivedAt
	}
	return data.WithTx(ctx, func(tx store.Store) error {
		state, err := tx.ForkSyncStates().Get(ctx, event.Repository.ID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && state.InstallationID != event.Installation.ID) {
			return nil
		}
		if err != nil {
			return err
		}
		mappings := tx.ForkSyncBranchMappings()
		prs, err := mappings.PullRequests(ctx, state.GitHubRepoID)
		if err != nil {
			return err
		}
		number := event.PullRequest.Number
		change := store.ForkSyncPullRequest{Number: number, InstallationID: event.Installation.ID, Open: event.Action != "closed", ObservedAt: observed}
		if current, known := prs[number]; known && current.InstallationID == event.Installation.ID {
			if event.Action != "opened" {
				return mappings.SavePullRequest(ctx, state.GitHubRepoID, change, true)
			}
			if current.URL != "" {
				return nil
			}
		}
		if event.Action == "opened" && !matchesSyncPRIntent(ctx, tx.Settings(), event, true) {
			return nil
		}
		// An upgraded installation may still have the PR in a legacy snapshot.
		rows, err := mappings.List(ctx, state.GitHubRepoID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.InstallationID == state.InstallationID && row.LastResult != nil && row.LastResult.PRNumber == number {
				change.MappingID, change.SourceBranch, change.TargetBranch = row.ID, row.SourceBranch, row.TargetBranch
				change.URL = row.LastResult.PRURL
				return mappings.SavePullRequest(ctx, state.GitHubRepoID, change, false)
			}
		}
		if len(rows) == 0 && state.PRNumber == number {
			change.SourceBranch, change.TargetBranch, change.URL = state.ParentDefaultBranch, state.DefaultBranch, state.PRURL
			return mappings.SavePullRequest(ctx, state.GitHubRepoID, change, false)
		}
		if strings.HasPrefix(event.PullRequest.URL, "https://github.com/") &&
			(event.Action == "opened" || matchesSyncPRIntent(ctx, tx.Settings(), event, false)) {
			change.SourceBranch, change.TargetBranch = event.PullRequest.Head.Ref, event.PullRequest.Base.Ref
			change.URL = event.PullRequest.URL
			for _, row := range rows {
				if row.InstallationID == state.InstallationID && row.SourceBranch == change.SourceBranch && row.TargetBranch == change.TargetBranch {
					change.MappingID = row.ID
					break
				}
			}
			return mappings.SavePullRequest(ctx, state.GitHubRepoID, change, false)
		}
		if event.Action == "closed" {
			return mappings.SavePullRequest(ctx, state.GitHubRepoID, change, true)
		}
		return nil
	})
}
