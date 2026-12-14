package store

import (
	"context"
	"database/sql"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"fmt"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/webhookdelivery"
	"runtime"
	"time"
)

// --- webhook deliveries ---

type webhookDeliveryStore struct {
	client *entclient.Client
	driver dialect.Driver
	inTx   bool
}

func (s *webhookDeliveryStore) Create(ctx context.Context, in WebhookDelivery) (WebhookDelivery, error) {
	if in.ID == "" {
		in.ID = newID()
	}
	if in.ReceivedAt.IsZero() {
		in.ReceivedAt = time.Now().UTC()
	}
	if in.Status == "" {
		in.Status = DeliveryAccepted
	}
	createOp := s.client.WebhookDelivery.Create().
		SetID(in.ID).
		SetDeliveryID(in.DeliveryID).
		SetEventType(in.EventType).
		SetAction(in.Action).
		SetRepositoryFullName(in.RepositoryFullName).
		SetStatus(in.Status).
		SetErrorCode(in.ErrorCode).
		SetPayload(in.Payload).
		SetReceivedAt(in.ReceivedAt.UTC()).
		SetClaimToken(in.ClaimToken).
		SetClaimVersion(in.ClaimVersion).
		SetClaimedBy(in.ClaimedBy).
		SetAttemptCount(in.AttemptCount).
		SetLastErrorCode(in.LastErrorCode)
	if in.ClaimedUntil != nil {
		createOp.SetClaimedUntil(*in.ClaimedUntil)
	}
	if in.ProcessedAt != nil {
		createOp.SetProcessedAt(*in.ProcessedAt)
	}
	entity, err := createOp.Save(ctx)
	if err != nil {
		return WebhookDelivery{}, mapStoreError(err)
	}
	return webhookDeliveryFromEntity(entity), nil
}

func (s *webhookDeliveryStore) Get(ctx context.Context, id string) (WebhookDelivery, error) {
	entity, err := s.client.WebhookDelivery.Query().Where(webhookdelivery.IDEQ(id)).Only(ctx)
	if err != nil {
		return WebhookDelivery{}, mapStoreError(err)
	}
	return webhookDeliveryFromEntity(entity), nil
}

func (s *webhookDeliveryStore) List(ctx context.Context, f ListFilter) ([]WebhookDelivery, PageResult, error) {
	f = NormalizeListFilter(f)
	q := s.client.WebhookDelivery.Query()
	if f.Status != "" {
		q = q.Where(webhookdelivery.StatusEQ(f.Status))
	}
	if f.Kind != "" {
		q = q.Where(webhookdelivery.EventTypeEQ(f.Kind))
	}
	if f.RepositoryID != "" {
		q = q.Where(webhookdelivery.RepositoryFullNameContainsFold(f.RepositoryID))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []WebhookDelivery{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(webhookdelivery.FieldReceivedAt), entclient.Desc(webhookdelivery.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]WebhookDelivery, 0, len(rows))
	for _, row := range rows {
		out = append(out, webhookDeliveryFromEntity(row))
	}
	return out, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func (s *webhookDeliveryStore) GetByDeliveryID(ctx context.Context, deliveryID string) (WebhookDelivery, error) {
	entity, err := s.client.WebhookDelivery.Query().Where(webhookdelivery.DeliveryIDEQ(deliveryID)).Only(ctx)
	if err != nil {
		return WebhookDelivery{}, mapStoreError(err)
	}
	return webhookDeliveryFromEntity(entity), nil
}

func (s *webhookDeliveryStore) getDB() *sql.DB {
	if s.driver == nil {
		return nil
	}
	if sqlDriver, ok := s.driver.(*entsql.Driver); ok {
		return sqlDriver.DB()
	}
	return nil
}

func scanWebhookDelivery(scanner interface{ Scan(...any) error }) (*WebhookDelivery, error) {
	var d WebhookDelivery
	var processedAt sql.NullTime
	var claimedUntil sql.NullTime
	err := scanner.Scan(
		&d.ID,
		&d.DeliveryID,
		&d.EventType,
		&d.Action,
		&d.RepositoryFullName,
		&d.Status,
		&d.ErrorCode,
		&d.Payload,
		&d.ReceivedAt,
		&processedAt,
		&d.ClaimToken,
		&d.ClaimVersion,
		&d.ClaimedBy,
		&claimedUntil,
		&d.AttemptCount,
		&d.LastErrorCode,
	)
	if err != nil {
		return nil, err
	}
	if processedAt.Valid {
		t := processedAt.Time.UTC()
		d.ProcessedAt = &t
	}
	if claimedUntil.Valid {
		t := claimedUntil.Time.UTC()
		d.ClaimedUntil = &t
	}
	d.ReceivedAt = d.ReceivedAt.UTC()
	return &d, nil
}

func (s *webhookDeliveryStore) ClaimWebhookForProcessing(ctx context.Context, id string, workerID string, ttl time.Duration) (string, bool, error) {
	if s.inTx {
		return "", false, fmt.Errorf("%w: ClaimWebhookForProcessing cannot run inside WithTx", errDatabaseOperation)
	}
	if ttl == 0 {
		ttl = 3 * time.Minute
	}
	ttlSecs := int(ttl.Seconds())
	claimToken := newID()
	now := time.Now().UTC()
	claimedUntil := now.Add(ttl)

	db := s.getDB()
	if db != nil {
		var query string
		var args []any
		if s.driver != nil && s.driver.Dialect() == dialect.Postgres {
			query = `UPDATE webhook_deliveries
SET status = 'processing',
    claim_token = $1,
    claim_version = claim_version + 1,
    claimed_by = $2,
    claimed_until = now() + make_interval(secs => $3),
    attempt_count = attempt_count + 1
WHERE id = $4 AND (status = 'accepted' OR (status = 'processing' AND (claimed_until IS NULL OR claimed_until < now())))`
			args = []any{claimToken, workerID, ttlSecs, id}
		} else {
			query = `UPDATE webhook_deliveries
SET status = 'processing',
    claim_token = ?,
    claim_version = claim_version + 1,
    claimed_by = ?,
    claimed_until = datetime(CURRENT_TIMESTAMP, '+' || ? || ' seconds'),
    attempt_count = attempt_count + 1
WHERE id = ? AND (status = 'accepted' OR (status = 'processing' AND (claimed_until IS NULL OR claimed_until < CURRENT_TIMESTAMP)))`
			args = []any{claimToken, workerID, ttlSecs, id}
		}

		res, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return "", false, mapStoreError(err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return "", false, mapStoreError(err)
		}
		if rows == 0 {
			return "", false, nil
		}
		return claimToken, true, nil
	}

	pred := webhookdelivery.And(
		webhookdelivery.IDEQ(id),
		webhookdelivery.Or(
			webhookdelivery.StatusEQ(DeliveryAccepted),
			webhookdelivery.And(
				webhookdelivery.StatusEQ(DeliveryProcessing),
				webhookdelivery.Or(
					webhookdelivery.ClaimedUntilIsNil(),
					webhookdelivery.ClaimedUntilLT(now),
				),
			),
		),
	)
	n, err := s.client.WebhookDelivery.Update().
		Where(pred).
		SetStatus(DeliveryProcessing).
		SetClaimToken(claimToken).
		AddClaimVersion(1).
		SetClaimedBy(workerID).
		SetClaimedUntil(claimedUntil).
		AddAttemptCount(1).
		Save(ctx)
	if err != nil {
		return "", false, mapStoreError(err)
	}
	if n == 0 {
		return "", false, nil
	}
	return claimToken, true, nil
}

func (s *webhookDeliveryStore) ClaimDueOrphanWebhooks(ctx context.Context, workerID string, cutoff time.Time, limit int) ([]*WebhookDelivery, error) {
	if s.inTx {
		return nil, fmt.Errorf("%w: ClaimDueOrphanWebhooks cannot run inside WithTx", errDatabaseOperation)
	}
	if limit <= 0 {
		limit = 50
	}
	ttl := 3 * time.Minute
	ttlSecs := int(ttl.Seconds())
	batchToken := newID()
	now := time.Now().UTC()
	cutoffUTC := cutoff.UTC()

	db := s.getDB()
	if db != nil {
		isPG := s.driver != nil && s.driver.Dialect() == dialect.Postgres
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return nil, mapStoreError(err)
		}
		defer func() {
			_ = tx.Rollback()
		}()

		const selectCols = "id, delivery_id, event_type, action, repository_full_name, status, error_code, payload, received_at, processed_at, claim_token, claim_version, claimed_by, claimed_until, attempt_count, last_error_code"

		if isPG {
			updateSQL := `UPDATE webhook_deliveries
SET status = 'processing',
    claim_token = $1,
    claim_version = claim_version + 1,
    claimed_by = $2,
    claimed_until = now() + make_interval(secs => $3),
    attempt_count = attempt_count + 1
WHERE id IN (
    SELECT id FROM webhook_deliveries
    WHERE (status = 'accepted' AND received_at < $4)
       OR (status = 'processing' AND (claimed_until IS NULL OR claimed_until < now()))
    ORDER BY received_at ASC
    LIMIT $5
    FOR UPDATE SKIP LOCKED
)
AND ((status = 'accepted' AND received_at < $4)
     OR (status = 'processing' AND (claimed_until IS NULL OR claimed_until < now())))`
			if _, err := tx.ExecContext(ctx, updateSQL, batchToken, workerID, ttlSecs, cutoffUTC, limit); err != nil {
				return nil, mapStoreError(err)
			}

			rows, err := tx.QueryContext(ctx, `SELECT `+selectCols+` FROM webhook_deliveries WHERE claim_token = $1 ORDER BY received_at ASC`, batchToken)
			if err != nil {
				return nil, mapStoreError(err)
			}
			defer rows.Close()

			var out []*WebhookDelivery
			for rows.Next() {
				d, err := scanWebhookDelivery(rows)
				if err != nil {
					return nil, mapStoreError(err)
				}
				out = append(out, d)
			}
			if err := rows.Err(); err != nil {
				return nil, mapStoreError(err)
			}
			if err := tx.Commit(); err != nil {
				return nil, mapStoreError(err)
			}
			return out, nil
		} else {
			updateSQL := `UPDATE webhook_deliveries
SET status = 'processing',
    claim_token = ?,
    claim_version = claim_version + 1,
    claimed_by = ?,
    claimed_until = datetime(CURRENT_TIMESTAMP, '+' || ? || ' seconds'),
    attempt_count = attempt_count + 1
WHERE id IN (
    SELECT id FROM webhook_deliveries
    WHERE (status = 'accepted' AND received_at < ?)
       OR (status = 'processing' AND (claimed_until IS NULL OR claimed_until < CURRENT_TIMESTAMP))
    ORDER BY received_at ASC
    LIMIT ?
)
AND ((status = 'accepted' AND received_at < ?)
     OR (status = 'processing' AND (claimed_until IS NULL OR claimed_until < CURRENT_TIMESTAMP)))`
			if _, err := tx.ExecContext(ctx, updateSQL, batchToken, workerID, ttlSecs, cutoffUTC, limit, cutoffUTC); err != nil {
				return nil, mapStoreError(err)
			}

			rows, err := tx.QueryContext(ctx, `SELECT `+selectCols+` FROM webhook_deliveries WHERE claim_token = ? ORDER BY received_at ASC`, batchToken)
			if err != nil {
				return nil, mapStoreError(err)
			}
			defer rows.Close()

			var out []*WebhookDelivery
			for rows.Next() {
				d, err := scanWebhookDelivery(rows)
				if err != nil {
					return nil, mapStoreError(err)
				}
				out = append(out, d)
			}
			if err := rows.Err(); err != nil {
				return nil, mapStoreError(err)
			}
			if err := tx.Commit(); err != nil {
				return nil, mapStoreError(err)
			}
			return out, nil
		}
	}

	claimedUntil := now.Add(ttl)
	pred := webhookdelivery.Or(
		webhookdelivery.And(
			webhookdelivery.StatusEQ(DeliveryAccepted),
			webhookdelivery.ReceivedAtLT(cutoffUTC),
		),
		webhookdelivery.And(
			webhookdelivery.StatusEQ(DeliveryProcessing),
			webhookdelivery.Or(
				webhookdelivery.ClaimedUntilIsNil(),
				webhookdelivery.ClaimedUntilLT(now),
			),
		),
	)
	entities, err := s.client.WebhookDelivery.Query().
		Where(pred).
		Order(entclient.Asc(webhookdelivery.FieldReceivedAt)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	var out []*WebhookDelivery
	for _, entity := range entities {
		n, err := s.client.WebhookDelivery.Update().
			Where(
				webhookdelivery.IDEQ(entity.ID),
				webhookdelivery.ClaimVersionEQ(entity.ClaimVersion),
				pred,
			).
			SetStatus(DeliveryProcessing).
			SetClaimToken(batchToken).
			AddClaimVersion(1).
			SetClaimedBy(workerID).
			SetClaimedUntil(claimedUntil).
			AddAttemptCount(1).
			Save(ctx)
		if err == nil && n > 0 {
			cloned := webhookDeliveryFromEntity(entity)
			cloned.Status = DeliveryProcessing
			cloned.ClaimToken = batchToken
			cloned.ClaimVersion = entity.ClaimVersion + 1
			cloned.ClaimedBy = workerID
			cloned.ClaimedUntil = &claimedUntil
			cloned.AttemptCount = entity.AttemptCount + 1
			out = append(out, &cloned)
		}
	}
	return out, nil
}

func (s *webhookDeliveryStore) RenewProcessingClaim(ctx context.Context, id, claimToken string, until time.Time) (bool, error) {
	n, err := s.client.WebhookDelivery.Update().Where(
		webhookdelivery.IDEQ(id), webhookdelivery.StatusEQ(DeliveryProcessing),
		webhookdelivery.ClaimTokenEQ(claimToken),
	).SetClaimedUntil(until.UTC()).Save(ctx)
	return n == 1, mapStoreError(err)
}

func (s *webhookDeliveryStore) MarkProcessed(ctx context.Context, id string, claimToken string) (TransitionResult, error) {
	now := time.Now().UTC()
	db := s.getDB()
	if db != nil {
		var query string
		var args []any
		if s.driver != nil && s.driver.Dialect() == dialect.Postgres {
			if claimToken != "" {
				query = `UPDATE webhook_deliveries SET status = 'processed', claim_token = '', processed_at = $1, last_error_code = '' WHERE id = $2 AND claim_token = $3 AND status = 'processing'`
				args = []any{now, id, claimToken}
			} else {
				query = `UPDATE webhook_deliveries SET status = 'processed', claim_token = '', processed_at = $1, last_error_code = '' WHERE id = $2 AND (claim_token = '' OR claim_token IS NULL) AND (status = 'accepted' OR status = 'processing')`
				args = []any{now, id}
			}
		} else {
			if claimToken != "" {
				query = `UPDATE webhook_deliveries SET status = 'processed', claim_token = '', processed_at = ?, last_error_code = '' WHERE id = ? AND claim_token = ? AND status = 'processing'`
				args = []any{now, id, claimToken}
			} else {
				query = `UPDATE webhook_deliveries SET status = 'processed', claim_token = '', processed_at = ?, last_error_code = '' WHERE id = ? AND (claim_token = '' OR claim_token IS NULL) AND (status = 'accepted' OR status = 'processing')`
				args = []any{now, id}
			}
		}
		res, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return TransitionResult{}, mapStoreError(err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return TransitionResult{}, mapStoreError(err)
		}
		if rows == 0 {
			return TransitionResult{Applied: false, Stale: true}, nil
		}
		return TransitionResult{Applied: true, Stale: false}, nil
	}

	q := s.client.WebhookDelivery.Update().Where(webhookdelivery.IDEQ(id))
	if claimToken != "" {
		q = q.Where(webhookdelivery.ClaimTokenEQ(claimToken), webhookdelivery.StatusEQ(DeliveryProcessing))
	} else {
		q = q.Where(
			webhookdelivery.ClaimTokenEQ(""),
			webhookdelivery.Or(
				webhookdelivery.StatusEQ(DeliveryAccepted),
				webhookdelivery.StatusEQ(DeliveryProcessing),
			),
		)
	}
	n, err := q.
		SetStatus(DeliveryProcessed).
		SetClaimToken("").
		SetProcessedAt(now).
		SetLastErrorCode("").
		Save(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if n == 0 {
		return TransitionResult{Applied: false, Stale: true}, nil
	}
	return TransitionResult{Applied: true, Stale: false}, nil
}

func (s *webhookDeliveryStore) MarkFailed(ctx context.Context, id string, claimToken string, errCode string) (TransitionResult, error) {
	now := time.Now().UTC()
	db := s.getDB()
	if db != nil {
		var query string
		var args []any
		if s.driver != nil && s.driver.Dialect() == dialect.Postgres {
			if claimToken != "" {
				query = `UPDATE webhook_deliveries SET status = 'failed', claim_token = '', last_error_code = $1, error_code = $1, processed_at = $2 WHERE id = $3 AND claim_token = $4 AND status = 'processing'`
				args = []any{errCode, now, id, claimToken}
			} else {
				query = `UPDATE webhook_deliveries SET status = 'failed', claim_token = '', last_error_code = $1, error_code = $1, processed_at = $2 WHERE id = $3 AND (claim_token = '' OR claim_token IS NULL) AND (status = 'accepted' OR status = 'processing')`
				args = []any{errCode, now, id}
			}
		} else {
			if claimToken != "" {
				query = `UPDATE webhook_deliveries SET status = 'failed', claim_token = '', last_error_code = ?, error_code = ?, processed_at = ? WHERE id = ? AND claim_token = ? AND status = 'processing'`
				args = []any{errCode, errCode, now, id, claimToken}
			} else {
				query = `UPDATE webhook_deliveries SET status = 'failed', claim_token = '', last_error_code = ?, error_code = ?, processed_at = ? WHERE id = ? AND (claim_token = '' OR claim_token IS NULL) AND (status = 'accepted' OR status = 'processing')`
				args = []any{errCode, errCode, now, id}
			}
		}
		res, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return TransitionResult{}, mapStoreError(err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return TransitionResult{}, mapStoreError(err)
		}
		if rows == 0 {
			return TransitionResult{Applied: false, Stale: true}, nil
		}
		return TransitionResult{Applied: true, Stale: false}, nil
	}

	q := s.client.WebhookDelivery.Update().Where(webhookdelivery.IDEQ(id))
	if claimToken != "" {
		q = q.Where(webhookdelivery.ClaimTokenEQ(claimToken), webhookdelivery.StatusEQ(DeliveryProcessing))
	} else {
		q = q.Where(
			webhookdelivery.ClaimTokenEQ(""),
			webhookdelivery.Or(
				webhookdelivery.StatusEQ(DeliveryAccepted),
				webhookdelivery.StatusEQ(DeliveryProcessing),
			),
		)
	}
	n, err := q.
		SetStatus(DeliveryFailed).
		SetClaimToken("").
		SetLastErrorCode(errCode).
		SetErrorCode(errCode).
		SetProcessedAt(now).
		Save(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if n == 0 {
		return TransitionResult{Applied: false, Stale: true}, nil
	}
	return TransitionResult{Applied: true, Stale: false}, nil
}

func (s *webhookDeliveryStore) MarkDeadLetter(ctx context.Context, id string, claimToken string, reason string) (TransitionResult, error) {
	now := time.Now().UTC()
	db := s.getDB()
	if db != nil {
		var query string
		var args []any
		if s.driver != nil && s.driver.Dialect() == dialect.Postgres {
			if claimToken != "" {
				query = `UPDATE webhook_deliveries SET status = 'dead_letter', claim_token = '', last_error_code = $1, error_code = $1, processed_at = $2 WHERE id = $3 AND claim_token = $4 AND (status = 'accepted' OR status = 'processing')`
				args = []any{reason, now, id, claimToken}
			} else {
				query = `UPDATE webhook_deliveries SET status = 'dead_letter', claim_token = '', last_error_code = $1, error_code = $1, processed_at = $2 WHERE id = $3 AND (status = 'accepted' OR status = 'processing')`
				args = []any{reason, now, id}
			}
		} else {
			if claimToken != "" {
				query = `UPDATE webhook_deliveries SET status = 'dead_letter', claim_token = '', last_error_code = ?, error_code = ?, processed_at = ? WHERE id = ? AND claim_token = ? AND (status = 'accepted' OR status = 'processing')`
				args = []any{reason, reason, now, id, claimToken}
			} else {
				query = `UPDATE webhook_deliveries SET status = 'dead_letter', claim_token = '', last_error_code = ?, error_code = ?, processed_at = ? WHERE id = ? AND (status = 'accepted' OR status = 'processing')`
				args = []any{reason, reason, now, id}
			}
		}
		res, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return TransitionResult{}, mapStoreError(err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return TransitionResult{}, mapStoreError(err)
		}
		if rows == 0 {
			return TransitionResult{Applied: false, Stale: true}, nil
		}
		return TransitionResult{Applied: true, Stale: false}, nil
	}

	q := s.client.WebhookDelivery.Update().Where(
		webhookdelivery.IDEQ(id),
		webhookdelivery.Or(
			webhookdelivery.StatusEQ(DeliveryAccepted),
			webhookdelivery.StatusEQ(DeliveryProcessing),
		),
	)
	if claimToken != "" {
		q = q.Where(webhookdelivery.ClaimTokenEQ(claimToken))
	}
	n, err := q.
		SetStatus(DeliveryDeadLetter).
		SetClaimToken("").
		SetLastErrorCode(reason).
		SetErrorCode(reason).
		SetProcessedAt(now).
		Save(ctx)
	if err != nil {
		return TransitionResult{}, mapStoreError(err)
	}
	if n == 0 {
		return TransitionResult{Applied: false, Stale: true}, nil
	}
	return TransitionResult{Applied: true, Stale: false}, nil
}

func (s *webhookDeliveryStore) DehydrateWebhookPayloads(ctx context.Context, cutoff time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	cutoffUTC := cutoff.UTC()
	ids, err := s.client.WebhookDelivery.Query().
		Where(
			webhookdelivery.StatusEQ(DeliveryProcessed),
			webhookdelivery.ProcessedAtLTE(cutoffUTC),
			webhookdelivery.PayloadNotNil(),
		).
		Order(entclient.Asc(webhookdelivery.FieldReceivedAt)).
		Limit(batchSize).
		Select(webhookdelivery.FieldID).
		Strings(ctx)
	if err != nil {
		return 0, mapStoreError(err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := s.client.WebhookDelivery.Update().
		Where(webhookdelivery.IDIn(ids...)).
		ClearPayload().
		Save(ctx)
	if err != nil {
		return 0, mapStoreError(err)
	}
	return n, nil
}

func (s *webhookDeliveryStore) DeleteOlderThan(ctx context.Context, cutoff time.Time) (int, error) {
	total := 0
	cutoffUTC := cutoff.UTC()
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		ids, err := s.client.WebhookDelivery.Query().
			Where(webhookdelivery.ReceivedAtLT(cutoffUTC)).
			Limit(retentionBatchSize).
			Select(webhookdelivery.FieldID).
			Strings(ctx)
		if err != nil {
			return total, mapStoreError(err)
		}
		if len(ids) == 0 {
			break
		}
		n, err := s.client.WebhookDelivery.Delete().
			Where(webhookdelivery.IDIn(ids...)).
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

func webhookDeliveryFromEntity(e *entclient.WebhookDelivery) WebhookDelivery {
	return WebhookDelivery{
		ID: e.ID, DeliveryID: e.DeliveryID, EventType: e.EventType, Action: e.Action,
		RepositoryFullName: e.RepositoryFullName, Status: e.Status, ErrorCode: e.ErrorCode,
		Payload: e.Payload, ReceivedAt: e.ReceivedAt, ProcessedAt: e.ProcessedAt,
		ClaimToken: e.ClaimToken, ClaimVersion: e.ClaimVersion, ClaimedBy: e.ClaimedBy,
		ClaimedUntil: e.ClaimedUntil, AttemptCount: e.AttemptCount, LastErrorCode: e.LastErrorCode,
	}
}
