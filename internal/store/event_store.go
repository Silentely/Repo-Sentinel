package store

import (
	"context"
	entsql "entgo.io/ent/dialect/sql"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/event"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"runtime"
	"time"
)

type eventStore struct {
	client     *entclient.Client
	readClient *entclient.Client
	// idsCache 由 storeImpl 共享（见 repoIDSets）；测试直构时可为 nil。
	idsCache *ttlValueCache[cachedRepoIDs]
}

func (s *eventStore) effectiveReadClient() *entclient.Client {
	if s.readClient != nil {
		return s.readClient
	}
	return s.client
}

func (s *eventStore) Get(ctx context.Context, id string) (Event, error) {
	entity, err := s.client.Event.Get(ctx, id)
	if err != nil {
		return Event{}, mapStoreError(err)
	}
	return eventFromEntity(entity), nil
}

func (s *eventStore) Create(ctx context.Context, in Event) (Event, error) {
	if in.ID == "" {
		in.ID = newID()
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = time.Now().UTC()
	}
	c := s.client.Event.Create().
		SetID(in.ID).
		SetSource(in.Source).
		SetKind(in.Kind).
		SetAction(in.Action).
		SetTitle(in.Title).
		SetSeverity(in.Severity).
		SetActor(in.Actor).
		SetSenderIsBot(in.SenderIsBot).
		SetWorkflowConclusion(in.WorkflowConclusion).
		SetOccurredAt(in.OccurredAt.UTC()).
		SetHTMLURL(in.HTMLURL).
		SetPayloadSummary(in.PayloadSummary).
		SetSuppressNotification(in.SuppressNotification).
		SetDedupeFingerprint(in.DedupeFingerprint).
		SetStateHash(in.StateHash).
		SetCreatedAt(in.CreatedAt.UTC())
	if in.RepositoryID != nil {
		c.SetRepositoryID(*in.RepositoryID)
	}
	if in.SubjectNumber != nil {
		c.SetSubjectNumber(*in.SubjectNumber)
	}
	if in.WorkflowRunID != nil {
		c.SetWorkflowRunID(*in.WorkflowRunID)
	}
	if in.SourceUpdatedAt != nil {
		c.SetSourceUpdatedAt(in.SourceUpdatedAt.UTC())
	}
	entity, err := c.Save(ctx)
	if err != nil {
		return Event{}, mapStoreError(err)
	}
	return eventFromEntity(entity), nil
}

func (s *eventStore) GetByFingerprint(ctx context.Context, fp string) (Event, error) {
	entity, err := s.client.Event.Query().Where(event.DedupeFingerprintEQ(fp)).Only(ctx)
	if err != nil {
		return Event{}, mapStoreError(err)
	}
	return eventFromEntity(entity), nil
}

func (s *eventStore) FindWorkItemEvent(ctx context.Context, repoID, kind string, number int64, action string, occurredAt time.Time) (Event, error) {
	q := s.client.Event.Query().Where(event.RepositoryIDEQ(repoID), event.KindEQ(kind), event.SubjectNumberEQ(number), event.ActionEQ(action))
	if !occurredAt.IsZero() {
		q = q.Where(event.OccurredAtEQ(occurredAt))
	}
	entity, err := q.Order(entclient.Asc(event.FieldCreatedAt)).First(ctx)
	if err != nil {
		return Event{}, mapStoreError(err)
	}
	return eventFromEntity(entity), nil
}

func eventInMonitorScope(events *entsql.Selector) {
	repos := entsql.Table(repository.Table)
	matching := entsql.Select(repos.C(repository.FieldID)).From(repos).
		Where(entsql.ColumnsEQ(repos.C(repository.FieldID), events.C(event.FieldRepositoryID)))
	visible := matching.Clone()
	visibleMonitorRepository(visible)
	events.Where(entsql.Or(
		entsql.EQ(events.C(event.FieldKind), ForkSyncKind),
		entsql.Not(entsql.Exists(matching)),
		entsql.Exists(visible),
	))
}

func (s *eventStore) List(ctx context.Context, f ListFilter) ([]Event, PageResult, error) {
	f = NormalizeListFilter(f)
	rc := s.effectiveReadClient()
	q := rc.Event.Query().Where(eventInMonitorScope)
	if f.RepositoryID != "" {
		q = q.Where(event.RepositoryIDEQ(f.RepositoryID))
	} else if !f.IncludeArchivedRepos {
		// 事件列表默认排除已归档仓库（与其他资源列表同一约定）；
		// 显式按仓库过滤（RepositoryID）或 IncludeArchivedRepos=true 时不受限。
		ids, err := archivedRepositoryIDs(ctx, rc, s.idsCache)
		if err != nil {
			return nil, PageResult{}, err
		}
		if len(ids) > 0 {
			q = q.Where(event.Or(event.RepositoryIDIsNil(), event.RepositoryIDNotIn(ids...)))
		}
	}
	if f.Kind != "" {
		q = q.Where(event.KindEQ(f.Kind))
	}
	if f.SubjectNumber != nil {
		q = q.Where(event.SubjectNumberEQ(*f.SubjectNumber))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []Event{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(event.FieldOccurredAt), entclient.Asc(event.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]Event, 0, len(rows))
	for _, row := range rows {
		out = append(out, eventFromEntity(row))
	}
	return out, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

// CountSince 统计指定时间之后的事件数。与 ListSince 同一归档约定：
// 已归档仓库的事件不计入，保证仪表盘「24h 事件」与其它指标口径一致。
func (s *eventStore) CountSince(ctx context.Context, since time.Time) (int, error) {
	rc := s.effectiveReadClient()
	ids, err := archivedRepositoryIDs(ctx, rc, s.idsCache)
	if err != nil {
		return 0, mapStoreError(err)
	}
	return countEventsSince(ctx, rc, since, ids)
}

// countEventsSince 带预取归档清单的计数实现：调用方已持有归档清单（如 Dashboard）时
// 免于在同一请求内重复扫描仓库表。
func countEventsSince(ctx context.Context, client *entclient.Client, since time.Time, archivedIDs []string) (int, error) {
	q := client.Event.Query().Where(eventInMonitorScope, event.OccurredAtGTE(since.UTC()))
	if len(archivedIDs) > 0 {
		q = q.Where(event.Or(event.RepositoryIDIsNil(), event.RepositoryIDNotIn(archivedIDs...)))
	}
	n, err := q.Count(ctx)
	return n, mapStoreError(err)
}

func (s *eventStore) DeleteOlderThan(ctx context.Context, cutoff time.Time) (int, error) {
	total := 0
	cutoffUTC := cutoff.UTC()
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		ids, err := s.client.Event.Query().
			Where(event.CreatedAtLT(cutoffUTC)).
			Limit(retentionBatchSize).
			Select(event.FieldID).
			Strings(ctx)
		if err != nil {
			return total, mapStoreError(err)
		}
		if len(ids) == 0 {
			break
		}
		n, err := s.client.Event.Delete().
			Where(event.IDIn(ids...)).
			Exec(ctx)
		if err != nil {
			return total, mapStoreError(err)
		}
		total += n
		if len(ids) < retentionBatchSize {
			break
		}
		runtime.Gosched()
	}
	return total, nil
}

// ListSince 每日摘要专用：只取未被抑制（非基线/归档期间产生）且非已归档仓库的事件。
func (s *eventStore) ListSince(ctx context.Context, since time.Time, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 500
	}
	rc := s.effectiveReadClient()
	q := rc.Event.Query().Where(eventInMonitorScope).
		Where(event.OccurredAtGTE(since.UTC())).
		Where(event.SuppressNotificationEQ(false))
	ids, err := archivedRepositoryIDs(ctx, rc, s.idsCache)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		q = q.Where(event.Or(event.RepositoryIDIsNil(), event.RepositoryIDNotIn(ids...)))
	}
	entList, err := q.
		Order(entclient.Desc(event.FieldOccurredAt), entclient.Asc(event.FieldID)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]Event, len(entList))
	for i, e := range entList {
		out[i] = eventFromEntity(e)
	}
	return out, nil
}

func eventFromEntity(e *entclient.Event) Event {
	return Event{
		ID: e.ID, Source: e.Source, Kind: e.Kind, Action: e.Action, RepositoryID: e.RepositoryID,
		SubjectNumber: e.SubjectNumber, Title: e.Title, Severity: e.Severity, Actor: e.Actor,
		SenderIsBot:   e.SenderIsBot,
		WorkflowRunID: e.WorkflowRunID, WorkflowConclusion: e.WorkflowConclusion, OccurredAt: e.OccurredAt,
		SourceUpdatedAt: e.SourceUpdatedAt, HTMLURL: e.HTMLURL, PayloadSummary: e.PayloadSummary,
		SuppressNotification: e.SuppressNotification, DedupeFingerprint: e.DedupeFingerprint,
		StateHash: e.StateHash, CreatedAt: e.CreatedAt,
	}
}

// --- channels ---
