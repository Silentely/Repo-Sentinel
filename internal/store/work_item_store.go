package store

import (
	"context"
	"errors"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/predicate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/systemsetting"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workitem"
	"strconv"
	"strings"
	"time"
)

// --- work items ---

type workItemStore struct {
	client     *entclient.Client
	readClient *entclient.Client
	// idsCache 由 storeImpl 共享（见 repoIDSets）；测试直构时可为 nil。
	idsCache *ttlValueCache[cachedRepoIDs]
}

func (s *workItemStore) effectiveReadClient() *entclient.Client {
	if s.readClient != nil {
		return s.readClient
	}
	return s.client
}

func (s *workItemStore) GetByRepoNumber(ctx context.Context, repoID string, number int) (WorkItem, error) {
	entity, err := s.client.WorkItem.Query().
		Where(workitem.RepositoryIDEQ(repoID), workitem.NumberEQ(number)).
		Only(ctx)
	if err != nil {
		return WorkItem{}, mapStoreError(err)
	}
	return workItemFromEntity(entity), nil
}

// UpsertIfNewer 按 source_updated_at / state_hash 防止陈旧回滚。返回 updated=是否写入。
// known 为调用方已持有的旧行（如对账 PR enrich 已查）：非 nil 且 ID 非空时直接复用，
// 避免同一行在同一调用内被二次 SELECT；known.ID 为空按未找到处理（走创建分支）。
func (s *workItemStore) UpsertIfNewer(ctx context.Context, in WorkItem, known *WorkItem) (WorkItem, bool, error) {
	now := time.Now().UTC()
	var existing WorkItem
	var err error
	if known != nil {
		existing = *known
		if known.ID == "" {
			err = ErrNotFound
		}
	} else {
		existing, err = s.GetByRepoNumber(ctx, in.RepositoryID, in.Number)
	}
	if err == nil {
		if in.SourceUpdatedAt.Before(existing.SourceUpdatedAt) {
			return existing, false, nil
		}
		if in.SourceUpdatedAt.Equal(existing.SourceUpdatedAt) && in.StateHash == existing.StateHash {
			return existing, false, nil
		}
		// 状态机校验：已处于 closed 终态的工作项，若入参试图将其重置为 open，但其更新时间未严格晚于 existing.SourceUpdatedAt，则拒绝状态倒流。
		if existing.State == "closed" && in.State == "open" && !in.SourceUpdatedAt.After(existing.SourceUpdatedAt) {
			return existing, false, nil
		}
		entity, err := s.client.WorkItem.UpdateOneID(existing.ID).
			SetKind(in.Kind).
			SetState(in.State).
			SetTitle(in.Title).
			SetAuthor(in.Author).
			SetAuthorIsBot(in.AuthorIsBot).
			SetLabelsJSON(in.LabelsJSON).
			SetAssigneesJSON(in.AssigneesJSON).
			SetMilestone(in.Milestone).
			SetDraft(in.Draft).
			// 已合并 PR 不会被后续事件回退为未合并。
			SetMerged(in.Merged || existing.Merged).
			SetHTMLURL(in.HTMLURL).
			SetSourceUpdatedAt(in.SourceUpdatedAt.UTC()).
			SetStateHash(in.StateHash).
			SetReviewState(in.ReviewState).
			SetReviewDecision(in.ReviewDecision).
			SetReviewers(in.Reviewers).
			SetCheckStatus(in.CheckStatus).
			SetCheckConclusion(in.CheckConclusion).
			SetChecksTotal(in.ChecksTotal).
			SetChecksPassed(in.ChecksPassed).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			return WorkItem{}, false, mapStoreError(err)
		}
		return workItemFromEntity(entity), true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return WorkItem{}, false, err
	}
	if in.ID == "" {
		in.ID = newID()
	}
	entity, err := s.client.WorkItem.Create().
		SetID(in.ID).
		SetRepositoryID(in.RepositoryID).
		SetNumber(in.Number).
		SetKind(in.Kind).
		SetState(in.State).
		SetTitle(in.Title).
		SetAuthor(in.Author).
		SetAuthorIsBot(in.AuthorIsBot).
		SetLabelsJSON(in.LabelsJSON).
		SetAssigneesJSON(in.AssigneesJSON).
		SetMilestone(in.Milestone).
		SetDraft(in.Draft).
		SetMerged(in.Merged).
		SetHTMLURL(in.HTMLURL).
		SetSourceUpdatedAt(in.SourceUpdatedAt.UTC()).
		SetStateHash(in.StateHash).
		SetReviewState(in.ReviewState).
		SetReviewDecision(in.ReviewDecision).
		SetReviewers(in.Reviewers).
		SetCheckStatus(in.CheckStatus).
		SetCheckConclusion(in.CheckConclusion).
		SetChecksTotal(in.ChecksTotal).
		SetChecksPassed(in.ChecksPassed).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return WorkItem{}, false, mapStoreError(err)
	}
	return workItemFromEntity(entity), true, nil
}

func (s *workItemStore) Get(ctx context.Context, id string) (WorkItem, error) {
	entity, err := s.client.WorkItem.Get(ctx, id)
	if err != nil {
		return WorkItem{}, mapStoreError(err)
	}
	return workItemFromEntity(entity), nil
}

func (s *workItemStore) SetIgnored(ctx context.Context, id string, ignored bool) error {
	err := s.client.WorkItem.UpdateOneID(id).
		SetIgnored(ignored).
		SetUpdatedAt(time.Now().UTC()).
		Exec(ctx)
	return mapStoreError(err)
}

// MarkMerged 仅置位 merged；GitHub 语义上已合并 PR 不会回退，允许重复调用。
func (s *workItemStore) MarkMerged(ctx context.Context, repoID string, number int) error {
	_, err := s.client.WorkItem.Update().
		Where(workitem.RepositoryIDEQ(repoID), workitem.NumberEQ(number)).
		SetMerged(true).
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	return mapStoreError(err)
}

func (s *workItemStore) DeleteByRepoNumber(ctx context.Context, repoID string, number int) error {
	item, err := s.client.WorkItem.Query().
		Where(workitem.RepositoryIDEQ(repoID), workitem.NumberEQ(number)).
		Only(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	keys := []string{
		"ai.pr_review." + item.ID,
		"ai.issue_triage." + item.ID,
	}
	_, _ = s.client.SystemSetting.Delete().Where(systemsetting.KeyIn(keys...)).Exec(ctx)
	return mapStoreError(s.client.WorkItem.DeleteOneID(item.ID).Exec(ctx))
}

func (s *workItemStore) List(ctx context.Context, f ListFilter) ([]WorkItem, PageResult, error) {
	f = NormalizeListFilter(f)
	rc := s.effectiveReadClient()
	q := rc.WorkItem.Query()
	if f.RepositoryID != "" {
		q = q.Where(workitem.RepositoryIDEQ(f.RepositoryID))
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
			return []WorkItem{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: 0}, nil
		}
		q = q.Where(workitem.RepositoryIDIn(ids...))
	}
	if f.Kind != "" {
		q = q.Where(workitem.KindEQ(f.Kind))
	}
	if f.State != "" {
		q = q.Where(workitem.StateEQ(f.State))
	}
	// PR 审核结论与检查状态在 SQL 层过滤，保证筛选结果与分页计数不被截断。
	if f.ReviewDecision != "" {
		if f.ReviewDecision == "pending" {
			// 「审核中」= 尚无审核结论（approved/changes_requested 之外的记录）。
			q = q.Where(workitem.ReviewDecisionEQ(""))
		} else {
			q = q.Where(workitem.ReviewDecisionEQ(f.ReviewDecision))
		}
	}
	if f.CheckStatus != "" {
		if f.CheckStatus == "pending" {
			// 尚无检查数据（空串）与检查进行中（pending）都视为待检查。
			q = q.Where(workitem.CheckStatusIn("", "pending"))
		} else {
			q = q.Where(workitem.CheckStatusEQ(f.CheckStatus))
		}
	}
	if f.Author != "" {
		q = q.Where(workitem.AuthorEqualFold(f.Author))
	}
	if f.AuthorIsBot != nil {
		q = q.Where(workitem.AuthorIsBotEQ(*f.AuthorIsBot))
	}
	if search := strings.TrimSpace(f.SearchText); search != "" {
		predicates := []predicate.WorkItem{
			workitem.TitleContainsFold(search),
			workitem.AuthorContainsFold(search),
		}
		if number, err := strconv.Atoi(search); err == nil {
			predicates = append(predicates, workitem.NumberEQ(number))
		}
		repositoryIDs, err := s.client.Repository.Query().
			Where(repository.Or(repository.NameContainsFold(search), repository.FullNameContainsFold(search))).
			IDs(ctx)
		if err != nil {
			return nil, PageResult{}, mapStoreError(err)
		}
		if len(repositoryIDs) > 0 {
			predicates = append(predicates, workitem.RepositoryIDIn(repositoryIDs...))
		}
		q = q.Where(workitem.Or(predicates...))
	}
	if f.OnlyIgnored {
		q = q.Where(workitem.IgnoredEQ(true))
	} else if !f.IncludeIgnored {
		q = q.Where(workitem.IgnoredEQ(false))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []WorkItem{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(workitem.FieldUpdatedAt), entclient.Asc(workitem.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]WorkItem, 0, len(rows))
	repoIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, workItemFromEntity(row))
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

func (s *workItemStore) CountOpen(ctx context.Context) (int, error) {
	ids, err := activeRepositoryIDs(ctx, s.client, s.idsCache)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := s.client.WorkItem.Query().
		Where(
			workitem.KindEQ(WorkItemKindIssue),
			workitem.StateEQ("open"),
			workitem.IgnoredEQ(false),
			workitem.RepositoryIDIn(ids...),
		).Count(ctx)
	return n, mapStoreError(err)
}

func workItemFromEntity(e *entclient.WorkItem) WorkItem {
	return WorkItem{
		ID: e.ID, RepositoryID: e.RepositoryID, Number: e.Number, Kind: e.Kind, State: e.State,
		Title: e.Title, Author: e.Author, AuthorIsBot: e.AuthorIsBot, LabelsJSON: e.LabelsJSON, AssigneesJSON: e.AssigneesJSON,
		Milestone: e.Milestone, Draft: e.Draft, Merged: e.Merged, HTMLURL: e.HTMLURL,
		SourceUpdatedAt: e.SourceUpdatedAt, StateHash: e.StateHash,
		ReviewState: e.ReviewState, ReviewDecision: e.ReviewDecision, Reviewers: e.Reviewers,
		CheckStatus: e.CheckStatus, CheckConclusion: e.CheckConclusion,
		ChecksTotal: e.ChecksTotal, ChecksPassed: e.ChecksPassed,
		Ignored: e.Ignored, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// --- workflow runs ---
