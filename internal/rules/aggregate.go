package rules

import (
	"context"
	"encoding/json"
	"errors"
	htmlpkg "html"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/jev"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

// Aggregator 同仓同类事件短时合并，抑制通知风暴。
type Aggregator struct {
	Store          store.Store
	Window         time.Duration
	BurstThreshold int
	BurstWindow    time.Duration
	// AI 可选；flush 单事件回放时透传给 Engine 供安全告警分诊。
	AI *ai.Client
	// Logger 可选；透传给 Engine 供分诊参与度留痕。
	Logger *slog.Logger
	// GitHub 可选；透传给 Engine 供拉取 CI 失败 Job/步骤。
	GitHub *githubx.AppClient
	// JevClient 可选；判别式决策引擎客户端。
	JevClient jev.Client
	// JevConfig 判别式决策引擎配置。
	JevConfig config.JevConfig
	// JevRuntime 可选；动态运行时配置与客户端提供者。
	JevRuntime *jev.RuntimeConfig

	mu sync.Mutex
	// key: repoID|category
	buckets map[string]*aggBucket
	// flushing retains completion callbacks while a detached bucket writes to Outbox.
	flushing map[string]*aggBucket
	// burst: repoID|category -> 滑动窗口内的事件时间戳
	bursts map[string][]time.Time
	// burstNotified: repoID|category -> 最近一次已投递超频摘要的时间桶。
	// 同桶内后续超频事件只计入窗口计数，不再重复写库与留痕。
	burstNotified map[string]int64
}

func (a *Aggregator) resolveJev() (jev.Client, config.JevConfig) {
	if a != nil && a.JevRuntime != nil {
		return a.JevRuntime.Client("notification"), a.JevRuntime.Snapshot()
	}
	if a != nil {
		return a.JevClient, a.JevConfig
	}
	return nil, config.JevConfig{}
}

type aggBucket struct {
	category string
	repoID   string
	repoName string
	events   []*store.Event
	prepared []preparedEvent
	timer    *time.Timer
	complete []func(error)
}

func (b *aggBucket) preparedItems() []preparedEvent {
	if b == nil {
		return nil
	}
	if len(b.prepared) > 0 {
		return b.prepared
	}
	var res []preparedEvent
	for _, ev := range b.events {
		if ev != nil {
			res = append(res, preparedEvent{
				Result:        normalizer.Result{Event: ev},
				InferredEvent: ev,
				Channels:      nil,
			})
		}
	}
	return res
}

// NewAggregator 创建聚合器。
func NewAggregator(st store.Store, window time.Duration, burstThreshold int, burstWindow time.Duration) *Aggregator {
	if window <= 0 {
		window = 60 * time.Second
	}
	if burstThreshold <= 0 {
		burstThreshold = 15
	}
	if burstWindow <= 0 {
		burstWindow = 5 * time.Minute
	}
	return &Aggregator{
		Store: st, Window: window, BurstThreshold: burstThreshold, BurstWindow: burstWindow,
		buckets: make(map[string]*aggBucket), bursts: make(map[string][]time.Time),
		burstNotified: make(map[string]int64),
		flushing:      make(map[string]*aggBucket),
	}
}

// FlushAll 立即清空并提交所有暂存中的聚合桶（如优雅停机或即时刷新）。
// 共享调用方传入的预算上下文；外部汇总受阻时会回退为普通 Outbox 入队，避免停机丢通知。
func (a *Aggregator) FlushAll(ctx context.Context) error {
	if a == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	keys := make([]string, 0, len(a.buckets))
	for k, b := range a.buckets {
		if b.timer != nil {
			b.timer.Stop()
		}
		keys = append(keys, k)
	}
	a.mu.Unlock()
	var firstErr error
	for _, k := range keys {
		if err := a.flushWithContext(ctx, k, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ReloadFrom 从 system_settings 热加载聚合参数；未设置或非法的键保留当前值。
// 管理台修改 notify.* 后调用，参数即时生效而无需重启。
func (a *Aggregator) ReloadFrom(ctx context.Context) error {
	if a == nil || a.Store == nil {
		return nil
	}
	window, err1 := readPositiveIntSetting(ctx, a.Store, "notify.aggregate_window_sec")
	threshold, err2 := readPositiveIntSetting(ctx, a.Store, "notify.burst_threshold")
	burstWindow, err3 := readPositiveIntSetting(ctx, a.Store, "notify.burst_window_sec")
	if err := errors.Join(err1, err2, err3); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if window > 0 {
		a.Window = time.Duration(window) * time.Second
	}
	if threshold > 0 {
		a.BurstThreshold = threshold
	}
	if burstWindow > 0 {
		a.BurstWindow = time.Duration(burstWindow) * time.Second
	}
	return nil
}

// readPositiveIntSetting 读取整型设置；键不存在、JSON 类型错误或数值非法时返回 0（不算错误）。
// 仅真实 DB 错误上抛：三个键都未设置是常态（默认实例），此前把 ErrNotFound 透传导致
// 设置页保存任意设置都打「aggregator reload failed」假 Warn。
func readPositiveIntSetting(ctx context.Context, st store.Store, key string) (int, error) {
	if st == nil {
		return 0, nil
	}
	row, err := st.Settings().Get(ctx, key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, nil
		}
		return 0, err
	}
	var v float64
	if err := json.Unmarshal(row.ValueJSON, &v); err != nil {
		return 0, nil
	}
	n, ok := store.CoerceInt(v)
	if !ok || n <= 0 {
		return 0, nil
	}
	return n, nil
}

func categoryOf(ev *store.Event) string {
	switch ev.Kind {
	case store.AlertKindDependabot, store.AlertKindCodeScanning, store.AlertKindSecretScanning:
		return "security"
	case store.WorkflowRunKind:
		return "actions"
	case store.WorkItemKindIssue:
		return "issue"
	case store.WorkItemKindPR:
		return "pr"
	default:
		return "other"
	}
}

// Evaluate 带聚合的通知决策。
func (a *Aggregator) Evaluate(ctx context.Context, res normalizer.Result, repoFullName string) error {
	_, err := a.EvaluateWithCompletion(ctx, res, repoFullName, nil)
	return err
}

// EvaluateWithCompletion reports the Outbox enqueue result via complete when deferred is true.
// Synchronous decisions return directly without calling complete.
func (a *Aggregator) EvaluateWithCompletion(ctx context.Context, res normalizer.Result, repoFullName string, complete func(error)) (deferred bool, err error) {
	if a == nil || a.Store == nil {
		return false, errors.New("rules: aggregator store is required")
	}
	if res.Event == nil || res.SuppressNotify || res.Event.SuppressNotification {
		return false, nil
	}
	// 能力开关兜底：全局 + 仓库级；聚合窗口期间开关变化也不能漏拦。
	if !allowsEventKind(ctx, a.Store, res.Repository, res.Event.Kind) {
		return false, nil
	}
	if !shouldNotifyRealtime(res.Event) {
		return false, nil
	}

	// 锁外统一准备通知：静态预检、Jev 裁决、active 抑制落库与路由
	jevClient, jevCfg := a.resolveJev()
	prep, err := PrepareNotification(ctx, res, repoFullName, jevClient, jevCfg, a.Store, a.Logger)
	if err != nil {
		return false, err
	}
	// Suppress 则不计 burst、不入桶
	if prep.Suppressed {
		if a.Logger != nil {
			a.Logger.Debug("notification suppressed by jev in aggregator",
				"event_id", res.Event.ID, "kind", res.Event.Kind, "repo", repoFullName)
		}
		return false, nil
	}

	ev := prep.InferredEvent
	if ev == nil {
		ev = res.Event
	}

	repoID := ""
	if ev.RepositoryID != nil {
		repoID = *ev.RepositoryID
	}
	cat := categoryOf(ev)
	scope := repoID
	if scope == "" {
		scope = repoFullName
	}
	key := scope + "|" + cat

	a.mu.Lock()
	if active := a.flushing[ev.ID]; active != nil && ev.ID != "" {
		if complete != nil {
			active.complete = append(active.complete, complete)
		}
		a.mu.Unlock()
		return complete != nil, nil
	}
	b, ok := a.buckets[key]
	if ok && ev.ID != "" && slices.ContainsFunc(b.events, func(event *store.Event) bool { return event.ID == ev.ID }) {
		if complete != nil {
			b.complete = append(b.complete, complete)
		}
		a.mu.Unlock()
		return complete != nil, nil
	}
	now := time.Now()
	times := a.bursts[key]
	filtered := times[:0]
	for _, t := range times {
		if now.Sub(t) <= a.BurstWindow {
			filtered = append(filtered, t)
		}
	}
	if len(prep.Channels) > 0 {
		filtered = append(filtered, now)
	}
	a.bursts[key] = filtered
	if len(a.bursts) > 100 {
		for k, ts := range a.bursts {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > a.BurstWindow {
				delete(a.bursts, k)
				delete(a.burstNotified, k)
			}
		}
	}
	if len(filtered) > a.BurstThreshold {
		if len(prep.Channels) == 0 {
			a.mu.Unlock()
			return false, nil
		}
		bucket := timeBucket(now.UTC(), a.BurstWindow)
		if a.burstNotified[key] == bucket {
			a.mu.Unlock()
			return false, nil
		}
		a.burstNotified[key] = bucket
		sample := ev
		targetChannels := prep.Channels
		title := "⚠️ 通知频率超限"
		if repoFullName != "" {
			title = "⚠️ 通知频率超限：" + repoFullName
		}
		eventsInWindow := len(filtered)
		a.mu.Unlock()
		enqueued, skipReason, err := a.enqueueBurstSummary(ctx, repoID, repoFullName, cat, title, sample, targetChannels...)
		if err != nil {
			a.mu.Lock()
			if a.burstNotified[key] == bucket {
				delete(a.burstNotified, key)
			}
			a.mu.Unlock()
			return false, err
		}
		if a.Logger != nil {
			if enqueued {
				a.Logger.Warn("burst summary enqueued",
					"repo", repoFullName, "category", cat, "events_in_window", eventsInWindow)
			} else {
				a.Logger.Warn("burst summary skipped",
					"repo", repoFullName, "category", cat, "events_in_window", eventsInWindow,
					"reason", skipReason)
			}
		}
		return false, nil
	}

	if !ok {
		b = &aggBucket{
			category: cat,
			repoID:   repoID,
			repoName: repoFullName,
			events:   []*store.Event{ev},
			prepared: []preparedEvent{prep},
		}
		if complete != nil {
			b.complete = append(b.complete, complete)
		}
		a.buckets[key] = b
		bucketRef := b
		b.timer = time.AfterFunc(a.Window, func() {
			a.flush(key, bucketRef)
		})
		a.mu.Unlock()
		return complete != nil, nil
	}
	b.events = append(b.events, ev)
	b.prepared = append(b.prepared, prep)
	if complete != nil {
		b.complete = append(b.complete, complete)
	}
	const maxBucketBatch = 15
	shouldEarlyFlush := len(b.prepared) >= maxBucketBatch
	if shouldEarlyFlush && b.timer != nil {
		b.timer.Stop()
	}
	bucketRef := b
	a.mu.Unlock()
	if shouldEarlyFlush {
		go a.flush(key, bucketRef)
	}
	return complete != nil, nil
}

// flushBudget 为各条新 Issue 保留完整的 AI 请求时间，并给发件箱写入留出余量。
func (a *Aggregator) flushBudget(items []preparedEvent) time.Duration {
	const (
		minBudget = 30 * time.Second
		margin    = 10 * time.Second
	)
	if a.AI != nil {
		requests := 0
		if len(items) > 1 && a.AI.IsIssueTriageEnabled() {
			for _, item := range items {
				ev := item.Result.Event
				if ev != nil && ev.Kind == store.WorkItemKindIssue && ev.Action == "opened" && len(item.Channels) > 0 {
					requests++
				}
			}
		}
		if budget := a.AI.EffectiveTimeout()*time.Duration(max(requests, 1)) + margin; budget > minBudget {
			return budget
		}
	}
	return minBudget
}

func (a *Aggregator) flush(key string, expect *aggBucket) {
	_ = a.flushWithContext(context.Background(), key, expect)
}

func (a *Aggregator) flushWithContext(parentCtx context.Context, key string, expect *aggBucket) (err error) {
	a.mu.Lock()
	b, ok := a.buckets[key]
	if !ok || (expect != nil && b != expect) {
		a.mu.Unlock()
		return nil
	}
	delete(a.buckets, key)
	for _, event := range b.events {
		if event.ID != "" {
			a.flushing[event.ID] = b
		}
	}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		for _, event := range b.events {
			delete(a.flushing, event.ID)
		}
		callbacks := b.complete
		a.mu.Unlock()
		for _, complete := range callbacks {
			complete(err)
		}
	}()

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	items := b.preparedItems()
	ctx, cancel := context.WithTimeout(parentCtx, a.flushBudget(items))
	defer cancel()
	if len(items) == 1 {
		eng := &Engine{
			Store:      a.Store,
			AI:         a.AI,
			Logger:     a.Logger,
			GitHub:     a.GitHub,
			JevClient:  a.JevClient,
			JevConfig:  a.JevConfig,
			JevRuntime: a.JevRuntime,
		}
		if err := eng.evaluatePrepared(ctx, items[0], b.repoName); err != nil {
			if a.Logger != nil {
				a.Logger.Warn("aggregate flush evaluate failed",
					"repo", b.repoName, "category", b.category, "events", len(items), "error_code", "aggregate_flush_failed", "error", err.Error())
			}
			return err
		}
		return nil
	}
	if a.Logger != nil {
		a.Logger.Debug("aggregate flushed",
			"repo", b.repoName, "category", b.category, "events", len(items))
	}
	if err := a.enqueueMerged(ctx, b); err != nil {
		if a.Logger != nil {
			a.Logger.Warn("aggregate flush enqueue failed",
				"repo", b.repoName, "category", b.category, "events", len(items), "error_code", "aggregate_flush_failed", "error", err.Error())
		}
		return err
	}
	return nil
}

func outboxPersistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx != nil && ctx.Err() == nil {
		return ctx, func() {}
	}
	base := context.Background()
	if ctx != nil {
		base = context.WithoutCancel(ctx)
	}
	return context.WithTimeout(base, 5*time.Second)
}

// enqueueMerged 按渠道订阅过滤桶内事件子集，逐渠道构建合并消息。
func (a *Aggregator) enqueueMerged(ctx context.Context, b *aggBucket) error {
	readCtx, readCancel := outboxPersistContext(ctx)
	defer readCancel()
	channels, err := a.Store.Channels().List(readCtx)
	if err != nil {
		return err
	}
	features := store.LoadFeatureFlags(readCtx, a.Store.Settings())
	isMuted, muteReason := CheckEmergencyMute(readCtx, a.Store, b.repoID)
	var repo *store.Repository
	if b.repoID != "" {
		current, err := a.Store.Repositories().Get(readCtx, b.repoID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil {
			repo = &current
		}
	}
	a.mu.Lock()
	bucket := timeBucket(time.Now().UTC(), a.Window)
	a.mu.Unlock()
	idScope := b.repoID
	if idScope == "" {
		idScope = b.repoName
	}
	items := b.preparedItems()
	eng := &Engine{Store: a.Store, AI: a.AI, Logger: a.Logger, GitHub: a.GitHub}
	triaged := make(map[string]string)
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		sub := make([]*store.Event, 0, len(items))
		eventIDs := make([]string, 0, len(items))
		for _, p := range items {
			ev := p.InferredEvent
			if ev == nil {
				ev = p.Result.Event
			}
			if ev == nil {
				continue
			}
			if !features.AllowsKind(ev.Kind) || !store.RepoAllowsKind(repo, ev.Kind) || !matchesAggregateChannel(ch, ev, b.repoName) {
				continue
			}
			if repo != nil {
				module := store.ModuleForKind(ev.Kind)
				if module != "" && !store.RepositoryAllowsModule(readCtx, a.Store, *repo, module) {
					continue
				}
			}
			if len(b.prepared) > 0 {
				matched := false
				for _, pch := range p.Channels {
					if pch.ID == ch.ID {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
			if ev.ID != "" {
				covered, err := a.Store.Outbox().CoversEvent(readCtx, ev.ID, ch.ID)
				if err != nil {
					return err
				}
				if covered {
					continue
				}
			}
			sub = append(sub, ev)
			eventIDs = append(eventIDs, ev.ID)
		}
		if len(sub) == 0 {
			continue
		}
		title, body := renderMergedMessage(b.repoName, b.category, sub, time.Now().UTC())
		slices.Sort(eventIDs)
		idem := idempotencyKey(ch.ID, idScope, "agg|"+b.category+"|"+strings.Join(eventIDs, ","))
		eventID := sub[0].ID
		nextAttempt := time.Now().UTC()
		action, resumeAt := DecideQuietHoursForEvents(ch, sub, nextAttempt)
		channelBody := body
		if action == ActionDeferQuietHours {
			nextAttempt = resumeAt
			channelBody = channelBody + "\n<i>🌙 免打扰时段暂存，送达时刻 " + resumeAt.Format("15:04") + "</i>"
		}
		if !isMuted && b.category == "issue" && a.AI != nil && a.AI.IsIssueTriageEnabled() {
			channelBody = appendAggregateIssueTriage(ctx, eng, channelBody, b.repoName, ch, sub, triaged)
		}
		var aggURL string
		if b.repoName != "" {
			aggURL = "https://github.com/" + b.repoName
			switch b.category {
			case "pull_request", "pr":
				aggURL += "/pulls"
			case "issue":
				aggURL += "/issues"
			case "workflow", "actions":
				aggURL += "/actions"
			case "release":
				aggURL += "/releases"
			case "security":
				aggURL += "/security"
			}
		}
		bodyJSON := map[string]any{"aggregate": true, "repository": b.repoName, "count": len(sub), "category": b.category, "bucket": bucket, "event_ids": eventIDs}
		status, suppressedReason := aggregateMuteStatus(isMuted, muteReason, bodyJSON)
		writeCtx, writeCancel := outboxPersistContext(ctx)
		_, err := enqueueMonitorOutbox(writeCtx, a.Store, sub[0], nil, store.NotificationOutbox{
			ID: ulid.Make().String(), ChannelID: ch.ID, EventID: &eventID,
			AggregateKey: idScope + "|" + b.category, IdempotencyKey: idem,
			Status: status, SuppressedReason: suppressedReason, NextAttemptAt: nextAttempt,
			Title: title, BodyText: channelBody, ParseMode: "HTML",
			HTMLURL:  aggURL,
			BodyJSON: bodyJSON,
		})
		writeCancel()
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				if a.Logger != nil {
					a.Logger.Warn("aggregate enqueue conflict",
						"repo", b.repoName, "category", b.category, "channel_id", ch.ID,
						"events", len(sub), "reason", "idempotency_conflict")
				}
				continue
			}
			return err
		}
	}
	return nil
}

func appendAggregateIssueTriage(ctx context.Context, eng *Engine, body, repoName string, ch store.NotificationChannel, events []*store.Event, triaged map[string]string) string {
	var out strings.Builder
	out.WriteString(body)
	for _, ev := range events {
		if ev.Action != "opened" {
			continue
		}
		analysis, ok := triaged[ev.ID]
		if !ok {
			if ctx.Err() != nil {
				break
			}
			analysis, _ = eng.issueAnalysis(ctx, ev, repoName, []store.NotificationChannel{ch})
			triaged[ev.ID] = analysis
		}
		if analysis != "" {
			out.WriteString("\n────────────────\n🤖 Issue 智能分析与回复建议")
			if ev.SubjectNumber != nil {
				out.WriteString(" #" + strconv.FormatInt(*ev.SubjectNumber, 10))
			}
			out.WriteString("\n" + htmlpkg.EscapeString(analysis))
		}
	}
	return out.String()
}

func matchesAggregateChannel(ch store.NotificationChannel, ev *store.Event, repoName string) bool {
	return ch.Enabled && ch.AcceptsKind(ev.Kind) && !ShouldSuppressBotEvent(ch, ev) &&
		MatchChannelFilter(ch, ev, repoName, ExtractEventBranch(ev))
}

func aggregateMuteStatus(muted bool, reason string, bodyJSON map[string]any) (status, suppressedReason string) {
	if !muted {
		return store.OutboxPending, ""
	}
	bodyJSON["mute_reason"] = reason
	bodyJSON["mute_reason_code"] = "emergency_mute"
	return store.OutboxSuppressed, "emergency_mute"
}

// renderMergedMessage 由事件子集构建合并标题与正文（对 Telegram HTML 做转义）。
// windowEnd 为合并窗口结束时刻，正文标注批次时间便于用户判断通知对应的窗口。
func renderMergedMessage(repoName, category string, events []*store.Event, windowEnd time.Time) (string, string) {
	categoryCN := categoryDisplayName(category)
	// 「已聚合」而非「已合并」：避免与 PR 的「已合并」状态语义混淆
	//（同一条通知里既可能包含已合并的 PR，也可能表示本通知是聚合产物）。
	var statusSuffix string
	if len(events) > 0 {
		allSame := true
		firstEmoji, firstLabel := statusDisplay(events[0])
		for _, ev := range events[1:] {
			_, label := statusDisplay(ev)
			if label != firstLabel {
				allSame = false
				break
			}
		}
		if allSame {
			statusSuffix = " " + firstEmoji + " [" + firstLabel + "]"
		}
	}
	var botBadge string
	if len(events) > 0 {
		allRenovate := true
		allDependabot := true
		for _, ev := range events {
			tLower := strings.ToLower(ev.Title)
			aLower := strings.ToLower(ev.Actor)
			if !strings.Contains(tLower, "renovate") && !strings.Contains(aLower, "renovate") {
				allRenovate = false
			}
			if !strings.Contains(tLower, "dependabot") && !strings.Contains(aLower, "dependabot") {
				allDependabot = false
			}
		}
		if allRenovate {
			botBadge = " · 📦 Renovate"
		} else if allDependabot {
			botBadge = " · 🤖 Dependabot"
		}
	}
	title := "📋 " + repoName + "：" + categoryCN + botBadge + statusSuffix + " × " + strconv.Itoa(len(events)) + "（已聚合）"
	var body strings.Builder
	body.WriteString("<b>" + htmlpkg.EscapeString(title) + "</b>\n")
	body.WriteString("────────────────\n")
	maxSamples := 8
	for i, ev := range events {
		if i >= maxSamples {
			body.WriteString("…另有 " + strconv.Itoa(len(events)-maxSamples) + " 条\n")
			break
		}
		statusEmoji, statusLabel := statusDisplay(ev)
		numStr := ""
		if ev.SubjectNumber != nil {
			rawNum := "#" + strconv.FormatInt(*ev.SubjectNumber, 10)
			if ev.HTMLURL != "" {
				numStr = `<a href="` + htmlpkg.EscapeString(ev.HTMLURL) + `">` + rawNum + `</a> `
			} else {
				numStr = `<code>` + rawNum + `</code> `
			}
		}
		// 状态中文加粗置前，编号加超链接或等宽，富文本排版更清晰易读。
		body.WriteString(statusEmoji + " <b>[" + htmlpkg.EscapeString(statusLabel) + "]</b> " + numStr + htmlpkg.EscapeString(ev.Title) + "\n")
	}
	if !windowEnd.IsZero() {
		body.WriteString("────────────────\n")
		body.WriteString("<i>⏰ 时间：" + windowEnd.UTC().Format("2006-01-02 15:04 UTC") + "</i>\n")
	}
	return title, body.String()
}

// enqueueBurstSummary 写入超频摘要；返回是否真正落库，以及未落库的原因
// （`no_channel` 无接收渠道，`duplicate` 同渠道同时间桶已被幂等收敛）。
// 调用方据此区分「已入队」与「未入队」，避免日志虚报入队次数。
func (a *Aggregator) enqueueBurstSummary(
	ctx context.Context,
	repoID, repoName, cat, title string,
	sample *store.Event,
	targetChannels ...store.NotificationChannel,
) (bool, string, error) {
	channels, err := a.Store.Channels().List(ctx)
	if err != nil {
		return false, "", err
	}
	activeMap := make(map[string]store.NotificationChannel, len(channels))
	for _, ch := range channels {
		if matchesAggregateChannel(ch, sample, repoName) {
			activeMap[ch.ID] = ch
		}
	}
	var eligibleChannels []store.NotificationChannel
	if len(targetChannels) > 0 {
		for _, tch := range targetChannels {
			if ch, ok := activeMap[tch.ID]; ok {
				eligibleChannels = append(eligibleChannels, ch)
			}
		}
	} else {
		for _, ch := range activeMap {
			eligibleChannels = append(eligibleChannels, ch)
		}
	}

	a.mu.Lock()
	bucket := timeBucket(time.Now().UTC(), a.BurstWindow)
	a.mu.Unlock()
	categoryCN := categoryDisplayName(cat)
	now := time.Now().UTC()
	safeTitle := htmlpkg.EscapeString(title)
	safeRepo := htmlpkg.EscapeString(repoName)
	safeCat := htmlpkg.EscapeString(categoryCN)
	body := "<b>" + safeTitle + "</b>\n────────────────\n" +
		"📦 仓库：<code>" + safeRepo + "</code>\n" +
		"📋 类型：" + safeCat + "\n" +
		"⚠️ <b>已触发短时事件风暴保护（限流收敛）</b>\n" +
		"<blockquote expandable>\n" +
		"<b>🛡️ 防风暴熔断机制已生效</b>\n" +
		"为避免通知通道被突发高频事件刷屏，当前窗口内的同类事件已自动降级，完整动态请登录仪表盘查看。\n" +
		"</blockquote>\n" +
		"<i>⏰ 时间：" + now.Format("2006-01-02 15:04 UTC") + "</i>"
	burstURL := sample.HTMLURL
	if burstURL == "" && repoName != "" {
		burstURL = "https://github.com/" + repoName
	}
	enqueued := false
	duplicate := false
	isMuted, muteReason := CheckEmergencyMute(ctx, a.Store, repoID)
	for _, ch := range eligibleChannels {
		idScope := repoID
		if idScope == "" {
			idScope = repoName
		}
		variant := "burst|" + idScope + "|" + cat + "|" + strconv.FormatInt(bucket, 10)
		idem := idempotencyKey(ch.ID, idScope, variant)
		eid := sample.ID
		nextAttempt := time.Now().UTC()
		action, resumeAt := DecideQuietHours(ch, sample, nextAttempt)
		if action == ActionDeferQuietHours {
			nextAttempt = resumeAt
		}
		bodyJSON := map[string]any{"repository": repoName}
		status, suppressedReason := aggregateMuteStatus(isMuted, muteReason, bodyJSON)
		writeCtx, writeCancel := outboxPersistContext(ctx)
		_, err := enqueueMonitorOutbox(writeCtx, a.Store, sample, nil, store.NotificationOutbox{
			ID: ulid.Make().String(), ChannelID: ch.ID, EventID: &eid,
			AggregateKey: idScope + "|burst", IdempotencyKey: idem,
			Status: status, SuppressedReason: suppressedReason, NextAttemptAt: nextAttempt,
			Title: title, BodyText: body, ParseMode: "HTML",
			HTMLURL:  burstURL,
			BodyJSON: bodyJSON,
		})
		writeCancel()
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				duplicate = true
				continue
			}
			return false, "", err
		}
		enqueued = true
	}
	switch {
	case enqueued:
		return true, "", nil
	case duplicate:
		return false, "duplicate", nil
	default:
		return false, "no_channel", nil
	}
}

// timeBucket 将时间对齐到窗口边界，供多实例 Outbox 幂等键使用。
func timeBucket(t time.Time, window time.Duration) int64 {
	if window <= 0 {
		window = 60 * time.Second
	}
	// 亚秒窗口按毫秒对齐，避免 int64(window/time.Second)==0 除零。
	if window < time.Second {
		ms := window.Milliseconds()
		if ms <= 0 {
			ms = 1
		}
		return t.UnixMilli() / ms
	}
	sec := int64(window / time.Second)
	if sec <= 0 {
		sec = 1
	}
	return t.Unix() / sec
}

// categoryDisplayName 返回类别的显示名（与前端标签一致）。
func categoryDisplayName(cat string) string {
	switch cat {
	case "security":
		return "安全告警"
	case "actions":
		return "Actions"
	case "issue":
		return "Issue"
	case "pr":
		return "PR"
	default:
		return cat
	}
}
