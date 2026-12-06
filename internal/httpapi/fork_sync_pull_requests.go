package httpapi

import (
	"context"

	"github.com/Silentely/Repo-Sentinel/internal/forksync"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func forkSyncPullRequestView(ctx context.Context, data store.Store, state store.ForkSyncState, mappings []store.ForkSyncBranchMapping) (store.ForkSyncState, bool, error) {
	if !state.Authorized || state.Archived || state.Disabled {
		return forksync.AggregateBranchMappings(state, mappings), false, nil
	}
	prs, err := data.ForkSyncBranchMappings().PullRequests(ctx, state.GitHubRepoID)
	if err != nil {
		return state, false, err
	}
	var tracked *store.ForkSyncPullRequest
	for _, pr := range prs {
		if pr.Open && pr.URL != "" && pr.InstallationID == state.InstallationID && (tracked == nil || pr.Number > tracked.Number) {
			tracked = &pr
		}
	}
	findOpen := func(mappingID, source, target string, priorNumber int, priorURL, priorStatus string) *store.ForkSyncPullRequest {
		var newest *store.ForkSyncPullRequest
		for _, pr := range prs {
			if pr.Open && pr.URL != "" && pr.InstallationID == state.InstallationID && !pr.Orphaned && pr.MappingID == mappingID && pr.SourceBranch == source && pr.TargetBranch == target &&
				(newest == nil || pr.Number > newest.Number) {
				newest = &pr
			}
		}
		if _, observed := prs[priorNumber]; newest == nil && !observed && priorNumber > 0 && forkSyncPendingStatus(priorStatus) {
			// Existing installations may have only the legacy snapshot.
			newest = &store.ForkSyncPullRequest{Number: priorNumber, URL: priorURL, Open: true}
		}
		return newest
	}
	if len(mappings) == 0 {
		open := findOpen("", state.ParentDefaultBranch, state.DefaultBranch, state.PRNumber, state.PRURL, state.Status)
		if open != nil {
			state.PRNumber, state.PRURL = open.Number, open.URL
		} else {
			state.PRNumber, state.PRURL = 0, ""
			if forkSyncPendingStatus(state.Status) {
				state.Status = forkSyncComparisonStatus(state.Ahead, state.Behind)
			}
		}
		if open == nil && tracked != nil {
			state.PRNumber, state.PRURL = tracked.Number, tracked.URL
		}
		return state, open != nil || tracked != nil, nil
	}
	open := tracked
	for i := range mappings {
		row := &mappings[i]
		if row.InstallationID != state.InstallationID {
			continue
		}
		var last store.ForkSyncRunItem
		if row.LastResult != nil {
			last = *row.LastResult
		}
		row.OpenPR = findOpen(row.ID, row.SourceBranch, row.TargetBranch, last.PRNumber, last.PRURL, last.Status)
		if row.OpenPR != nil {
			if open == nil || row.OpenPR.Number > open.Number {
				open = row.OpenPR
			}
		} else if forkSyncPendingStatus(last.Status) {
			last.Status = forkSyncComparisonStatus(last.Ahead, last.Behind)
			last.PRNumber, last.PRURL = 0, ""
			row.LastResult = &last
		}
	}
	state = forksync.AggregateBranchMappings(state, mappings)
	if open != nil {
		state.PRNumber, state.PRURL = open.Number, open.URL
	}
	return state, open != nil, nil
}

func forkSyncPendingStatus(status string) bool {
	return status == "pending_pr" || status == "conflict"
}

func forkSyncComparisonStatus(ahead, behind int) string {
	switch {
	case ahead > 0 && behind > 0:
		return "diverged"
	case behind > 0:
		return "behind"
	case ahead > 0:
		return "ahead"
	default:
		return "already_current"
	}
}
