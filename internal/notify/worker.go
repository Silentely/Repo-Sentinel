package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Silentely/Repo-Sentinel/internal/buildinfo"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/cryptox"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// computeBackoffWithJitter 在基础退避时间上增加平滑抖动，防止批量失败时的雷鸣蜂拥效应。
func computeBackoffWithJitter(base time.Duration) time.Duration {
	if base <= 0 {
		return base
	}
	// 引入 ±20% 的安全浮动范围 [0.8*base, 1.2*base]
	factor := 0.8 + rand.Float64()*0.4
	res := time.Duration(float64(base) * factor)
	if res < time.Second {
		return time.Second
	}
	return res
}

// defaultBackoff 固定退避阶梯（数组不可变：长度固定，避免误 append 打乱节奏）。
var defaultBackoff = [...]time.Duration{
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
	30 * time.Minute,
	2 * time.Hour,
	4 * time.Hour,
	8 * time.Hour,
	12 * time.Hour,
}

const maxAttempts = 8

// webhookUserAgent HTTP Webhook 出站投递的 User-Agent：接收端据此识别来源。
func webhookUserAgent() string {
	return buildinfo.UserAgent("Webhook")
}

// claimBatchSize 每 tick 领取的投递条目上限：突发积压（如 GitHub 批量推送）时
// 单轮消化更多，避免队列长期堆积；单实例顺序投递，batch 内无并发放大。
const claimBatchSize = 50

// AAD 通知密钥加密的附加认证数据。必须与写入端（app/bootstrap、httpapi 渠道管理）保持一致，
// 否则历史加密的渠道密钥将无法解密，故收敛为单一来源。
const AAD = "reposentinel:notify-secret:v1"

type allowPrivateCtxKey struct{}

func withAllowPrivate(ctx context.Context, allow bool) context.Context {
	return context.WithValue(ctx, allowPrivateCtxKey{}, allow)
}

func isAllowPrivate(ctx context.Context) bool {
	v, _ := ctx.Value(allowPrivateCtxKey{}).(bool)
	return v
}

// Worker 投递 Outbox。
type Worker struct {
	Store                 store.Store
	KeyRing               *cryptox.KeyRing
	Client                *http.Client
	Logger                *slog.Logger
	AAD                   string
	FailoverRouter        *FailoverRouter
	PublicBaseURL         string
	PublicBaseURLProvider func() string
	TMAEnabled            bool
	TMAAppLink            string
	Config                config.Config
	TelegramAPIBase       string
	// OnSent / OnDead 可选指标回调，避免 notify 包依赖 httpapi。
	OnSent func()
	OnDead func()
	// OnStateChange 可选状态迁移回调，用于实时推流 outbox.changed。
	OnStateChange func(id, status string)
}

func (w *Worker) telegramAPIBaseURL() string {
	if w.TelegramAPIBase != "" {
		return strings.TrimRight(w.TelegramAPIBase, "/")
	}
	return "https://api.telegram.org"
}

func (w *Worker) tmaConfig() (bool, string, string) {
	enabled := w.TMAEnabled || w.Config.HTTP.TMA.Enabled
	var baseURL string
	if w.PublicBaseURLProvider != nil {
		baseURL = strings.TrimSpace(w.PublicBaseURLProvider())
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(w.PublicBaseURL)
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(w.Config.HTTP.PublicBaseURL)
	}
	appLink := strings.TrimSpace(w.TMAAppLink)
	if appLink == "" {
		appLink = strings.TrimSpace(w.Config.HTTP.TMA.AppLink)
	}
	return enabled, baseURL, appLink
}

func isActionableTMAKind(kind string) bool {
	if kind == "" {
		return true
	}
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "pull_request", "pr", "issue", "workflow_run", "workflow":
		return true
	default:
		return false
	}
}

func (w *Worker) resolveTMAEventURL(item store.NotificationOutbox) string {
	enabled, baseURL, _ := w.tmaConfig()
	if !enabled {
		return ""
	}
	if !strings.HasPrefix(strings.ToLower(baseURL), "https://") {
		return ""
	}
	var eventID string
	if item.EventID != nil {
		eventID = strings.TrimSpace(*item.EventID)
	}
	if eventID == "" && item.BodyJSON != nil {
		if eid, ok := item.BodyJSON["event_id"].(string); ok {
			eventID = strings.TrimSpace(eid)
		}
	}
	if eventID == "" {
		return ""
	}
	if item.BodyJSON != nil {
		var kind string
		if k, ok := item.BodyJSON["kind"].(string); ok {
			kind = k
		} else if k, ok := item.BodyJSON["event_kind"].(string); ok {
			kind = k
		}
		if kind != "" && !isActionableTMAKind(kind) {
			return ""
		}
	}
	return fmt.Sprintf("%s/tma/events/%s", strings.TrimRight(baseURL, "/"), eventID)
}

// Run 循环领取并发送。
func (w *Worker) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if w.Client == nil {
		w.Client = newSafeHTTPClient(15 * time.Second)
	}
	if w.AAD == "" {
		w.AAD = AAD
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.tick(ctx)
		}
	}
}

// Tick 手动触发一次 Outbox 领取与投递（主要用于测试与一次性调度）。
func (w *Worker) Tick(ctx context.Context) {
	w.tick(ctx)
}

func (w *Worker) tick(ctx context.Context) {
	items := make([]store.NotificationOutbox, 0, claimBatchSize)
	for len(items) < claimBatchSize {
		item, token, err := w.Store.Outbox().ClaimOne(ctx, "notify-worker", 2*time.Minute)
		if err != nil {
			if w.Logger != nil {
				// 领取失败必须携带真实错误，否则数据库抖动时只有 error_code 无法区分
				// 是连接、锁还是迁移问题。
				w.Logger.Error("outbox claim failed", "error_code", "database_unavailable", "error", err.Error())
			}
			return
		}
		if item == nil {
			break
		}
		item.ClaimToken = &token
		items = append(items, *item)
	}
	if len(items) == 0 {
		return
	}
	// 一次性加载全部渠道建 ID→渠道映射：避免每批 50 条逐条 Channels().Get 的 N+1
	// 往返（实际渠道通常仅 1-2 个）。加载失败降级逐条查询并留痕。
	channelMap := make(map[string]store.NotificationChannel)
	if channels, err := w.Store.Channels().List(ctx); err != nil {
		if w.Logger != nil {
			w.Logger.Warn("outbox channel map load failed", "error_code", "channel_map_load_failed", "error", err.Error())
		}
	} else {
		for _, ch := range channels {
			channelMap[ch.ID] = ch
		}
	}
	// 按渠道聚合：相同渠道的任务保序串行投递（保障同一渠道时序并复用密钥缓存），
	// 不同渠道之间并发执行（最多 maxConcurrentChannels 并发度），
	// 彻底消除单个慢 Webhook 外部超时对其他即时告警渠道的队头阻塞（Head-of-Line Blocking）。
	groups := make(map[string][]store.NotificationOutbox)
	var channelIDs []string
	for _, item := range items {
		if _, exists := groups[item.ChannelID]; !exists {
			channelIDs = append(channelIDs, item.ChannelID)
		}
		groups[item.ChannelID] = append(groups[item.ChannelID], item)
	}

	sem := make(chan struct{}, maxConcurrentChannels)
	var wg sync.WaitGroup
	for _, chID := range channelIDs {
		chID := chID
		chItems := groups[chID]
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			w.deliverChannelItems(ctx, chID, chItems, channelMap)
		}()
	}
	wg.Wait()
}

// maxConcurrentChannels 单批内并发投递的不同渠道数上限，消除慢 Webhook 对 Telegram 等渠道的队头阻塞。
const maxConcurrentChannels = 5

// channelPacingDelay 控制同一渠道连续多条消息之间的平滑微退避间隔，防止瞬时并发打满上游速率限制。
var channelPacingDelay = 25 * time.Millisecond

// deliverChannelItems 串行投递指定渠道的任务切片，渠道级局部缓存密钥明文。
func (w *Worker) deliverChannelItems(ctx context.Context, channelID string, items []store.NotificationOutbox, channelMap map[string]store.NotificationChannel) {
	// 同一渠道单协程串行消费，密钥明文在本协程内局部缓存复用，无需跨协程互斥锁。
	secrets := make(map[string]string)
	for idx, item := range items {
		if ctx.Err() != nil {
			return
		}
		if idx > 0 && channelPacingDelay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(channelPacingDelay):
			}
		}
		// 每次投递尝试注入 TraceID：与入库侧的 delivery_id 一起把「一次投递的完整链路」
		// 串起来，失败与成功日志携带同一个 trace_id，跨渠道排障时可直接按 ID 过滤。
		itemCtx, traceID := EnsureDeliveryTraceID(ctx)
		suppressed, scopeErr := w.suppressDisabledMonitorOutbox(itemCtx, item)
		if scopeErr != nil {
			w.handleFailure(itemCtx, item, item.ChannelID, scopeErr)
			continue
		}
		if suppressed {
			continue
		}
		channelType, effectiveChannelID, err := w.deliver(itemCtx, item, channelMap, secrets)
		if errors.Is(err, errDeliveryClaimEnded) {
			continue
		}
		if err != nil {
			if w.Logger != nil {
				w.Logger.Warn(
					"notification delivery failed",
					"outbox_id", item.ID,
					"channel_id", item.ChannelID,
					"effective_channel_id", effectiveChannelID,
					"channel_type", channelType,
					"attempt", item.AttemptCount,
					"trace_id", traceID,
					// 与 outbox 行写入的 last_error_code 同源，便于按码聚合告警与对照排障文案。
					"error_code", deliveryErrorCode(err),
					"error", logSafeDeliveryError(err),
				)
			}
			w.handleFailure(itemCtx, item, effectiveChannelID, err)
			continue
		}
		token := ""
		if item.ClaimToken != nil {
			token = *item.ClaimToken
		}
		var transition store.TransitionResult
		if token != "" {
			transition, err = w.Store.Outbox().MarkSentWithToken(ctx, item.ID, token)
		} else {
			transition.Applied, err = w.Store.Outbox().MarkSent(ctx, item.ID)
		}
		if err != nil {
			// 标记失败会让条目下次 ClaimDue 被重新投递：记录日志便于排查重复通知来源。
			if w.Logger != nil {
				w.Logger.Error(
					"notification delivered but mark failed",
					"outbox_id", item.ID,
					"channel_id", item.ChannelID,
					"channel_type", channelType,
					"trace_id", traceID,
					"error_code", "outbox_mark_failed",
					"error", err.Error(),
				)
			}
			// 标记未落库不算投递成功，不触发 sent 指标。
			continue
		}
		if !transition.Applied {
			// 状态已被并发投递推进到终态：外部发送虽成功，但本条没有完成
			// 数据库状态迁移，不重复记录成功日志或 sent 指标。
			if w.Logger != nil {
				w.Logger.Warn(
					"outbox sent mark skipped",
					"outbox_id", item.ID,
					"channel_id", item.ChannelID,
					"channel_type", channelType,
					"trace_id", traceID,
					"error_code", "outbox_state_advanced",
				)
			}
			continue
		}
		if w.Logger != nil {
			w.Logger.Info(
				"notification delivered",
				"outbox_id", item.ID,
				"channel_id", item.ChannelID,
				"channel_type", channelType,
				"attempt", item.AttemptCount,
				"trace_id", traceID,
				"title", truncateLogTitle(item.Title),
			)
		}
		if effectiveChannelID == item.ChannelID {
			DefaultHealthTracker.RecordSuccess(item.ChannelID)
		} else {
			DefaultHealthTracker.RecordSuccess(effectiveChannelID)
		}
		if w.OnSent != nil {
			w.OnSent()
		}
		if w.OnStateChange != nil {
			w.OnStateChange(item.ID, "sent")
		}
	}
}

func (w *Worker) suppressDisabledMonitorOutbox(ctx context.Context, item store.NotificationOutbox) (bool, error) {
	allowed, err := w.deliveryInMonitorScope(ctx, item)
	if err != nil || allowed {
		return false, err
	}
	const reason = store.MonitorScopeDisabledReason
	if item.ClaimToken != nil {
		_, err = w.Store.Outbox().MarkDeadWithToken(ctx, item.ID, *item.ClaimToken, reason)
	} else {
		_, err = w.Store.Outbox().MarkDead(ctx, item.ID, reason)
	}
	return true, err
}

func (w *Worker) deliveryInMonitorScope(ctx context.Context, item store.NotificationOutbox) (bool, error) {
	kind, _ := item.BodyJSON["kind"].(string)
	if kind == store.ForkSyncKind {
		return true, nil
	}
	if store.IsMonitorDigest(item.BodyJSON) {
		values, ok := item.BodyJSON["monitor_digest_repositories"].(map[string]any)
		raw, _ := item.BodyJSON["monitor_digest_started_at"].(string)
		started, err := time.Parse(time.RFC3339Nano, raw)
		if !ok || err != nil || started.After(item.CreatedAt) {
			return false, nil
		}
		refs := make(map[string]string, len(values))
		for id, value := range values {
			binding, ok := value.(string)
			if id == "" || !ok {
				return false, nil
			}
			refs[id] = binding
		}
		return store.DigestScopeAt(ctx, w.Store, refs, started)
	}
	var repositoryID string
	if item.EventID != nil {
		event, err := w.Store.Events().Get(ctx, *item.EventID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		if err == nil {
			if event.Kind == store.ForkSyncKind || (event.Kind == store.ReleaseKind && event.Source == "starred_releases" && event.RepositoryID == nil) {
				return true, nil
			}
			if event.RepositoryID != nil {
				repositoryID = *event.RepositoryID
			}
		}
	}
	if repositoryID == "" {
		repositoryID, _ = item.BodyJSON["repository_id"].(string)
	}
	if repositoryID == "" {
		if id, _ := item.BodyJSON["work_item_id"].(string); id != "" {
			work, err := w.Store.WorkItems().Get(ctx, id)
			if errors.Is(err, store.ErrNotFound) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			repositoryID = work.RepositoryID
		}
	}
	var repo store.Repository
	var err error
	if repositoryID != "" {
		repo, err = w.Store.Repositories().Get(ctx, repositoryID)
	} else {
		name, _ := item.BodyJSON["repository"].(string)
		if name == "" {
			if link, parseErr := url.Parse(item.HTMLURL); parseErr == nil && strings.EqualFold(link.Hostname(), "github.com") {
				parts := strings.Split(strings.Trim(link.Path, "/"), "/")
				if len(parts) >= 2 {
					name = strings.Join(parts[:2], "/")
				}
			}
		}
		if name == "" {
			aggregate, _ := item.BodyJSON["aggregate"].(bool)
			return item.EventID == nil && !aggregate && !store.IsSubscribableKind(kind), nil
		}
		repo, err = w.Store.Repositories().GetByFullName(ctx, name)
	}
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !item.CreatedAt.IsZero() && repo.CreatedAt.After(item.CreatedAt) {
		return false, nil
	}
	if binding, _ := item.BodyJSON["monitor_installation_binding"].(string); binding != "" &&
		(repo.InstallationID == nil || *repo.InstallationID != binding) {
		return false, nil
	}
	return store.MonitorScopeAt(ctx, w.Store, repo, item.CreatedAt)
}

var errDeliveryClaimEnded = errors.New("notification delivery claim ended")

// secrets 为本批内的渠道密钥明文缓存（channelID → 明文），命中时免于重复解密。
func (w *Worker) deliver(ctx context.Context, item store.NotificationOutbox, channelMap map[string]store.NotificationChannel, secrets map[string]string) (string, string, error) {
	ch, ok := channelMap[item.ChannelID]
	if !ok {
		// 映射加载失败时降级单查（与映射命中保持同一语义）。
		var err error
		ch, err = w.Store.Channels().Get(ctx, item.ChannelID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return "", item.ChannelID, fmt.Errorf("channel_not_found: %w", err)
			}
			return "", item.ChannelID, err
		}
	}
	effectiveCh := ch
	effectiveItem := item
	if w.FailoverRouter != nil {
		if fallback, engaged, err := w.FailoverRouter.ResolveChannel(ctx, ch); err == nil && engaged {
			eventKind, _ := item.BodyJSON["event_kind"].(string)
			if eventKind == "" || fallback.AcceptsKind(eventKind) {
				effectiveCh = fallback
				effectiveItem.Title = "[应急转投 · " + ch.ChannelType + "故障] " + item.Title
				if len(item.BodyJSON) > 0 {
					sanitized := make(map[string]any, len(item.BodyJSON))
					for k, v := range item.BodyJSON {
						if k != "chatops_token" && k != "chatops_actions" {
							sanitized[k] = v
						}
					}
					effectiveItem.BodyJSON = sanitized
				}
			}
		}
	}

	secret, cached := secrets[effectiveCh.ID]
	if !cached {
		var err error
		secret, err = w.decryptSecret(ctx, effectiveCh.SecretEnvelope)
		if err != nil {
			return effectiveCh.ChannelType, effectiveCh.ID, fmt.Errorf("decrypt_secret: %w", err)
		}
		secrets[effectiveCh.ID] = secret
	}
	effectiveItem.Title = RedactSensitiveSecrets(effectiveItem.Title)
	effectiveItem.BodyText = RedactSensitiveSecrets(effectiveItem.BodyText)
	if item.ClaimToken != nil {
		suppressed, err := w.suppressDisabledMonitorOutbox(ctx, item)
		if err != nil {
			return effectiveCh.ChannelType, effectiveCh.ID, err
		}
		if suppressed {
			return effectiveCh.ChannelType, effectiveCh.ID, errDeliveryClaimEnded
		}
		active, err := w.Store.Outbox().HasActiveClaim(ctx, item.ID, *item.ClaimToken)
		if err != nil {
			return effectiveCh.ChannelType, effectiveCh.ID, err
		}
		if !active {
			return effectiveCh.ChannelType, effectiveCh.ID, errDeliveryClaimEnded
		}
	}
	switch effectiveCh.ChannelType {
	case store.ChannelTelegram:
		token, _ := effectiveItem.BodyJSON["chatops_token"].(string)
		extraRows := extractTelegramChatOpsActionRows(effectiveItem.BodyJSON)
		webAppURL := w.resolveTMAEventURL(effectiveItem)
		if len(extraRows) > 0 || webAppURL != "" {
			return effectiveCh.ChannelType, effectiveCh.ID, w.sendTelegramWithOptions(ctx, effectiveCh.Target, secret, effectiveItem.BodyText, effectiveItem.HTMLURL, effectiveItem.ParseMode, token, webAppURL, extraRows...)
		}
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendTelegram(ctx, effectiveCh.Target, secret, effectiveItem.BodyText, effectiveItem.HTMLURL, effectiveItem.ParseMode, token)
	case store.ChannelHTTPWebhook:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendHTTP(ctx, effectiveCh, secret, effectiveItem)
	case store.ChannelFeishu:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendFeishu(ctx, effectiveCh, secret, effectiveItem)
	case store.ChannelWeCom:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendWeCom(ctx, effectiveCh, secret, effectiveItem)
	case store.ChannelDingTalk:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendDingTalk(ctx, effectiveCh, secret, effectiveItem)
	case store.ChannelDiscord:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendDiscord(ctx, effectiveCh, secret, effectiveItem)
	case store.ChannelBark:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendBark(ctx, effectiveCh, secret, effectiveItem)
	case store.ChannelSlack:
		return effectiveCh.ChannelType, effectiveCh.ID, w.sendSlack(ctx, effectiveCh, secret, effectiveItem)
	default:
		return effectiveCh.ChannelType, effectiveCh.ID, fmt.Errorf("unknown_channel")
	}
}

func (w *Worker) decryptSecret(ctx context.Context, envelope string) (string, error) {
	if envelope == "" {
		return "", nil
	}
	if w.KeyRing == nil {
		return "", fmt.Errorf("missing_keyring")
	}
	res, err := w.KeyRing.Decrypt(ctx, envelope, []byte(w.AAD))
	if err != nil {
		return "", err
	}
	return string(res.Plaintext), nil
}

func (w *Worker) sendTelegram(ctx context.Context, chatID, token, text, htmlURL, parseMode string, chatOpsToken ...string) error {
	var opToken string
	if len(chatOpsToken) > 0 {
		opToken = chatOpsToken[0]
	}
	return w.sendTelegramWithOptions(ctx, chatID, token, text, htmlURL, parseMode, opToken, "")
}

func (w *Worker) sendTelegramWithActions(ctx context.Context, chatID, token, text, htmlURL, parseMode, chatOpsToken string, extraRows ...[]map[string]string) error {
	return w.sendTelegramWithOptions(ctx, chatID, token, text, htmlURL, parseMode, chatOpsToken, "", extraRows...)
}

func (w *Worker) sendTelegramWithOptions(ctx context.Context, chatID, token, text, htmlURL, parseMode, chatOpsToken, webAppURL string, extraRows ...[]map[string]string) error {
	if token == "" || chatID == "" {
		return fmt.Errorf("telegram_not_configured")
	}
	api := fmt.Sprintf("%s/bot%s/sendMessage", w.telegramAPIBaseURL(), token)
	return w.sendTelegramDirectWithOptions(ctx, api, chatID, token, text, htmlURL, parseMode, chatOpsToken, webAppURL, extraRows...)
}

// extractTelegramChatOpsActionRows 从 bodyJSON 中提取附加的 Telegram 快捷动作行。
// 规则：支持将相邻的次级操作按钮（如索取要素与延迟提醒）两两并排，显著节省移动端纵向屏幕高度。
func extractTelegramChatOpsActionRows(bodyJSON map[string]any) [][]map[string]string {
	if bodyJSON == nil {
		return nil
	}
	raw, ok := bodyJSON["chatops_actions"]
	if !ok || raw == nil {
		return nil
	}
	type actionItem struct {
		text   string
		token  string
		action string
	}
	var items []actionItem
	switch rawItems := raw.(type) {
	case []map[string]string:
		for _, m := range rawItems {
			if m["text"] != "" && m["token"] != "" {
				items = append(items, actionItem{text: m["text"], token: m["token"], action: m["action"]})
			}
		}
	case []any:
		for _, rawItem := range rawItems {
			if m, ok := rawItem.(map[string]any); ok {
				btnText, _ := m["text"].(string)
				token, _ := m["token"].(string)
				act, _ := m["action"].(string)
				if btnText != "" && token != "" {
					items = append(items, actionItem{text: btnText, token: token, action: act})
				}
			} else if m, ok := rawItem.(map[string]string); ok {
				if m["text"] != "" && m["token"] != "" {
					items = append(items, actionItem{text: m["text"], token: m["token"], action: m["action"]})
				}
			}
		}
	}
	if len(items) == 0 {
		return nil
	}

	var primaryRows [][]map[string]string
	var pairableBtns []map[string]string
	var labelRows [][]map[string]string

	for _, it := range items {
		btn := map[string]string{"text": it.text, "callback_data": "act:" + it.token}
		canPair := (it.action == "issue_request_details" || it.action == "issue_snooze" || it.action == "pr_snooze" || it.action == "pr_quick_approve") && len([]rune(it.text)) <= 12
		if canPair {
			pairableBtns = append(pairableBtns, btn)
		} else if it.action == "issue_apply_labels" {
			labelRows = append(labelRows, []map[string]string{btn})
		} else {
			primaryRows = append(primaryRows, []map[string]string{btn})
		}
	}

	var rows [][]map[string]string
	rows = append(rows, primaryRows...)
	for i := 0; i < len(pairableBtns); i += 2 {
		if i+1 < len(pairableBtns) {
			rows = append(rows, []map[string]string{pairableBtns[i], pairableBtns[i+1]})
		} else {
			rows = append(rows, []map[string]string{pairableBtns[i]})
		}
	}
	rows = append(rows, labelRows...)
	return rows
}

// sendTelegramDirect 发送 Telegram 消息，api 参数为完整 URL，便于测试时替换端点。
// parseMode 为空时回退 HTML（既有正文均按 HTML 生成）。
var reTelegramGitHubLink = regexp.MustCompile(`\n────────────────\n<a\s+href="[^"]*">` + regexp.QuoteMeta(store.GitHubViewLabel) + `</a>(?:\n|$)`)

// renderTelegramIssueTriageSection 对 Issue 智能分诊段落进行 Telegram 定制渲染：
// 1. 分诊要素（类别、优先级、诉求、建议标签、缺失要素）放入 <blockquote expandable> 可折叠块，界面整洁不刷屏；
// 2. 建议首响应回复抽离为独立 <pre><code> 块，去除硬编码的 "> " 引用前缀，使得在 Telegram 移动端与桌面端只需轻触即可一键整段复制，体验极佳。
func renderTelegramIssueTriageSection(sb *strings.Builder, title, body string) {
	marker := "建议首响应回复"
	idx := strings.Index(body, marker)
	if idx < 0 {
		marker = "建议首响回复"
		idx = strings.Index(body, marker)
	}
	if idx < 0 {
		sb.WriteString("\n\n<blockquote expandable><b>🤖 " + title + "</b>")
		if body != "" {
			sb.WriteString("\n" + body)
		}
		sb.WriteString("</blockquote>")
		return
	}

	lineStart := strings.LastIndex(body[:idx], "\n")
	var analysisPart string
	if lineStart >= 0 {
		analysisPart = strings.TrimSpace(body[:lineStart])
	}

	afterMarker := body[idx:]
	var draftRaw string
	if nl := strings.IndexByte(afterMarker, '\n'); nl >= 0 {
		draftRaw = afterMarker[nl+1:]
	}

	var cleanLines []string
	for _, line := range strings.Split(draftRaw, "\n") {
		trimmed := strings.TrimRight(line, "\r")
		if strings.HasPrefix(trimmed, "&gt; ") {
			trimmed = trimmed[5:]
		} else if strings.HasPrefix(trimmed, "&gt;") {
			trimmed = trimmed[4:]
		} else if strings.HasPrefix(trimmed, "> ") {
			trimmed = trimmed[2:]
		} else if strings.HasPrefix(trimmed, ">") {
			trimmed = trimmed[1:]
		}
		cleanLines = append(cleanLines, trimmed)
	}
	cleanDraft := strings.TrimSpace(strings.Join(cleanLines, "\n"))

	sb.WriteString("\n\n<blockquote expandable><b>🤖 " + title + "</b>")
	if analysisPart != "" {
		sb.WriteString("\n" + analysisPart)
	}
	sb.WriteString("</blockquote>")

	if cleanDraft != "" {
		sb.WriteString("\n\n💬 <b>建议首响应草稿（轻触文本直接复制）：</b>\n<pre><code>" + cleanDraft + "</code></pre>")
	}
}

// renderTelegramAISectionBody 对告警分析、故障诊断、更新速览等 AI 段落进行 Telegram 富文本增强：
// 1. 将 影响：、建议：、诊断：、原因：、排查： 等前缀加粗突出；
// 2. 将 Breaking Changes / 破坏性变更 加上粗体强调。
func renderTelegramAISectionBody(body string) string {
	lines := strings.Split(body, "\n")
	formatted := make([]string, 0, len(lines))
	prefixes := []string{"影响：", "影响:", "建议：", "建议:", "诊断：", "诊断:", "原因：", "原因:", "排查：", "排查:"}

	for _, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		matchedPrefix := false
		for _, p := range prefixes {
			if strings.HasPrefix(trimmed, p) {
				trimmed = "<b>" + p + "</b>" + trimmed[len(p):]
				matchedPrefix = true
				break
			}
		}
		if !matchedPrefix {
			if strings.Contains(trimmed, "Breaking Changes") {
				trimmed = strings.ReplaceAll(trimmed, "Breaking Changes", "<b>Breaking Changes</b>")
			}
			if strings.Contains(trimmed, "破坏性变更") {
				trimmed = strings.ReplaceAll(trimmed, "破坏性变更", "<b>破坏性变更</b>")
			}
		}
		formatted = append(formatted, trimmed)
	}
	return strings.Join(formatted, "\n")
}

// formatTelegramExpandableBlocks 将正文中的 AI 分析/诊断/分诊段落包装为 Telegram 7.3+ 原生支持的可折叠长引用块。
// 当 hasInlineURL 为 true 时，移除正文末尾内嵌的「在 GitHub 中查看」链接与冗余分隔线（因为已有 inline keyboard 按钮，避免重复与割裂）。
// 段落拆分复用 splitAISections，与其它渠道共用同一分隔符口径。
func formatTelegramExpandableBlocks(text string, hasInlineURL ...bool) string {
	if len(hasInlineURL) > 0 && hasInlineURL[0] {
		if strings.Contains(text, aiSectionDelimiter) {
			text = reTelegramGitHubLink.ReplaceAllString(text, "\n")
		} else {
			text = reTelegramGitHubLink.ReplaceAllString(text, "")
		}
	}
	prefix, sections := splitAISections(text)
	if len(sections) == 0 {
		return text
	}
	var sb strings.Builder
	sb.WriteString(strings.TrimRight(prefix, "\n"))
	for _, sec := range sections {
		title := sec[0]
		body := sec[1]

		if strings.Contains(title, "Issue") && (strings.Contains(body, "建议首响应回复") || strings.Contains(body, "建议首响回复")) {
			renderTelegramIssueTriageSection(&sb, title, body)
		} else {
			sb.WriteString("\n\n<blockquote expandable><b>🤖 " + title + "</b>")
			if body != "" {
				sb.WriteString("\n" + renderTelegramAISectionBody(body))
			}
			sb.WriteString("</blockquote>")
		}
	}
	return sb.String()
}

// buildTelegramInlineKeyboard 构建 Telegram 内联键盘标记。
// 支持主操作（直达 GitHub、重试工作流）以及附加的快捷动作行（如一键确认、静音等）。
func buildTelegramInlineKeyboard(htmlURL, opToken string, extraRows ...[]map[string]string) map[string]any {
	return buildTelegramInlineKeyboardWithWebApp(htmlURL, opToken, "", extraRows...)
}

// isTelegramPrivateChat 判断 Telegram 目标是否为私聊用户 ID。
// 规则：私聊目标必须为正整数数字 ID（如 12345678）；群组为负数（如 -100... 或 -...），频道通常为 -100... 或 @username。
func isTelegramPrivateChat(target string) bool {
	t := strings.TrimSpace(target)
	if t == "" || strings.HasPrefix(t, "-") || strings.HasPrefix(t, "@") {
		return false
	}
	if n, err := strconv.ParseInt(t, 10, 64); err == nil {
		return n > 0
	}
	return false
}

// buildTelegramInlineKeyboardForChat 根据目标会话类型（私聊 vs 群组/频道）构建内联键盘。
// D1: 私聊使用 web_app 按钮，群组/频道降级为常规 url 按钮 (t.me/<bot>/<app>)，避免 Telegram API 抛出 button_type_invalid 导致投递失败。
func buildTelegramInlineKeyboardForChat(chatID, htmlURL, opToken, webAppURL, appLink string, extraRows ...[]map[string]string) map[string]any {
	if webAppURL == "" {
		var rows [][]map[string]string
		var primaryRow []map[string]string
		if htmlURL != "" {
			primaryRow = append(primaryRow, map[string]string{"text": store.GitHubViewLabel, "url": htmlURL})
		}
		if opToken != "" {
			primaryRow = append(primaryRow, map[string]string{"text": "🔄 重试工作流", "callback_data": "rerun:" + opToken})
		}
		if len(primaryRow) > 0 {
			rows = append(rows, primaryRow)
		}
		for _, row := range extraRows {
			if len(row) > 0 {
				rows = append(rows, row)
			}
		}
		if len(rows) == 0 {
			return nil
		}
		return map[string]any{
			"inline_keyboard": rows,
		}
	}

	var rows [][]map[string]any
	var primaryRow []map[string]any
	if htmlURL != "" {
		primaryRow = append(primaryRow, map[string]any{"text": store.GitHubViewLabel, "url": htmlURL})
	}
	if opToken != "" {
		primaryRow = append(primaryRow, map[string]any{"text": "🔄 重试工作流", "callback_data": "rerun:" + opToken})
	}
	if len(primaryRow) > 0 {
		rows = append(rows, primaryRow)
	}

	var actionBtn map[string]any
	if isTelegramPrivateChat(chatID) {
		actionBtn = map[string]any{
			"text": "⚡ 查看详情与处置",
			"web_app": map[string]string{
				"url": webAppURL,
			},
		}
	} else {
		targetURL := webAppURL
		if appLink != "" {
			parts := strings.Split(webAppURL, "/tma/events/")
			if len(parts) == 2 && parts[1] != "" {
				eventID := parts[1]
				baseApp := strings.TrimRight(appLink, "/")
				if strings.Contains(baseApp, "?") {
					targetURL = fmt.Sprintf("%s&startapp=%s", baseApp, eventID)
				} else {
					targetURL = fmt.Sprintf("%s?startapp=%s", baseApp, eventID)
				}
			} else {
				targetURL = appLink
			}
		}
		actionBtn = map[string]any{
			"text": "⚡ 查看详情与处置",
			"url":  targetURL,
		}
	}
	rows = append(rows, []map[string]any{actionBtn})

	for _, row := range extraRows {
		if len(row) > 0 {
			anyRow := make([]map[string]any, 0, len(row))
			for _, btn := range row {
				m := make(map[string]any, len(btn))
				for k, v := range btn {
					m[k] = v
				}
				anyRow = append(anyRow, m)
			}
			rows = append(rows, anyRow)
		}
	}
	return map[string]any{
		"inline_keyboard": rows,
	}
}

func buildTelegramInlineKeyboardWithWebApp(htmlURL, opToken, webAppURL string, extraRows ...[]map[string]string) map[string]any {
	return buildTelegramInlineKeyboardForChat("12345", htmlURL, opToken, webAppURL, "", extraRows...)
}

func (w *Worker) sendTelegramDirect(ctx context.Context, api, chatID, token, text, htmlURL, parseMode string, chatOpsToken ...string) error {
	var opToken string
	if len(chatOpsToken) > 0 {
		opToken = chatOpsToken[0]
	}
	return w.sendTelegramDirectWithOptions(ctx, api, chatID, token, text, htmlURL, parseMode, opToken, "")
}

func (w *Worker) sendTelegramDirectWithActions(ctx context.Context, api, chatID, token, text, htmlURL, parseMode, chatOpsToken string, extraRows ...[]map[string]string) error {
	return w.sendTelegramDirectWithOptions(ctx, api, chatID, token, text, htmlURL, parseMode, chatOpsToken, "", extraRows...)
}

func (w *Worker) sendTelegramDirectWithOptions(ctx context.Context, api, chatID, token, text, htmlURL, parseMode, chatOpsToken, webAppURL string, extraRows ...[]map[string]string) error {
	if parseMode == "" {
		parseMode = "HTML"
	}
	return w.sendTelegramRequest(ctx, api, chatID, text, htmlURL, parseMode, chatOpsToken, webAppURL, extraRows...)
}

func (w *Worker) sendTelegramRequest(ctx context.Context, api, chatID, text, htmlURL, parseMode, chatOpsToken, webAppURL string, extraRows ...[]map[string]string) error {
	if parseMode == "HTML" {
		text = formatTelegramExpandableBlocks(text, htmlURL != "")
		text = SanitizeTelegramHTML(text)
	}
	payload := map[string]any{
		"chat_id":                  chatID,
		"disable_web_page_preview": true,
	}
	if parseMode == "" {
		payload["text"] = truncateRunes(text, telegramTextLimit)
	} else {
		payload["text"] = truncateTelegramText(text)
		payload["parse_mode"] = parseMode
	}
	var appLink string
	if w != nil {
		_, _, appLink = w.tmaConfig()
	}
	if markup := buildTelegramInlineKeyboardForChat(chatID, htmlURL, chatOpsToken, webAppURL, appLink, extraRows...); markup != nil {
		payload["reply_markup"] = markup
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", buildinfo.UserAgent("Telegram"))
	resp, err := w.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		// 先读限流响应体，再从其中解析 retry_after 字段。
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, bodyDetailLimit))
		var tgResp struct {
			Parameters struct {
				RetryAfter int `json:"retry_after"`
			} `json:"parameters"`
		}
		if json.Unmarshal(raw, &tgResp) == nil && tgResp.Parameters.RetryAfter > 0 {
			return &retryAfterError{seconds: tgResp.Parameters.RetryAfter, code: "telegram_rate_limited"}
		}
		return &retryAfterError{seconds: 30, code: "telegram_rate_limited"}
	}
	// 4xx/5xx 读取响应体详情（截断），Telegram 会直接给出「chat not found」等可行动原因，
	// 带进错误后日志与 Outbox 排障无需再抓包。
	detail := readBodyDetail(resp)
	if resp.StatusCode == 400 && parseMode != "" && (strings.Contains(detail, "can't parse entities") || strings.Contains(detail, "parsing entity")) {
		if w.Logger != nil {
			w.Logger.Warn("telegram html parse failed, auto falling back to plain text", "chat_id", chatID, "error", detail)
		}
		_ = resp.Body.Close()
		return w.sendTelegramRequest(ctx, api, chatID, htmlToPlainText(text), htmlURL, "", chatOpsToken, webAppURL, extraRows...)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// 客户端禁跟随重定向（ErrUseLastResponse 防 SSRF）：3xx 说明消息未送达，
		// 必须按可重试错误处理，否则条目标记 sent 静默丢失。
		return deliveryErrorf("telegram_redirect_"+strconv.Itoa(resp.StatusCode), detail)
	}
	if resp.StatusCode >= 500 || resp.StatusCode == 408 || resp.StatusCode == 425 {
		return deliveryErrorf("telegram_http_"+strconv.Itoa(resp.StatusCode), detail)
	}
	if resp.StatusCode >= 400 {
		return deliveryErrorf("telegram_client_error_"+strconv.Itoa(resp.StatusCode), detail)
	}
	return nil
}

func (w *Worker) sendHTTP(ctx context.Context, ch store.NotificationChannel, secret string, item store.NotificationOutbox) error {
	target := strings.TrimSpace(ch.Target)
	if err := validateWebhookURL(target, ch.AllowPrivate); err != nil {
		return err
	}
	now := time.Now().UTC()
	eventPayload := map[string]any{}
	if item.BodyJSON != nil {
		rawEvent, err := json.Marshal(item.BodyJSON)
		if err != nil {
			return fmt.Errorf("marshal_event: %w", err)
		}
		maskedEvent, err := MaskSensitiveJSON(rawEvent)
		if err != nil {
			return fmt.Errorf("mask_event: %w", err)
		}
		if err := json.Unmarshal(maskedEvent, &eventPayload); err != nil {
			return fmt.Errorf("unmarshal_masked_event: %w", err)
		}
	}
	payload := map[string]any{
		"spec_version": "1",
		"delivery_id":  item.ID,
		"emitted_at":   now.Format(time.RFC3339),
		"event":        eventPayload,
		"title":        item.Title,
		// body_text 为 Telegram HTML 格式正文（保留兼容）；body_plain 为同一内容的纯文本，
		// 供不具备 HTML 解析能力的接收端直接消费。
		"body_text":  item.BodyText,
		"body_plain": htmlToPlainText(item.BodyText),
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(withAllowPrivate(ctx, ch.AllowPrivate), http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	ts := now.Format(time.RFC3339)
	req.Header.Set("Content-Type", "application/json")
	// 明确来源：接收端日志/过滤可识别 RepoSentinel 出站投递，而非 Go 默认客户端 UA。
	req.Header.Set("User-Agent", webhookUserAgent())
	req.Header.Set("X-GitHub-Monitor-Event", "notification")
	req.Header.Set("X-GitHub-Monitor-Delivery", item.ID)
	req.Header.Set("X-GitHub-Monitor-Timestamp", ts)
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(raw)
		var sigBuf [sha256.Size]byte
		mac.Sum(sigBuf[:0])
		var hexBuf [sha256.Size * 2]byte
		hex.Encode(hexBuf[:], sigBuf[:])
		req.Header.Set("X-GitHub-Monitor-Signature-256", "sha256="+string(hexBuf[:]))
	}
	resp, err := w.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// 出站客户端禁跟随重定向（ErrUseLastResponse 防 SSRF 跳转）：3xx 说明目标
		// 返回了重定向而未收到通知，必须按可重试错误处理，否则条目标记 sent 静默丢失。
		return deliveryErrorf("http_webhook_redirect_"+strconv.Itoa(resp.StatusCode), readBodyDetail(resp))
	}
	if resp.StatusCode == 408 || resp.StatusCode == 425 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
		// 429/503 等响应携带 Retry-After 时优先遵循上游退避指引，否则按固定阶梯重试。
		if ra := parseRetryAfter(resp); ra > 0 {
			return &retryAfterError{seconds: ra, code: "http_webhook_retry_after"}
		}
		return deliveryErrorf("http_webhook_status_"+strconv.Itoa(resp.StatusCode), readBodyDetail(resp))
	}
	if resp.StatusCode >= 400 {
		return deliveryErrorf("http_webhook_client_"+strconv.Itoa(resp.StatusCode), readBodyDetail(resp))
	}
	return nil
}

func (w *Worker) handleFailure(ctx context.Context, item store.NotificationOutbox, effectiveChannelID string, err error) {
	code := deliveryErrorCode(err)
	targetChannelID := item.ChannelID
	if effectiveChannelID != "" {
		targetChannelID = effectiveChannelID
	}
	DefaultHealthTracker.RecordFailure(targetChannelID, code)
	var token string
	if item.ClaimToken != nil {
		token = *item.ClaimToken
	}
	// 配置/数据类确定性错误：重试不可能成功（脏渠道类型、缺 Token/Chat ID、密钥问题），
	// 直接进入死信，避免无意义重试打满 8 次后才暴露（最长约 30 小时）。
	if isPermanentDeliveryError(code) {
		w.markDead(ctx, item.ID, code, token)
		return
	}
	var ra *retryAfterError
	if errors.As(err, &ra) {
		// 限流退避同样受重试上限约束，否则目标长期 429 时条目会无限重投。
		if item.AttemptCount >= maxAttempts {
			w.markDead(ctx, item.ID, code, token)
			return
		}
		retryAt := time.Now().UTC().Add(time.Duration(ra.seconds) * time.Second)
		var markErr error
		if token != "" {
			_, markErr = w.Store.Outbox().MarkFailedWithToken(ctx, item.ID, token, code, &retryAt)
		} else {
			_, markErr = w.Store.Outbox().MarkRetry(ctx, item.ID, retryAt, code)
		}
		if markErr != nil && w.Logger != nil {
			w.Logger.Error("outbox retry mark failed", "outbox_id", item.ID, "trace_id", TraceIDFromContext(ctx), "error_code", "outbox_mark_failed", "error", markErr.Error())
		}
		return
	}
	if item.AttemptCount >= maxAttempts {
		w.markDead(ctx, item.ID, code, token)
		return
	}
	idx := item.AttemptCount - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(defaultBackoff) {
		idx = len(defaultBackoff) - 1
	}
	retryAt := time.Now().UTC().Add(computeBackoffWithJitter(defaultBackoff[idx]))
	var markErr error
	if token != "" {
		_, markErr = w.Store.Outbox().MarkFailedWithToken(ctx, item.ID, token, code, &retryAt)
	} else {
		_, markErr = w.Store.Outbox().MarkRetry(ctx, item.ID, retryAt, code)
	}
	if markErr != nil && w.Logger != nil {
		w.Logger.Error("outbox retry mark failed", "outbox_id", item.ID, "error_code", "outbox_mark_failed", "error", markErr.Error())
	}
}

// markDead 将条目转入死信并触发指标回调。
// 只有真的写入了 dead 行才触发 OnDead：写失败与守卫拒绝（行已被并发传递推进到终态）
// 都没有落库，此时计指标会出现「死信计数有值但列表查不到」的矛盾。
func (w *Worker) markDead(ctx context.Context, id, code string, claimToken ...string) {
	var token string
	if len(claimToken) > 0 {
		token = claimToken[0]
	}
	var transitioned bool
	var err error
	if token != "" {
		res, markErr := w.Store.Outbox().MarkDeadWithToken(ctx, id, token, code)
		err = markErr
		transitioned = res.Applied
	} else {
		transitioned, err = w.Store.Outbox().MarkDead(ctx, id, code)
	}
	if err != nil {
		// 死信写失败会让条目无限重投：必须记录，便于人工介入。
		if w.Logger != nil {
			w.Logger.Error("outbox dead mark failed", "outbox_id", id, "trace_id", TraceIDFromContext(ctx), "error_code", "outbox_mark_failed", "error", err.Error())
		}
		return
	}
	if !transitioned {
		// 该行已由并发传递推进到终态（guard 拒绝），本条不再改变状态。
		if w.Logger != nil {
			w.Logger.Warn("outbox dead mark skipped", "outbox_id", id, "trace_id", TraceIDFromContext(ctx), "error_code", "outbox_state_advanced")
		}
		return
	}
	if w.OnDead != nil {
		w.OnDead()
	}
	if w.OnStateChange != nil {
		w.OnStateChange(id, "dead")
	}
}

type retryAfterError struct {
	seconds int
	code    string
}

// bodyDetailLimit 是错误详情携带的响应体上限：足够容纳 Telegram/接收端
// 一行可行动原因（如 chat not found），又不会把整段 HTML 错误页写进日志。
const bodyDetailLimit = 512

// logTitleLimit 是日志中 title 字段的上限：通知标题可能携带超长正文摘要，
// 全量写入会让单行日志膨胀，截断保留可读前缀即可。
const logTitleLimit = 120

// truncateLogTitle 按码点截断日志标题并追加省略号，压缩内部多余空白与换行，避免超长标题刷屏。
func truncateLogTitle(title string) string {
	title = strings.TrimSpace(strings.Join(strings.Fields(title), " "))
	if len(title) <= logTitleLimit || utf8.RuneCountInString(title) <= logTitleLimit {
		return title
	}
	count := 0
	for i := range title {
		if count == logTitleLimit {
			return title[:i] + "…"
		}
		count++
	}
	return title
}

// readBodyDetail 读取响应体前 bodyDetailLimit+1 字节并压缩为单行文本；
// 多读一个字节用于判断是否截断，避免把完整响应误报为截断或反之。
// 读取失败或内容为空时返回空串，由调用方决定是否拼接。
func readBodyDetail(resp *http.Response) string {
	if resp == nil || resp.Body == nil {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, bodyDetailLimit+1))
	if err != nil {
		return ""
	}
	truncated := len(raw) > bodyDetailLimit
	if truncated {
		raw = raw[:bodyDetailLimit]
		// 上限按字节计算时可能切断 UTF-8 码点；回退到最近的完整边界，
		// 避免错误详情中出现乱码或无效字符串。
		for len(raw) > 0 && !utf8.Valid(raw) {
			raw = raw[:len(raw)-1]
		}
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	// 压缩连续空白与控制字符，避免换行/ANSI 序列污染 JSON 日志单行。
	text = strings.Join(strings.Fields(text), " ")
	if truncated {
		text += "…（响应体已截断）"
	}
	return text
}

// deliveryErrorf 组装投递错误：错误串以稳定错误码开头（如 telegram_client_error_400），
// 有响应体详情时追加「: 详情」，便于日志阅读与 deliveryErrorCode 前缀提取。
func deliveryErrorf(code, detail string) error {
	if detail == "" {
		return errors.New(code)
	}
	return fmt.Errorf("%s: %s", code, detail)
}

// deliveryCodeRe 限定错误码风格：小写字母开头、仅含小写字母/数字/下划线，
// 用于从错误串中提取稳定前缀，防止响应体详情等长文本写入 last_error_code。
// isDeliveryCode 判定错误码风格：小写字母开头、仅含小写字母/数字/下划线。
// 采用 ASCII 高性能线性扫描替代正则匹配，消除高频错误码提取时的正则开销与堆分配。
func isDeliveryCode(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if c < 'a' || c > 'z' {
				return false
			}
		} else {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
				return false
			}
		}
	}
	return true
}

// deliveryErrorCode 从投递错误推导稳定的错误码（写入 outbox.last_error_code，
// 管理台「投递记录」页直接展示）：retryAfterError 用自带 code；其余错误取
// 错误串冒号前的稳定前缀，非代码风格一律归为 delivery_failed。
func deliveryErrorCode(err error) string {
	var ra *retryAfterError
	if errors.As(err, &ra) {
		return ra.code
	}
	s := err.Error()
	if i := strings.Index(s, ": "); i > 0 {
		s = s[:i]
	}
	if isDeliveryCode(s) {
		return s
	}
	return "delivery_failed"
}

// isPermanentDeliveryError 判定确定性错误码：配置/数据问题重试不可能成功，
// 直接死信而非按退避阶梯重试（见 handleFailure）。
func isPermanentDeliveryError(code string) bool {
	switch code {
	case "channel_not_found", "unknown_channel", "telegram_not_configured", "missing_keyring", "decrypt_secret",
		// 配置类：URL 非法 / 私网拦截，保存时即应修正
		"invalid_webhook_url", "ssrf_blocked", "private_target_blocked":
		return true
	}
	// 上游或接收端明确 4xx 客户端错误（除已被前置转为退避重试的 408/425/429 外），
	// 重试不可能自动恢复，直判死信让管理台带出排障文案。
	if strings.HasPrefix(code, "telegram_client_error_") ||
		strings.HasPrefix(code, "http_webhook_client_") ||
		strings.Contains(code, "_client_error_") {
		return true
	}
	return false
}

// telegramTextLimit 是 Telegram 消息正文的保守上限。
// 官方限制为 4096 字符（HTML 模式下按解析后文本计算），留出余量避免长链接展开等边界情况。
const telegramTextLimit = 4000

// htmlLinkRe / htmlTagRe 用于把 Telegram HTML 正文转为纯文本（HTTP Webhook 接收端消费）。
var (
	htmlLinkRe = regexp.MustCompile(`(?i)<a\s+(?:[^>]*?\s+)?href=["']([^"']*)["'][^>]*>([^<]*)</a>`)
	htmlTagRe  = regexp.MustCompile(`<[^>]+>`)
)

// htmlToPlainText 将通知正文（HTML 格式）转为纯文本：
// 链接标签保留「文字 (URL)」便于接收端直接阅读，其余标签（<b>/<code> 等）剔除，
// HTML 实体（&amp; 等）反转义。仅作展示降级，不影响原 HTML 正文投递。
func htmlToPlainText(s string) string {
	if !strings.Contains(s, "<") && !strings.Contains(s, "&") {
		return s
	}
	if strings.Contains(s, "<") {
		s = htmlLinkRe.ReplaceAllString(s, `$2 ($1)`)
		s = htmlTagRe.ReplaceAllString(s, "")
	}
	return html.UnescapeString(s)
}

// truncateTelegramText 将超长消息安全截断到 telegramTextLimit 个字符：
// 按 Unicode 码点截断避免切断多字节字符；截断点若落在 HTML 标签或实体中间，
// 回退到最近的完整位置，避免把残缺标签/实体发给 Telegram 触发 400。
// 超长场景（AI 摘要、聚合消息、报告）不会因此进入死信。
func truncateTelegramText(text string) string {
	if len(text) <= telegramTextLimit || utf8.RuneCountInString(text) <= telegramTextLimit {
		return text
	}
	// 仅遍历到 telegramTextLimit 码点位置截断，无需对整篇长文本分配 []rune 切片
	byteIdx := 0
	for count := 0; count < telegramTextLimit && byteIdx < len(text); count++ {
		_, size := utf8.DecodeRuneInString(text[byteIdx:])
		byteIdx += size
	}
	s := text[:byteIdx]
	// 截断点落在开标签中间（如 <a href="..."）时回退到标签开始之前。
	if lastOpen := strings.LastIndex(s, "<"); lastOpen >= 0 {
		if lastClose := strings.LastIndex(s, ">"); lastClose < lastOpen {
			s = s[:lastOpen]
		}
	}
	// 剔除结尾残留的不完整 HTML 实体（如 &amp 无分号）。
	if amp := strings.LastIndex(s, "&"); amp >= 0 {
		rest := s[amp+1:]
		if rest != "" && !strings.Contains(rest, ";") && isEntityTail(rest) {
			s = s[:amp]
		}
	}
	s = strings.TrimRight(s, " \n")
	s = s + "…\n（内容过长，已截断）"
	return balanceTelegramHTML(s)
}

// balanceTelegramHTML 补齐截断后所有未闭合的 Telegram 允许标签（如 </blockquote>, </code>, </b>）。
func balanceTelegramHTML(s string) string {
	var stack []string
	matches := regexp.MustCompile(`(?i)</?([a-z0-9]+)(?:\s+[^>]*)?>`).FindAllStringSubmatchIndex(s, -1)
	for _, m := range matches {
		raw := s[m[0]:m[1]]
		tagName := strings.ToLower(s[m[2]:m[3]])
		switch tagName {
		case "b", "strong", "i", "em", "u", "ins", "s", "strike", "del", "code", "pre", "blockquote", "a":
			if strings.HasPrefix(raw, "</") {
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i] == tagName {
						stack = append(stack[:i], stack[i+1:]...)
						break
					}
				}
			} else {
				stack = append(stack, tagName)
			}
		}
	}
	if len(stack) == 0 {
		return s
	}
	var sb strings.Builder
	sb.WriteString(s)
	for i := len(stack) - 1; i >= 0; i-- {
		sb.WriteString("</" + stack[i] + ">")
	}
	return sb.String()
}

// isEntityTail 判断字符串是否全为 HTML 实体字符（字母/数字/#），用于识别未闭合实体。
func isEntityTail(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '#' {
			continue
		}
		return false
	}
	return true
}

func (e *retryAfterError) Error() string { return e.code }

// maxRetryAfter 采纳 Retry-After 的上限：外部端点可能返回异常大的值，
// 上限 1 小时避免通知被长期搁置（重试次数仍受 maxAttempts 约束）。
const maxRetryAfter = 3600

// parseRetryAfter 解析 HTTP 响应的 Retry-After 响应头，支持整数秒与 HTTP 日期两种格式。
// 头缺失、格式非法或日期已过期时返回 0，由调用方走固定退避阶梯。
func parseRetryAfter(resp *http.Response) int {
	if resp == nil || resp.Header == nil {
		return 0
	}
	h := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if h == "" {
		return 0
	}
	if secs, err := strconv.Atoi(h); err == nil {
		if secs <= 0 {
			return 0
		}
		if secs > maxRetryAfter {
			return maxRetryAfter
		}
		return secs
	}
	if t, err := http.ParseTime(h); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		secs := int(math.Ceil(d.Seconds()))
		if secs > maxRetryAfter {
			return maxRetryAfter
		}
		return secs
	}
	return 0
}

// logSafeDeliveryError 去掉错误串中的目标 URL 凭据段。
// Webhook URL（Discord/飞书/钉钉/企业微信/Bark）常把可发布消息的令牌放在 path 或
// query，而 Go 的 *url.Error 又会原样带出完整 URL；直接写日志会把凭据落盘或送进
// 日志聚合平台，持有日志读权限者可凭该凭据向渠道推送任意消息（伪装告警、钓鱼）。
// 与 internal/ai 的 redactURL 同一意图，并扩展到 path/query。仅保留 scheme://host
// 与协议层原因，定位所需信息由同一条日志的 outbox_id/channel_id/channel_type 承担。
var telegramBotTokenRegex = regexp.MustCompile(`(?i)(?:/bot|bot)?([0-9]{8,}:[a-zA-Z0-9_-]+)`)

// LogSafeDeliveryError 去掉错误串中的目标 URL 凭据段，支持跨包复用。
func LogSafeDeliveryError(err error) string {
	return logSafeDeliveryError(err)
}

// logSafeDeliveryError 去掉错误串中的目标 URL 凭据段与 bot token。
func logSafeDeliveryError(err error) string {
	if err == nil {
		return ""
	}
	var msg string
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if parsed, perr := url.Parse(urlErr.URL); perr == nil {
			parsed.User = nil
			parsed.RawQuery = ""
			parsed.Path = ""
			parsed.RawPath = ""
			parsed.Fragment = ""
			// url.URL.Redacted 已对 userinfo 打码；此处再显式置空确保 path/query 一并去除。
			msg = fmt.Sprintf("%s %s: %v", urlErr.Op, parsed.Redacted(), urlErr.Err)
		} else {
			msg = urlErr.Error()
		}
	} else {
		msg = err.Error()
	}
	return telegramBotTokenRegex.ReplaceAllString(msg, "[REDACTED_BOT_TOKEN]")
}

func validateWebhookURL(raw string, allowPrivate bool) error {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("invalid_webhook_url")
	}
	host := u.Hostname()
	lower := strings.ToLower(host)
	if isMetadataHost(host) || isLocalHostName(host) || strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") {
		return fmt.Errorf("ssrf_blocked")
	}
	if allowPrivate {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return fmt.Errorf("private_target_blocked")
		}
		return nil
	}
	// 解析主机名，拦截解析到私网/链路本地的目标。
	addrs, err := net.LookupIP(host)
	if err != nil {
		// 无法解析时拒绝，避免把判断推迟到连接阶段。
		return fmt.Errorf("webhook_dns_lookup_failed")
	}
	if len(addrs) == 0 {
		return fmt.Errorf("webhook_dns_lookup_failed")
	}
	for _, ip := range addrs {
		if isBlockedIP(ip) {
			return fmt.Errorf("private_target_blocked")
		}
	}
	return nil
}

// isMetadataHost 判定云元数据服务地址：这类目标在任何 allow_private 配置下都必须拒绝。
func isMetadataHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "metadata.google.internal", "metadata", "169.254.169.254", "100.100.100.200":
		return true
	}
	return false
}

// isLocalHostName 判定本机主机名（不做 DNS 解析）；这类目标同样不受 allow_private 影响。
func isLocalHostName(host string) bool {
	lower := strings.ToLower(strings.TrimSpace(host))
	return lower == "localhost" || strings.HasPrefix(lower, "localhost.")
}

// isPrivateTargetHost 判定目标主机是否指向本机/私网/链路本地地址（不做 DNS 解析），
// 供渠道诊断与投递前校验共用同一判定口径。
func isPrivateTargetHost(host string) bool {
	lower := strings.ToLower(strings.TrimSpace(host))
	if isMetadataHost(lower) || isLocalHostName(lower) || strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") {
		return true
	}
	if ip := net.ParseIP(lower); ip != nil {
		return isBlockedIP(ip)
	}
	return false
}

func isCloudMetadataIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		// AWS/GCP/Azure link-local metadata (169.254.0.0/16) 与阿里云 metadata (100.100.100.200)。
		if v4[0] == 169 && v4[1] == 254 {
			return true
		}
		if v4[0] == 100 && v4[1] == 100 && v4[2] == 100 && v4[3] == 200 {
			return true
		}
		return false
	}
	return ip.Equal(net.ParseIP("fd00:ec2::254"))
}

func isBlockedIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	return isCloudMetadataIP(ip)
}

func isBlockedIPWithPrivate(ip net.IP, allowPrivate bool) bool {
	if allowPrivate {
		if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
			return true
		}
		return isCloudMetadataIP(ip)
	}
	return isBlockedIP(ip)
}

// newSafeHTTPClient 禁止跟随重定向，并在拨号时 pin 到校验过的公网 IP，降低 DNS rebinding 风险。
func newSafeHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			allowPrivate := isAllowPrivate(ctx)
			// 字面量 IP：直接二次校验。
			if ip := net.ParseIP(host); ip != nil {
				if isBlockedIPWithPrivate(ip, allowPrivate) {
					return nil, fmt.Errorf("private_target_blocked")
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("webhook_dns_lookup_failed: %w", err)
			}
			var last error
			for _, a := range addrs {
				if isBlockedIPWithPrivate(a.IP, allowPrivate) {
					last = fmt.Errorf("private_target_blocked")
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				last = err
			}
			if last == nil {
				last = fmt.Errorf("webhook_dns_lookup_failed")
			}
			return nil, last
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// 禁止跟随重定向，避免 30x 跳到内网/元数据地址绕过 SSRF 检查。
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
