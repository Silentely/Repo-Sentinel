package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// ForkSyncPullRequest records PR lifecycle separately from the most recent
// inspection. A closed entry supersedes older observations and webhook replays.
type ForkSyncPullRequest struct {
	Number         int       `json:"number"`
	URL            string    `json:"url"`
	InstallationID int64     `json:"installation_id"`
	MappingID      string    `json:"mapping_id,omitempty"`
	SourceBranch   string    `json:"source_branch"`
	TargetBranch   string    `json:"target_branch"`
	Open           bool      `json:"open"`
	ObservedAt     time.Time `json:"observed_at"`
}

func forkSyncPullRequestsKey(repoID int64) string {
	return "fork_sync.pull_requests." + strconv.FormatInt(repoID, 10)
}

func (s *forkSyncBranchMappingStore) PullRequests(ctx context.Context, repoID int64) (map[int]ForkSyncPullRequest, error) {
	setting, err := s.store.Settings().Get(ctx, forkSyncPullRequestsKey(repoID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var prs map[int]ForkSyncPullRequest
	err = json.Unmarshal(setting.ValueJSON, &prs)
	return prs, err
}

// SavePullRequest merges observations under the same repository lock as mapping
// replacements. Lifecycle events may update known PRs without changing which
// mapping owns them.
func (s *forkSyncBranchMappingStore) SavePullRequest(ctx context.Context, repoID int64, pr ForkSyncPullRequest, lifecycleOnly bool) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().SavePullRequest(ctx, repoID, pr, lifecycleOnly)
		})
	}
	if err := s.lockRepository(ctx, repoID); err != nil {
		return err
	}
	prs, err := s.PullRequests(ctx, repoID)
	if err != nil {
		return err
	}
	if current, exists := prs[pr.Number]; exists {
		if (lifecycleOnly && current.InstallationID != pr.InstallationID) || pr.ObservedAt.Before(current.ObservedAt) ||
			(!lifecycleOnly && !current.Open && pr.Open && pr.ObservedAt.Equal(current.ObservedAt)) {
			return nil
		}
		if lifecycleOnly {
			current.Open, current.ObservedAt = pr.Open, pr.ObservedAt
			pr = current
		}
	} else if lifecycleOnly {
		return nil
	}
	if prs == nil {
		prs = make(map[int]ForkSyncPullRequest)
	}
	prs[pr.Number] = pr
	raw, err := json.Marshal(prs)
	if err != nil {
		return err
	}
	_, err = s.store.Settings().Upsert(ctx, SystemSetting{Key: forkSyncPullRequestsKey(repoID), ValueJSON: raw, UpdatedBy: "fork_sync"})
	return err
}

func (s *forkSyncBranchMappingStore) recordMappingPullRequest(ctx context.Context, mapping ForkSyncBranchMapping, item ForkSyncRunItem) error {
	if item.PRNumber <= 0 {
		return nil
	}
	observed := item.UpdatedAt
	if len(item.AttemptHistory) > 0 {
		observed = item.AttemptHistory[len(item.AttemptHistory)-1].StartedAt
	}
	return s.SavePullRequest(ctx, mapping.GitHubRepoID, ForkSyncPullRequest{
		Number: item.PRNumber, URL: item.PRURL, InstallationID: mapping.InstallationID, MappingID: mapping.ID,
		SourceBranch: mapping.SourceBranch, TargetBranch: mapping.TargetBranch, Open: true, ObservedAt: observed.Truncate(time.Second),
	}, false)
}
