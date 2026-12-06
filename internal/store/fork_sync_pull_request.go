package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncbranchmapping"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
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
	current, exists := prs[pr.Number]
	// PR numbers and lifecycle observations belong to the repository across installations.
	if exists && (pr.ObservedAt.Before(current.ObservedAt) ||
		(!current.Open && pr.Open && pr.ObservedAt.Equal(current.ObservedAt) && !lifecycleOnly)) {
		pr.Open, pr.ObservedAt = current.Open, current.ObservedAt
	}
	if exists && current.InstallationID == pr.InstallationID {
		if current.Orphaned && pr.SourceBranch == current.SourceBranch && pr.TargetBranch == current.TargetBranch {
			pr.Orphaned, pr.MappingID = true, ""
		}
		if lifecycleOnly {
			current.Open, current.ObservedAt = pr.Open, pr.ObservedAt
			pr = current
		}
	} else if lifecycleOnly && (exists || pr.Open) {
		return nil
	} else if exists {
		// A late result from a previous grant must preserve the PR already
		// tracked by the repository's current installation.
		state, err := s.store.ForkSyncStates().Get(ctx, repoID)
		if err != nil {
			return err
		}
		if state.InstallationID == current.InstallationID {
			return nil
		}
	}
	if prs == nil {
		prs = make(map[int]ForkSyncPullRequest)
	}
	prs[pr.Number] = pr
	return s.savePullRequests(ctx, repoID, prs)
}

func (s *forkSyncBranchMappingStore) savePullRequests(ctx context.Context, repoID int64, prs map[int]ForkSyncPullRequest) error {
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
			if !pullRequestMatchesMapping(pr, row) {
				continue
			}
			canRebind, err := s.canRebindMappingPullRequest(ctx, row, pr)
			if err != nil {
				return err
			}
			if canRebind {
				pr.InstallationID, pr.Orphaned = row.InstallationID, false
			}
			break
		}
		if pr.Orphaned {
			pr.MappingID = ""
		}
	}
	return s.SavePullRequest(ctx, repoID, pr, false)
}

func pullRequestMatchesMapping(pr ForkSyncPullRequest, mapping ForkSyncBranchMapping) bool {
	return mapping.ID != "" && pr.MappingID == mapping.ID &&
		pr.SourceBranch == mapping.SourceBranch && pr.TargetBranch == mapping.TargetBranch
}

// canRebindMappingPullRequest runs with the repository lock held and the
// current mapping already verified. A previous grant must belong to the same
// stable GitHub account as the repository's current authorization.
func (s *forkSyncBranchMappingStore) canRebindMappingPullRequest(ctx context.Context, mapping ForkSyncBranchMapping, pr ForkSyncPullRequest) (bool, error) {
	if pr.InstallationID == mapping.InstallationID {
		return true, nil
	}
	state, err := s.store.ForkSyncStates().Get(ctx, mapping.GitHubRepoID)
	if err != nil || state.InstallationID != mapping.InstallationID || !state.Authorized {
		return false, err
	}
	active, err := s.store.Installations().GetByInstallationID(ctx, mapping.InstallationID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil || active.AccountID <= 0 || active.Suspended == "true" {
		return false, err
	}
	matched, err := s.store.client.GitHubInstallation.Query().Where(
		githubinstallation.InstallationIDEQ(pr.InstallationID), githubinstallation.RevokedEQ(true),
		githubinstallation.AccountIDEQ(active.AccountID),
	).Exist(ctx)
	return matched, mapStoreError(err)
}

// RebindTrackedPullRequest restores an existing PR's association before lifecycle
// reconciliation, preserving the last observation and any concurrent close.
func (s *forkSyncBranchMappingStore) RebindTrackedPullRequest(ctx context.Context, mapping ForkSyncBranchMapping, number int) (ForkSyncPullRequest, bool, error) {
	if !s.store.inTx {
		var pr ForkSyncPullRequest
		var ok bool
		err := s.store.WithTx(ctx, func(tx Store) error {
			var err error
			pr, ok, err = tx.ForkSyncBranchMappings().RebindTrackedPullRequest(ctx, mapping, number)
			return err
		})
		return pr, ok, err
	}
	repoID := mapping.GitHubRepoID
	if err := s.lockRepository(ctx, repoID); err != nil {
		return ForkSyncPullRequest{}, false, err
	}
	prs, err := s.PullRequests(ctx, repoID)
	if err != nil {
		return ForkSyncPullRequest{}, false, err
	}
	pr, ok := prs[number]
	if !ok || !pr.Open || pr.Orphaned || !pullRequestMatchesMapping(pr, mapping) {
		return ForkSyncPullRequest{}, false, nil
	}
	current, err := s.store.client.ForkSyncBranchMapping.Query().Where(
		forksyncbranchmapping.IDEQ(mapping.ID), forksyncbranchmapping.GithubRepoIDEQ(repoID),
		forksyncbranchmapping.InstallationIDEQ(mapping.InstallationID), forksyncbranchmapping.ConfigVersionEQ(mapping.ConfigVersion),
		forksyncbranchmapping.SourceBranchEQ(pr.SourceBranch), forksyncbranchmapping.TargetBranchEQ(pr.TargetBranch),
		forksyncbranchmapping.EnabledEQ(true),
	).Exist(ctx)
	if err != nil || !current {
		return ForkSyncPullRequest{}, false, mapStoreError(err)
	}
	canRebind, err := s.canRebindMappingPullRequest(ctx, mapping, pr)
	if err != nil || !canRebind {
		return ForkSyncPullRequest{}, false, err
	}
	if pr.InstallationID != mapping.InstallationID {
		pr.InstallationID = mapping.InstallationID
		prs[number] = pr
		if err := s.savePullRequests(ctx, repoID, prs); err != nil {
			return ForkSyncPullRequest{}, false, err
		}
	}
	return pr, true, nil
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
