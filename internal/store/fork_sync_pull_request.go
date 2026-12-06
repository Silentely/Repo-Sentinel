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
	Orphaned       bool      `json:"orphaned,omitempty"`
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

// SavePullRequest merges observations under the repository lock. A close can
// arrive before attribution, in which case it records only the lifecycle state.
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
	if current, exists := prs[pr.Number]; exists && current.InstallationID == pr.InstallationID {
		if pr.ObservedAt.Before(current.ObservedAt) ||
			(!current.Open && pr.Open && pr.ObservedAt.Equal(current.ObservedAt) && !lifecycleOnly) {
			pr.Open, pr.ObservedAt = current.Open, current.ObservedAt
		}
		if current.Orphaned && pr.SourceBranch == current.SourceBranch && pr.TargetBranch == current.TargetBranch {
			pr.Orphaned, pr.MappingID = true, ""
		}
		if lifecycleOnly {
			current.Open, current.ObservedAt = pr.Open, pr.ObservedAt
			pr = current
		}
	} else if lifecycleOnly && (exists || pr.Open) {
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

// SaveConfirmedPullRequest records the GitHub result independently of a
// snapshot or mapping revision, retaining the original branch pair.
func (s *forkSyncBranchMappingStore) SaveConfirmedPullRequest(ctx context.Context, repoID int64, pr ForkSyncPullRequest) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().SaveConfirmedPullRequest(ctx, repoID, pr)
		})
	}
	if err := s.lockRepository(ctx, repoID); err != nil {
		return err
	}
	if pr.MappingID != "" {
		rows, err := s.List(ctx, repoID)
		if err != nil {
			return err
		}
		pr.Orphaned = true
		for _, row := range rows {
			if row.ID == pr.MappingID && row.InstallationID == pr.InstallationID &&
				row.SourceBranch == pr.SourceBranch && row.TargetBranch == pr.TargetBranch {
				pr.Orphaned = false
				break
			}
		}
		if pr.Orphaned {
			pr.MappingID = ""
		}
	}
	return s.SavePullRequest(ctx, repoID, pr, false)
}

func (s *forkSyncBranchMappingStore) recordMappingPullRequest(ctx context.Context, mapping ForkSyncBranchMapping, item ForkSyncRunItem) error {
	if item.PRNumber <= 0 {
		return nil
	}
	observed := item.UpdatedAt
	if len(item.AttemptHistory) > 0 {
		observed = item.AttemptHistory[len(item.AttemptHistory)-1].StartedAt
	}
	return s.SaveConfirmedPullRequest(ctx, mapping.GitHubRepoID, ForkSyncPullRequest{
		Number: item.PRNumber, URL: item.PRURL, InstallationID: mapping.InstallationID, MappingID: mapping.ID,
		SourceBranch: mapping.SourceBranch, TargetBranch: mapping.TargetBranch, Open: true, ObservedAt: observed.Truncate(time.Second),
	})
}
