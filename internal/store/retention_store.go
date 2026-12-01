package store

import (
	"context"
	"encoding/json"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/systemsetting"
	"time"
)

// CleanupRetention 按策略删除过期历史数据；days<=0 的类别跳过。
func (s *storeImpl) CleanupRetention(ctx context.Context, policy RetentionPolicy, now time.Time) (CleanupResult, error) {
	var result CleanupResult
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if policy.EventsDays > 0 {
		n, err := s.Events().DeleteOlderThan(ctx, now.AddDate(0, 0, -policy.EventsDays))
		if err != nil {
			return result, err
		}
		result.EventsDeleted = n
	}
	if policy.OutboxDays > 0 {
		n, err := s.Outbox().DeleteTerminalOlderThan(ctx, now.AddDate(0, 0, -policy.OutboxDays))
		if err != nil {
			return result, err
		}
		result.OutboxDeleted = n
	}
	if policy.WebhookDeliveriesDays > 0 {
		n, err := s.WebhookDeliveries().DeleteOlderThan(ctx, now.AddDate(0, 0, -policy.WebhookDeliveriesDays))
		if err != nil {
			return result, err
		}
		result.WebhookDeliveriesDeleted = n
	}
	dehydrateDays := policy.WebhookPayloadDehydrateDays
	if dehydrateDays <= 0 {
		dehydrateDays = 1
	}
	dehydrateCutoff := now.AddDate(0, 0, -dehydrateDays)
	for {
		n, err := s.WebhookDeliveries().DehydrateWebhookPayloads(ctx, dehydrateCutoff, 500)
		if err != nil {
			return result, err
		}
		result.WebhookPayloadsDehydrated += n
		if n < 500 {
			break
		}
	}
	if !s.inTx && s.driver != nil && s.driver.Dialect() == "sqlite" && (result.EventsDeleted > 0 || result.OutboxDeleted > 0 || result.WebhookDeliveriesDeleted > 0 || result.WebhookPayloadsDehydrated > 0) {
		_ = s.driver.Exec(ctx, "PRAGMA incremental_vacuum(50)", []any{}, nil)
	}
	return result, nil
}

// cleanupExpiredChatOps 删除过期的 ChatOps 交互令牌与其领取标记，返回删除行数。
// 令牌自身带 expires_at（写在 ValueJSON 内），无法在 SQL 层比较，故按键前缀取回后在
// Go 侧判定；领取标记无独立过期字段，按 updated_at 早于 chatOpsClaimRetention 兜底清理。
// 不清理会让 settings 表随每次按钮交互无界增长。
func (s *storeImpl) cleanupExpiredChatOps(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	deleted := 0

	tokens, err := s.client.SystemSetting.Query().
		Where(systemsetting.KeyHasPrefix(chatOpsTokenKeyPrefix)).
		Select(systemsetting.FieldKey, systemsetting.FieldValueJSON).
		All(ctx)
	if err != nil {
		return deleted, mapStoreError(err)
	}
	expiredKeys := make([]string, 0, len(tokens))
	for _, entity := range tokens {
		var data struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		// 解析失败的令牌无法判定过期时间，按已失效处理并清除，避免残留不可用行。
		if err := json.Unmarshal(entity.ValueJSON, &data); err != nil || data.ExpiresAt.IsZero() ||
			!now.Before(data.ExpiresAt.UTC()) {
			expiredKeys = append(expiredKeys, entity.Key)
		}
	}

	staleClaims, err := s.client.SystemSetting.Delete().
		Where(systemsetting.UpdatedAtLT(now.Add(-chatOpsClaimRetention)),
			systemsetting.KeyHasPrefix(chatOpsClaimKeyPrefix)).
		Exec(ctx)
	if err != nil {
		return deleted, mapStoreError(err)
	}
	deleted += staleClaims
	if len(expiredKeys) > 0 {
		n, err := s.client.SystemSetting.Delete().
			Where(systemsetting.KeyIn(expiredKeys...)).
			Exec(ctx)
		if err != nil {
			return deleted, mapStoreError(err)
		}
		deleted += n
		for _, key := range expiredKeys {
			s.invalidateSetting(key)
		}
	}
	return deleted, nil
}

// CleanupTransientSettings 清理可再生的一次性临时设置行，返回删除行数。
// 以下三类行只为短期幂等或一次性消费而存在，长期残留会让 settings 表无界增长：
//   - ChatOps 交互令牌（按自身 expires_at 判定过期）；
//   - 令牌领取标记（按 updated_at 早于保留窗口判定）；
//   - 自动打标回执（按 updated_at 早于 autoLabelReceiptRetention 判定）。
func (s *storeImpl) CleanupTransientSettings(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	chatOpsDeleted, err := s.cleanupExpiredChatOps(ctx, now)
	if err != nil {
		return chatOpsDeleted, err
	}

	autoLabelDeleted, err := s.client.SystemSetting.Delete().
		Where(systemsetting.UpdatedAtLT(now.Add(-autoLabelReceiptRetention)),
			systemsetting.Or(
				systemsetting.KeyHasPrefix(autoLabelReceiptKeyPrefix),
				systemsetting.KeyHasPrefix(legacyAutoLabelReceiptKeyPrefix),
				systemsetting.KeyHasPrefix("side_effect:"),
			)).
		Exec(ctx)
	if err != nil {
		return chatOpsDeleted, mapStoreError(err)
	}
	return chatOpsDeleted + autoLabelDeleted, nil
}
