package store

import (
	"context"
	"database/sql"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"errors"
	"fmt"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/notificationoutbox"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/predicate"
	"runtime"
	"strings"
	"time"
)

// --- outbox ---

// outboxHTMLURLKey 是 HTMLURL 在 BodyJSON 中的存储键。
// HTMLURL 为虚拟字段（未建列）：写入时合并进 BodyJSON，读取时反解，存取统一走下面两个 helper。
const outboxHTMLURLKey = "html_url"

const MonitorScopeDisabledReason = "installation_monitor_scope_disabled"

// CoversEvent checks whether a channel has already recorded an individual or merged delivery.
func (s *outboxStore) CoversEvent(ctx context.Context, eventID, channelID string) (bool, error) {
	covered, err := s.client.NotificationOutbox.Query().Where(
		notificationoutbox.ChannelIDEQ(channelID),
		notificationoutbox.Or(notificationoutbox.EventIDEQ(eventID), func(sel *entsql.Selector) {
			sel.Where(sqljson.ValueContains(sel.C(notificationoutbox.FieldBodyJSON), eventID, sqljson.Path("event_ids")))
		}),
	).Exist(ctx)
	return covered, mapStoreError(err)
}

func (s *outboxStore) HasActiveClaim(ctx context.Context, id, token string) (bool, error) {
	ok, err := s.client.NotificationOutbox.Query().Where(notificationoutbox.IDEQ(id),
		notificationoutbox.ClaimTokenEQ(token), notificationoutbox.StatusEQ(OutboxSending),
		notificationoutbox.LockedUntilGT(time.Now().UTC())).Exist(ctx)
	return ok, mapStoreError(err)
}

func withOutboxHTMLURL(bodyJSON map[string]any, htmlURL string) map[string]any {
	if htmlURL == "" {
		return bodyJSON
	}
	if bodyJSON == nil {
		bodyJSON = make(map[string]any)
	}
	bodyJSON[outboxHTMLURLKey] = htmlURL
	return bodyJSON
}

func outboxHTMLURLOf(bodyJSON map[string]any) string {
	if v, ok := bodyJSON[outboxHTMLURLKey].(string); ok {
		return v
	}
	return ""
}

// releaseRepositoryOf 从通知载荷派生 Release 类仓库名，供冗余列写入；
// 非 Release 类别或缺失仓库名时返回空串（该类通知不参与按仓库取消）。
func releaseRepositoryOf(bodyJSON map[string]any) string {
	if bodyJSON == nil {
		return ""
	}
	if kind, _ := bodyJSON["kind"].(string); kind != ReleaseKind {
		return ""
	}
	repo, _ := bodyJSON["repository"].(string)
	return strings.TrimSpace(repo)
}

type outboxStore struct {
	client     *entclient.Client
	readClient *entclient.Client
	driver     dialect.Driver
	inTx       bool
}

func (s *outboxStore) effectiveReadClient() *entclient.Client {
	if s.readClient != nil {
		return s.readClient
	}
	return s.client
}

func (s *outboxStore) getDB() *sql.DB {
	if s.driver == nil {
		return nil
	}
	if sqlDriver, ok := s.driver.(*entsql.Driver); ok {
		return sqlDriver.DB()
	}
	return nil
}

func (s *outboxStore) Create(ctx context.Context, in NotificationOutbox) (NotificationOutbox, error) {
	if in.ID == "" {
		in.ID = newID()
	}
	now := time.Now().UTC()
	if in.NextAttemptAt.IsZero() {
		in.NextAttemptAt = now
	}
	if in.Status == "" {
		in.Status = OutboxPending
	}
	if in.ParseMode == "" {
		in.ParseMode = "HTML"
	}
	bodyJSON := withOutboxHTMLURL(in.BodyJSON, in.HTMLURL)
	c := s.client.NotificationOutbox.Create().
		SetID(in.ID).
		SetChannelID(in.ChannelID).
		SetAggregateKey(in.AggregateKey).
		SetIdempotencyKey(in.IdempotencyKey).
		SetStatus(in.Status).
		SetAttemptCount(in.AttemptCount).
		SetNextAttemptAt(in.NextAttemptAt.UTC()).
		SetLastErrorCode(in.LastErrorCode).
		SetTitle(in.Title).
		SetBodyText(in.BodyText).
		SetBodyJSON(bodyJSON).
		SetRepositoryFullName(releaseRepositoryOf(bodyJSON)).
		SetSuppressedReason(in.SuppressedReason).
		SetParseMode(in.ParseMode).
		SetCreatedAt(now).
		SetUpdatedAt(now)
	if in.EventID != nil {
		c.SetEventID(*in.EventID)
	}
	c.SetNillableLockedUntil(in.LockedUntil)
	c.SetNillableClaimToken(in.ClaimToken)
	entity, err := c.Save(ctx)
	if err != nil {
		return NotificationOutbox{}, mapStoreError(err)
	}
	return outboxFromEntity(entity), nil
}

func (s *outboxStore) ClaimDue(ctx context.Context, now time.Time, lockFor time.Duration, limit int) ([]NotificationOutbox, error) {
	if limit < 1 {
		limit = 10
	}
	now = now.UTC()
	lockUntil := now.Add(lockFor)
	rows, err := s.client.NotificationOutbox.Query().
		Where(
			notificationoutbox.StatusIn(OutboxPending, OutboxSending),
			notificationoutbox.NextAttemptAtLTE(now),
			notificationoutbox.Or(
				notificationoutbox.LockedUntilIsNil(),
				notificationoutbox.LockedUntilLTE(now),
			),
		).
		Order(entclient.Asc(notificationoutbox.FieldNextAttemptAt), entclient.Asc(notificationoutbox.FieldID)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.LockedUntil != nil && row.LockedUntil.After(now) {
			continue
		}
		ids = append(ids, row.ID)
	}
	if len(ids) == 0 {
		return []NotificationOutbox{}, nil
	}
	// 单条 UPDATE 批量领取（逐行 UpdateOneID.Save 积压时是 50 次往返/tick）；
	// 领取是单进程 worker 顺序投递（见 Worker 注释），不存在跨进程争用，语义与逐行一致：
	// 全部成功或整体失败（领取失败按批重试，不会半领取）。
	if _, err := s.client.NotificationOutbox.Update().
		Where(notificationoutbox.IDIn(ids...)).
		SetStatus(OutboxSending).
		SetLockedUntil(lockUntil).
		SetUpdatedAt(now).
		AddAttemptCount(1).
		Save(ctx); err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]NotificationOutbox, 0, len(ids))
	for _, row := range rows {
		if row.LockedUntil != nil && row.LockedUntil.After(now) {
			continue
		}
		// 以已执行的状态迁移回填返回体，免去重新 SELECT。
		row.Status = OutboxSending
		row.LockedUntil = &lockUntil
		row.AttemptCount++
		row.UpdatedAt = now
		out = append(out, outboxFromEntity(row))
	}
	return out, nil
}

// outboxTerminalGuard 是三个终态/重试标记共用的状态守卫谓词：只允许从在途状态
// （pending / sending）推进。缺少该守卫时，租约过期导致的两份在途投递会让迟到的失败
// 标记把已 sent 行改回 pending 再次投递，或让迟到的成功标记把 dead 行改成 sent。
// 与 RetryDead / RetryAllDead 的 StatusEQ(OutboxDead) 守卫保持同一强弱。
func (s *outboxStore) outboxTerminalGuard(id string) predicate.NotificationOutbox {
	return notificationoutbox.And(
		notificationoutbox.IDEQ(id),
		notificationoutbox.StatusIn(OutboxPending, OutboxSending),
	)
}

// outboxMarkTransition 执行带守卫的状态推进并回报是否真的写入了一行。
// Save 返回受影响行数：守卫拒绝（行已被并发投递推进过）时为 0 且无错误，
// 调用方必须能把它与「写入失败」区分开，否则会按已落库的口径记指标。
func (s *outboxStore) outboxMarkTransition(ctx context.Context, id string, apply func(*entclient.NotificationOutboxUpdate)) (bool, error) {
	update := s.client.NotificationOutbox.Update().Where(s.outboxTerminalGuard(id))
	apply(update)
	affected, err := update.Save(ctx)
	if err != nil {
		return false, mapStoreError(err)
	}
	return affected == 1, nil
}

func (s *outboxStore) MarkSent(ctx context.Context, id string) (bool, error) {
	now := time.Now().UTC()
	return s.outboxMarkTransition(ctx, id, func(u *entclient.NotificationOutboxUpdate) {
		u.SetStatus(OutboxSent).ClearLockedUntil().SetUpdatedAt(now)
	})
}

func (s *outboxStore) MarkRetry(ctx context.Context, id string, next time.Time, errorCode string) (bool, error) {
	now := time.Now().UTC()
	return s.outboxMarkTransition(ctx, id, func(u *entclient.NotificationOutboxUpdate) {
		u.SetStatus(OutboxPending).
			SetNextAttemptAt(next.UTC()).
			SetLastErrorCode(errorCode).
			ClearLockedUntil().
			ClearClaimToken().
			SetUpdatedAt(now)
	})
}

func (s *outboxStore) MarkDead(ctx context.Context, id, errorCode string) (bool, error) {
	now := time.Now().UTC()
	return s.outboxMarkTransition(ctx, id, func(u *entclient.NotificationOutboxUpdate) {
		u.SetStatus(OutboxDead).
			SetLastErrorCode(errorCode).
			ClearLockedUntil().
			SetUpdatedAt(now)
	})
}

// CancelPendingByRepository 只取消 pending 状态的 Release 通知。
// 已进入 sending 的记录可能已经调用外部渠道，不能安全回滚；sent/dead 也保留历史状态。
// 匹配依据是写入时冗余的 repository_full_name 列（非 Release 类别留空），
// 单条批量 UPDATE 完成，成本与积压量无关，也不依赖关联事件是否已被级联删除。
func (s *outboxStore) CancelPendingByRepository(ctx context.Context, fullName string) (int, error) {
	n, err := s.client.NotificationOutbox.Update().
		Where(
			notificationoutbox.StatusEQ(OutboxPending),
			notificationoutbox.RepositoryFullNameEQ(fullName),
		).
		SetStatus(OutboxCancelled).
		SetLastErrorCode("repository_unstarred").
		ClearLockedUntil().
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	return n, mapStoreError(err)
}

func (s *outboxStore) List(ctx context.Context, f ListFilter) ([]NotificationOutbox, PageResult, error) {
	f = NormalizeListFilter(f)
	q := s.effectiveReadClient().NotificationOutbox.Query()
	if f.Status != "" {
		q = q.Where(notificationoutbox.StatusEQ(f.Status))
	}
	if len(f.ChannelIDs) > 0 {
		q = q.Where(notificationoutbox.ChannelIDIn(f.ChannelIDs...))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []NotificationOutbox{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(notificationoutbox.FieldCreatedAt), entclient.Asc(notificationoutbox.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]NotificationOutbox, 0, len(rows))
	for _, row := range rows {
		out = append(out, outboxFromEntity(row))
	}
	return out, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func (s *outboxStore) CountByStatus(ctx context.Context, status string) (int, error) {
	n, err := s.effectiveReadClient().NotificationOutbox.Query().Where(notificationoutbox.StatusEQ(status)).Count(ctx)
	return n, mapStoreError(err)
}

func (s *outboxStore) RetryDead(ctx context.Context, id string, next time.Time) error {
	now := time.Now().UTC()
	// 状态守卫：仅 dead 可重试。无守卫时把 worker 正在投递（sending、锁未过期）的行
	// 清锁翻回 pending，下个 tick 会被重复领取造成同一通知投递两次。
	n, err := s.client.NotificationOutbox.Update().
		Where(notificationoutbox.IDEQ(id), notificationoutbox.StatusEQ(OutboxDead)).
		SetStatus(OutboxPending).
		SetNextAttemptAt(next.UTC()).
		SetLastErrorCode("").
		ClearLockedUntil().
		SetAttemptCount(0).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RetryAllDead 批量重新排队：与 RetryDead 同一字段语义（pending + 立即到期 + 清错误码与锁）。
func (s *outboxStore) RetryAllDead(ctx context.Context, channelIDs []string, next time.Time) (int, error) {
	now := time.Now().UTC()
	q := s.client.NotificationOutbox.Update().
		Where(notificationoutbox.StatusEQ(OutboxDead))
	if len(channelIDs) > 0 {
		q = q.Where(notificationoutbox.ChannelIDIn(channelIDs...))
	}
	n, err := q.
		SetStatus(OutboxPending).
		SetNextAttemptAt(next.UTC()).
		SetLastErrorCode("").
		ClearLockedUntil().
		SetAttemptCount(0).
		SetUpdatedAt(now).
		Save(ctx)
	return n, mapStoreError(err)
}

func (s *outboxStore) DeleteTerminalOlderThan(ctx context.Context, cutoff time.Time) (int, error) {
	total := 0
	cutoffUTC := cutoff.UTC()
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		ids, err := s.client.NotificationOutbox.Query().
			Where(
				notificationoutbox.StatusIn(OutboxSent, OutboxDead, OutboxCancelled, OutboxSuppressed),
				notificationoutbox.CreatedAtLT(cutoffUTC),
				notificationoutbox.Or(notificationoutbox.LockedUntilIsNil(), notificationoutbox.LockedUntilLTE(time.Now().UTC())),
			).
			Limit(retentionBatchSize).
			Select(notificationoutbox.FieldID).
			Strings(ctx)
		if err != nil {
			return total, mapStoreError(err)
		}
		if len(ids) == 0 {
			break
		}
		n, err := s.client.NotificationOutbox.Delete().
			Where(notificationoutbox.IDIn(ids...)).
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

func outboxFromEntity(e *entclient.NotificationOutbox) NotificationOutbox {
	out := NotificationOutbox{
		ID: e.ID, ChannelID: e.ChannelID, EventID: e.EventID, AggregateKey: e.AggregateKey,
		IdempotencyKey: e.IdempotencyKey, Status: e.Status, AttemptCount: e.AttemptCount,
		NextAttemptAt: e.NextAttemptAt, LockedUntil: e.LockedUntil, ClaimToken: e.ClaimToken, LastErrorCode: e.LastErrorCode,
		Title: e.Title, BodyText: e.BodyText, BodyJSON: e.BodyJSON, ParseMode: e.ParseMode,
		RepositoryFullName: e.RepositoryFullName,
		SuppressedReason:   e.SuppressedReason,
		CreatedAt:          e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	out.HTMLURL = outboxHTMLURLOf(e.BodyJSON)
	return out
}

// --- cursors ---

func (s *outboxStore) ClaimOne(ctx context.Context, workerID string, timeout time.Duration) (*NotificationOutbox, string, error) {
	if s.inTx {
		return nil, "", fmt.Errorf("%w: ClaimOne cannot run inside WithTx", errDatabaseOperation)
	}
	if timeout <= 0 {
		timeout = 1 * time.Minute
	}
	ttlSecs := int(timeout.Seconds())
	if ttlSecs < 1 {
		ttlSecs = 1
	}

	db := s.getDB()
	isPG := s.driver != nil && s.driver.Dialect() == dialect.Postgres

	if db != nil && isPG {
		claimToken := newID()
		query := `UPDATE notification_outbox
SET status = 'sending',
    claim_token = $1,
    locked_until = now() + make_interval(secs => $2),
    attempt_count = attempt_count + 1,
    updated_at = now()
WHERE id = (
    SELECT id FROM notification_outbox
    WHERE status IN ('pending', 'sending')
      AND next_attempt_at <= now()
      AND (locked_until IS NULL OR locked_until <= now())
    ORDER BY next_attempt_at ASC, id ASC
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING id`
		var id string
		err := db.QueryRowContext(ctx, query, claimToken, ttlSecs).Scan(&id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, "", nil
			}
			return nil, "", fmt.Errorf("%w: claim outbox: %v", errDatabaseOperation, err)
		}
		entity, err := s.client.NotificationOutbox.Get(ctx, id)
		if err != nil {
			return nil, "", mapStoreError(err)
		}
		item := outboxFromEntity(entity)
		return &item, claimToken, nil
	}

	if db != nil {
		// SQLite: transaction with retry loop
		for retry := 0; retry < 5; retry++ {
			claimToken := newID()
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return nil, "", fmt.Errorf("%w: begin outbox claim tx: %v", errDatabaseOperation, err)
			}

			var id string
			now := time.Now().UTC()
			err = tx.QueryRowContext(ctx, `SELECT id FROM notification_outbox
	WHERE status IN ('pending', 'sending')
	  AND next_attempt_at <= ?
	  AND (locked_until IS NULL OR locked_until <= ?)
	ORDER BY next_attempt_at ASC, id ASC
	LIMIT 1`, now, now).Scan(&id)
			if err != nil {
				_ = tx.Rollback()
				if errors.Is(err, sql.ErrNoRows) {
					return nil, "", nil
				}
				return nil, "", fmt.Errorf("%w: select claim candidate: %v", errDatabaseOperation, err)
			}

			lockedUntil := now.Add(time.Duration(ttlSecs) * time.Second)
			res, err := tx.ExecContext(ctx, `UPDATE notification_outbox
SET status = 'sending',
    claim_token = ?,
    locked_until = ?,
    attempt_count = attempt_count + 1,
    updated_at = ?
	WHERE id = ? AND status IN ('pending', 'sending') AND (locked_until IS NULL OR locked_until <= ?)`, claimToken, lockedUntil, now, id, now)
			if err != nil {
				_ = tx.Rollback()
				return nil, "", fmt.Errorf("%w: update claim candidate: %v", errDatabaseOperation, err)
			}
			rows, err := res.RowsAffected()
			if err != nil || rows == 0 {
				_ = tx.Rollback()
				continue // retry with another candidate
			}

			if err := tx.Commit(); err != nil {
				return nil, "", fmt.Errorf("%w: commit outbox claim: %v", errDatabaseOperation, err)
			}

			entity, err := s.client.NotificationOutbox.Get(ctx, id)
			if err != nil {
				return nil, "", mapStoreError(err)
			}
			item := outboxFromEntity(entity)
			return &item, claimToken, nil
		}
		return nil, "", nil
	}

	return nil, "", errors.New("db driver not available")
}

func (s *outboxStore) MarkSentWithToken(ctx context.Context, id, claimToken string) (TransitionResult, error) {
	now := time.Now().UTC()
	n, err := s.client.NotificationOutbox.Update().
		Where(
			notificationoutbox.IDEQ(id),
			notificationoutbox.ClaimTokenEQ(claimToken),
			notificationoutbox.Or(notificationoutbox.StatusIn(OutboxPending, OutboxSending),
				notificationoutbox.And(notificationoutbox.StatusEQ(OutboxCancelled),
					notificationoutbox.SuppressedReasonEQ(MonitorScopeDisabledReason))),
		).
		SetStatus(OutboxSent).
		SetSuppressedReason("").
		ClearLockedUntil().
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if n == 1 {
		return TransitionResult{Applied: true, Stale: false}, nil
	}

	exists, err := s.client.NotificationOutbox.Query().Where(notificationoutbox.IDEQ(id)).Exist(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if !exists {
		return TransitionResult{Applied: false, Stale: false}, ErrNotFound
	}
	return TransitionResult{Applied: false, Stale: true}, nil
}

func (s *outboxStore) MarkFailedWithToken(ctx context.Context, id, claimToken, lastErr string, nextRetryAt *time.Time) (TransitionResult, error) {
	now := time.Now().UTC()
	next := now.Add(30 * time.Second)
	if nextRetryAt != nil && !nextRetryAt.IsZero() {
		next = nextRetryAt.UTC()
	}
	n, err := s.client.NotificationOutbox.Update().
		Where(
			notificationoutbox.IDEQ(id),
			notificationoutbox.ClaimTokenEQ(claimToken),
			notificationoutbox.StatusIn(OutboxPending, OutboxSending),
		).
		SetStatus(OutboxPending).
		SetNextAttemptAt(next).
		SetLastErrorCode(lastErr).
		ClearLockedUntil().
		ClearClaimToken().
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if n == 1 {
		return TransitionResult{Applied: true, Stale: false}, nil
	}

	exists, err := s.client.NotificationOutbox.Query().Where(notificationoutbox.IDEQ(id)).Exist(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if !exists {
		return TransitionResult{Applied: false, Stale: false}, ErrNotFound
	}
	return TransitionResult{Applied: false, Stale: true}, nil
}

func (s *outboxStore) MarkDeadWithToken(ctx context.Context, id, claimToken, finalErr string) (TransitionResult, error) {
	now := time.Now().UTC()
	n, err := s.client.NotificationOutbox.Update().
		Where(
			notificationoutbox.IDEQ(id),
			notificationoutbox.ClaimTokenEQ(claimToken),
			notificationoutbox.StatusIn(OutboxPending, OutboxSending),
		).
		SetStatus(OutboxDead).
		SetLastErrorCode(finalErr).
		ClearLockedUntil().
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if n == 1 {
		return TransitionResult{Applied: true, Stale: false}, nil
	}

	exists, err := s.client.NotificationOutbox.Query().Where(notificationoutbox.IDEQ(id)).Exist(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if !exists {
		return TransitionResult{Applied: false, Stale: false}, ErrNotFound
	}
	return TransitionResult{Applied: false, Stale: true}, nil
}
