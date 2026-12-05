package store

import (
	"context"
	"errors"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workflowrun"
	"time"
)

type workflowRunStore struct {
	client     *entclient.Client
	readClient *entclient.Client
	// idsCache 由 storeImpl 共享（见 repoIDSets）；测试直构时可为 nil。
	idsCache *ttlValueCache[cachedRepoIDs]
}

func (s *workflowRunStore) effectiveReadClient() *entclient.Client {
	if s.readClient != nil {
		return s.readClient
	}
	return s.client
}

func (s *workflowRunStore) GetByRepoRunID(ctx context.Context, repoID string, runID int64) (WorkflowRun, error) {
	entity, err := s.client.WorkflowRun.Query().
		Where(workflowrun.RepositoryIDEQ(repoID), workflowrun.GithubRunIDEQ(runID)).
		Only(ctx)
	if err != nil {
		return WorkflowRun{}, mapStoreError(err)
	}
	return workflowRunFromEntity(entity), nil
}

func (s *workflowRunStore) UpsertIfNewer(ctx context.Context, in WorkflowRun) (WorkflowRun, bool, error) {
	now := time.Now().UTC()
	existing, err := s.GetByRepoRunID(ctx, in.RepositoryID, in.GitHubRunID)
	if err == nil {
		if in.RunAttempt < existing.RunAttempt {
			return existing, false, nil
		}
		if in.RunUpdatedAt.Before(existing.RunUpdatedAt) {
			return existing, false, nil
		}
		if in.RunUpdatedAt.Equal(existing.RunUpdatedAt) && in.StateHash == existing.StateHash {
			return existing, false, nil
		}
		prev := existing.Conclusion
		upd := s.client.WorkflowRun.UpdateOneID(existing.ID).
			SetGithubWorkflowID(in.GitHubWorkflowID).
			SetWorkflowName(in.WorkflowName).
			SetRunNumber(in.RunNumber).
			SetEvent(in.Event).
			SetHeadBranch(in.HeadBranch).
			SetHeadSha(in.HeadSHA).
			SetStatus(in.Status).
			SetActor(in.Actor).
			SetRunAttempt(in.RunAttempt).
			SetHTMLURL(in.HTMLURL).
			SetRunUpdatedAt(in.RunUpdatedAt.UTC()).
			SetStateHash(in.StateHash).
			SetUpdatedAt(now)
		if in.Conclusion != nil {
			upd.SetConclusion(*in.Conclusion)
			if prev != nil && *prev != *in.Conclusion {
				upd.SetPreviousConclusion(*prev)
			}
		}
		if in.RunStartedAt != nil {
			upd.SetRunStartedAt(*in.RunStartedAt)
		}
		if in.RunCompletedAt != nil {
			upd.SetRunCompletedAt(*in.RunCompletedAt)
		}
		entity, err := upd.Save(ctx)
		if err != nil {
			return WorkflowRun{}, false, mapStoreError(err)
		}
		return workflowRunFromEntity(entity), true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return WorkflowRun{}, false, err
	}
	if in.ID == "" {
		in.ID = newID()
	}
	c := s.client.WorkflowRun.Create().
		SetID(in.ID).
		SetRepositoryID(in.RepositoryID).
		SetGithubRunID(in.GitHubRunID).
		SetGithubWorkflowID(in.GitHubWorkflowID).
		SetWorkflowName(in.WorkflowName).
		SetRunNumber(in.RunNumber).
		SetEvent(in.Event).
		SetHeadBranch(in.HeadBranch).
		SetHeadSha(in.HeadSHA).
		SetStatus(in.Status).
		SetActor(in.Actor).
		SetRunAttempt(in.RunAttempt).
		SetHTMLURL(in.HTMLURL).
		SetRunUpdatedAt(in.RunUpdatedAt.UTC()).
		SetStateHash(in.StateHash).
		SetCreatedAt(now).
		SetUpdatedAt(now)
	if in.Conclusion != nil {
		c.SetConclusion(*in.Conclusion)
	}
	if in.RunStartedAt != nil {
		c.SetRunStartedAt(*in.RunStartedAt)
	}
	if in.RunCompletedAt != nil {
		c.SetRunCompletedAt(*in.RunCompletedAt)
	}
	entity, err := c.Save(ctx)
	if err != nil {
		return WorkflowRun{}, false, mapStoreError(err)
	}
	return workflowRunFromEntity(entity), true, nil
}

func (s *workflowRunStore) LatestCompleted(ctx context.Context, repoID string, workflowID int64, branch string) (WorkflowRun, error) {
	entity, err := s.client.WorkflowRun.Query().
		Where(
			workflowrun.RepositoryIDEQ(repoID),
			workflowrun.GithubWorkflowIDEQ(workflowID),
			workflowrun.HeadBranchEQ(branch),
			workflowrun.ConclusionNotNil(),
		).
		Order(entclient.Desc(workflowrun.FieldRunUpdatedAt)).
		First(ctx)
	if err != nil {
		return WorkflowRun{}, mapStoreError(err)
	}
	return workflowRunFromEntity(entity), nil
}

func (s *workflowRunStore) Get(ctx context.Context, id string) (WorkflowRun, error) {
	entity, err := s.client.WorkflowRun.Get(ctx, id)
	if err != nil {
		return WorkflowRun{}, mapStoreError(err)
	}
	return workflowRunFromEntity(entity), nil
}

func (s *workflowRunStore) SetIgnored(ctx context.Context, id string, ignored bool) error {
	err := s.client.WorkflowRun.UpdateOneID(id).
		SetIgnored(ignored).
		SetUpdatedAt(time.Now().UTC()).
		Exec(ctx)
	return mapStoreError(err)
}

func (s *workflowRunStore) List(ctx context.Context, f ListFilter) ([]WorkflowRun, PageResult, error) {
	f = NormalizeListFilter(f)
	rc := s.effectiveReadClient()
	q := rc.WorkflowRun.Query()
	if f.RepositoryID != "" {
		q = q.Where(workflowrun.RepositoryIDEQ(f.RepositoryID))
		if visible, err := rc.Repository.Query().Where(repository.IDEQ(f.RepositoryID), visibleMonitorRepository).Exist(ctx); err != nil {
			return nil, PageResult{}, mapStoreError(err)
		} else if !visible {
			return nil, PageResult{Page: f.Page, PerPage: f.PerPage}, nil
		}
	} else if !f.IncludeArchivedRepos {
		ids, err := activeRepositoryIDs(ctx, rc, s.idsCache)
		if err != nil {
			return nil, PageResult{}, err
		}
		if len(ids) == 0 {
			return []WorkflowRun{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: 0}, nil
		}
		q = q.Where(workflowrun.RepositoryIDIn(ids...))
	}
	if f.Status != "" {
		q = q.Where(workflowrun.ConclusionEQ(f.Status))
	}
	if f.OnlyIgnored {
		q = q.Where(workflowrun.IgnoredEQ(true))
	} else if !f.IncludeIgnored {
		q = q.Where(workflowrun.IgnoredEQ(false))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []WorkflowRun{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(workflowrun.FieldRunUpdatedAt), entclient.Asc(workflowrun.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]WorkflowRun, 0, len(rows))
	repoIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, workflowRunFromEntity(row))
		repoIDs = append(repoIDs, row.RepositoryID)
	}
	names := repositoryNames(ctx, s.client, repoIDs, s.idsCache)
	for i := range out {
		if n, ok := names[out[i].RepositoryID]; ok {
			out[i].RepositoryFullName = n
		}
	}
	return out, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func (s *workflowRunStore) CountFailed(ctx context.Context) (int, error) {
	ids, err := activeRepositoryIDs(ctx, s.client, s.idsCache)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := s.client.WorkflowRun.Query().Where(
		workflowrun.ConclusionIn(FailedConclusions()...),
		workflowrun.IgnoredEQ(false),
		workflowrun.RepositoryIDIn(ids...),
	).Count(ctx)
	return n, mapStoreError(err)
}

func workflowRunFromEntity(e *entclient.WorkflowRun) WorkflowRun {
	return WorkflowRun{
		ID: e.ID, RepositoryID: e.RepositoryID, GitHubRunID: e.GithubRunID, GitHubWorkflowID: e.GithubWorkflowID,
		WorkflowName: e.WorkflowName, RunNumber: e.RunNumber, Event: e.Event, HeadBranch: e.HeadBranch,
		HeadSHA: e.HeadSha, Status: e.Status, Conclusion: e.Conclusion, PreviousConclusion: e.PreviousConclusion,
		Actor: e.Actor, RunAttempt: e.RunAttempt, HTMLURL: e.HTMLURL, RunStartedAt: e.RunStartedAt,
		RunUpdatedAt: e.RunUpdatedAt, RunCompletedAt: e.RunCompletedAt, StateHash: e.StateHash,
		Ignored: e.Ignored, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// --- security alerts ---
