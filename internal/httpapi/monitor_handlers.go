package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/notify"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/syncx"
	"github.com/Silentely/Repo-Sentinel/internal/webhooksvc"
	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"
)

func (s *server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	stats, err := s.dependencies.Store.Dashboard(r.Context())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// handleStarTrend 返回 star 总数按日趋势：days 支持 7/30/90/0（0=全部），非法或缺省回退 30。
func (s *server) handleStarTrend(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	days := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && (v == 7 || v == 30 || v == 90 || v == 0) {
			days = v
		}
	}
	items, err := s.dependencies.Store.StarTrend(r.Context(), days)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// writeListResponse 输出统一分页列表响应，五个列表端点共用同一结构。
func writeListResponse[T any](w http.ResponseWriter, items []T, page store.PageResult) {
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "page": page.Page, "per_page": page.PerPage, "total": page.Total})
}

func (s *server) handleListRepositories(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.Kind = queryTrimmed(q, "type")
	items, page, err := s.dependencies.Store.Repositories().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeListResponse(w, items, page)
}

// externalRepositoryResponse 是「添加外部公开仓库」的统一响应体：内嵌仓库字段，
// already_registered 仅在命中已有外部仓（幂等分支，HTTP 200）时为 true。
// 该分支不进入基线同步，前端据此区分「已在列表中」与「新登记」两种提示。
type externalRepositoryResponse struct {
	store.Repository
	AlreadyRegistered bool `json:"already_registered,omitempty"`
}

func (s *server) handleAddExternalRepository(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FullName string `json:"full_name"`
	}
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	fullName := strings.Trim(strings.TrimSpace(body.FullName), "/")
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "full_name"})
		return
	}
	// 查重先于上限判定：已登记的仓库不该因为列表满而被拒，否则重复提交已存在的
	// 外部仓会拿到 409 external_repo_limit，与幂等语义矛盾。
	// 「添加外部公开仓库」只应把 App 未安装的公开仓纳入匿名轮询；对已是安装仓的
	// full_name 直接覆写会把它改判为 external_public、重置同步状态并抹掉私有标记，
	// 该行随即退出安装对账，私有仓再被匿名轮询 404 钉成 unavailable 而永久跳过。
	if existing, err := s.dependencies.Store.Repositories().GetByFullName(r.Context(), fullName); err == nil {
		if existing.Type == store.RepositoryTypeInstallation {
			s.writeAPIError(w, r, http.StatusConflict, errorCodeRepositoryTypeConflict, map[string]any{
				"field":         "full_name",
				"existing_type": existing.Type,
			})
			return
		}
		// 已是外部仓：幂等返回既有行，不重复计数、不重置同步状态。
		writeJSON(w, http.StatusOK, externalRepositoryResponse{Repository: existing, AlreadyRegistered: true})
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.writeMappedError(w, r, err)
		return
	}
	count, err := s.dependencies.Store.Repositories().CountByType(r.Context(), store.RepositoryTypeExternal)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if count >= store.MaxExternalRepositories {
		s.writeAPIError(w, r, http.StatusConflict, errorCodeExternalRepoLimit, nil)
		return
	}
	now := time.Now().UTC()
	repo, err := s.dependencies.Store.Repositories().Upsert(r.Context(), store.Repository{
		ID: ulid.Make().String(), Type: store.RepositoryTypeExternal, SyncStatus: store.SyncStatusBaseline,
		Owner: parts[0], Name: parts[1], FullName: fullName,
		HTMLURL: "https://github.com/" + fullName, BaselineStartedAt: &now,
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, externalRepositoryResponse{Repository: repo})
}

func (s *server) handleActivateRepository(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	repo, err := s.dependencies.Store.Repositories().Get(r.Context(), id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	// 单次 Upsert 写回状态与基线结束时间：Upsert 已会写 SyncStatus，
	// 无需先 UpdateSyncStatus 再 Get 再 Upsert 的三步冗余写。
	now := time.Now().UTC()
	repo.BaselineFinishedAt = &now
	repo.SyncStatus = store.SyncStatusActive
	repo, err = s.dependencies.Store.Repositories().Upsert(r.Context(), repo)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if session, ok := sessionFromContext(r.Context()); ok && s.dependencies.Store != nil {
		s.appendAudit(r.Context(), store.AuditLog{
			ID:           ulid.Make().String(),
			Action:       "repository.activate",
			ActorType:    "admin",
			ActorID:      session.AdminID,
			TargetType:   "repository",
			TargetID:     id,
			MetadataJSON: []byte("{}"),
			IPAddress:    remoteIPFromContext(r.Context()),
			CreatedAt:    time.Now().UTC(),
		})
	}
	writeJSON(w, http.StatusOK, repo)
}

// handleDeleteRepository 彻底删除仓库并级联清理全部关联数据（PR/Issue、事件、告警、快照、
// 游标、待投递通知）。用于 GitHub 侧仓库已删除但 repository.deleted webhook 漏投递
// （或升级前已处理）时的手动收口；删除不可恢复。
func (s *server) handleDeleteRepository(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	if err := s.dependencies.Store.Repositories().DeleteRepository(r.Context(), id); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if session, ok := sessionFromContext(r.Context()); ok && s.dependencies.Store != nil {
		s.appendAudit(r.Context(), store.AuditLog{
			ID:           ulid.Make().String(),
			Action:       "repository.delete",
			ActorType:    "admin",
			ActorID:      session.AdminID,
			TargetType:   "repository",
			TargetID:     id,
			MetadataJSON: json.RawMessage(`{}`),
			IPAddress:    remoteIPFromContext(r.Context()),
			CreatedAt:    time.Now().UTC(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "repository_id": id})
}

func (s *server) handleUpdateRepositorySettings(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	var body store.RepositorySettings
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	if err := s.dependencies.Store.Repositories().UpdateSettings(r.Context(), id, body); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if session, ok := sessionFromContext(r.Context()); ok && s.dependencies.Store != nil {
		s.appendAudit(r.Context(), store.AuditLog{
			ID:           ulid.Make().String(),
			Action:       "repository.update_settings",
			ActorType:    "admin",
			ActorID:      session.AdminID,
			TargetType:   "repository",
			TargetID:     id,
			MetadataJSON: []byte("{}"),
			IPAddress:    remoteIPFromContext(r.Context()),
			CreatedAt:    time.Now().UTC(),
		})
	}
	repo, err := s.dependencies.Store.Repositories().Get(r.Context(), id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, repo)
}

func (s *server) handleListWorkItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.Kind = queryTrimmed(q, "kind")
	f.State = queryTrimmed(q, "state")
	f.RepositoryID = queryTrimmed(q, "repository_id")
	// PR 维度过滤下沉到 SQL：客户端对首页 50 条二次过滤会导致总数失真。
	f.ReviewDecision = queryTrimmed(q, "review")
	f.CheckStatus = mapCheckStatusParam(q.Get("check"))
	f.Author = queryTrimmed(q, "author")
	f.SearchText = queryTrimmed(q, "search")
	if isBotStr := queryTrimmed(q, "is_bot"); isBotStr != "" {
		if b, err := strconv.ParseBool(isBotStr); err == nil {
			f.AuthorIsBot = &b
		}
	}
	applyIgnoredFilter(&f, q)
	// closed 状态应用系统设置的显示限制，避免历史数据无限增长。
	if f.State == "closed" && f.PerPage == 0 {
		if limit := s.getIntSetting(r.Context(), "display.closed_limit", 20); limit > 0 {
			if limit > 100 {
				limit = 100
			}
			f.PerPage = limit
		}
	}
	items, page, err := s.dependencies.Store.WorkItems().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeListResponse(w, items, page)
}

func (s *server) handleListWorkflowRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.Status = queryTrimmed(q, "conclusion")
	f.RepositoryID = queryTrimmed(q, "repository_id")
	applyIgnoredFilter(&f, q)
	items, page, err := s.dependencies.Store.WorkflowRuns().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeListResponse(w, items, page)
}

func (s *server) handleListSecurityAlerts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.Kind = queryTrimmed(q, "alert_kind")
	f.State = queryTrimmed(q, "state")
	f.RepositoryID = queryTrimmed(q, "repository_id")
	applyIgnoredFilter(&f, q)
	// dismissed/resolved 状态应用显示限制。
	if f.State != "" && f.State != "open" && f.PerPage == 0 {
		if limit := s.getIntSetting(r.Context(), "display.closed_limit", 20); limit > 0 {
			if limit > 100 {
				limit = 100
			}
			f.PerPage = limit
		}
	}
	items, page, err := s.dependencies.Store.SecurityAlerts().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeListResponse(w, items, page)
}

// applyIgnoredFilter 解析 ignored 查询参数：
// - 缺省 / ignored=false：只返回未忽略
// - ignored=true：只返回已忽略
// - ignored=all：返回全部
func applyIgnoredFilter(f *store.ListFilter, q url.Values) {
	switch strings.ToLower(strings.TrimSpace(q.Get("ignored"))) {
	case "true", "1", "yes":
		f.OnlyIgnored = true
	case "all":
		f.IncludeIgnored = true
	}
}

type ignoredBody struct {
	Ignored bool `json:"ignored"`
}

// setResourceIgnored 统一处理本地忽略标记：解析 body → SetIgnored → 回读实体。
// setResourceIgnored 统一处理本地忽略标记：解析 body → SetIgnored → 回读实体。
// onSuccess 可选：写库成功后回调（用于 SSE 广播，让其他标签页实时刷新），nil 表示不广播。
func setResourceIgnored[T any](
	s *server,
	w http.ResponseWriter,
	r *http.Request,
	setFn func(ctx context.Context, id string, ignored bool) error,
	getFn func(ctx context.Context, id string) (T, error),
	onSuccess func(id string),
) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	var body ignoredBody
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	if err := setFn(r.Context(), id, body.Ignored); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if onSuccess != nil {
		onSuccess(id)
	}
	item, err := getFn(r.Context(), id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) handleSetWorkItemIgnored(w http.ResponseWriter, r *http.Request) {
	setResourceIgnored(s, w, r, s.dependencies.Store.WorkItems().SetIgnored, s.dependencies.Store.WorkItems().Get,
		func(id string) { s.broadcastResource("work_items.changed", "work_item", id) })
}

func (s *server) handleDeleteWorkItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	item, err := s.dependencies.Store.WorkItems().Get(r.Context(), id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if err := s.dependencies.Store.WorkItems().DeleteByRepoNumber(r.Context(), item.RepositoryID, item.Number); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	s.broadcastResource("work_items.changed", "work_item", id)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "work_item_id": id})
}

type batchIgnoredBody struct {
	IDs     []string `json:"ids"`
	Ignored bool     `json:"ignored"`
}

func (s *server) handleBatchSetWorkItemIgnored(w http.ResponseWriter, r *http.Request) {
	var body batchIgnoredBody
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	if len(body.IDs) == 0 || len(body.IDs) > 100 {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "ids", "limit": 100})
		return
	}
	ids := make([]string, 0, len(body.IDs))
	seen := make(map[string]struct{}, len(body.IDs))
	for _, rawID := range body.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "ids"})
			return
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}

	// 单事务原子更新：任一 ID 不存在则整体回滚并返回 404，避免分块提交导致的
	// 「部分已忽略 + 响应报错」不一致状态。去重后上限 100 条，事务规模可控。
	ctx := r.Context()
	err := s.dependencies.Store.WithTx(ctx, func(tx store.Store) error {
		for _, id := range ids {
			if err := tx.WorkItems().SetIgnored(ctx, id, body.Ignored); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	s.broadcastResource("work_items.changed", "work_item", ids...)

	writeJSON(w, http.StatusOK, map[string]any{
		"updated_count": len(ids),
		"ignored":       body.Ignored,
	})
}

func (s *server) handleSetWorkflowRunIgnored(w http.ResponseWriter, r *http.Request) {
	setResourceIgnored(s, w, r, s.dependencies.Store.WorkflowRuns().SetIgnored, s.dependencies.Store.WorkflowRuns().Get,
		func(id string) { s.broadcastResource("workflow_runs.changed", "workflow_run", id) })
}

func (s *server) handleSetSecurityAlertIgnored(w http.ResponseWriter, r *http.Request) {
	setResourceIgnored(s, w, r, s.dependencies.Store.SecurityAlerts().SetIgnored, s.dependencies.Store.SecurityAlerts().Get,
		func(id string) { s.broadcastResource("security_alerts.changed", "security_alert", id) })
}

// getIntSetting 读取整数设置，失败时返回默认值（语义与 store.SettingInt 一致）。
func (s *server) getIntSetting(ctx context.Context, key string, defaultVal int) int {
	return store.SettingInt(ctx, s.dependencies.Store.Settings(), key, defaultVal)
}

func (s *server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.Kind = queryTrimmed(q, "kind")
	f.RepositoryID = queryTrimmed(q, "repository_id")
	items, page, err := s.dependencies.Store.Events().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeListResponse(w, items, page)
}

// resolveChannelIDsByType 把 channel_type 过滤参数解析为渠道 ID 集合（列表端点与批量重试共用）。
// 返回空切片表示无任何匹配（调用方按「零结果」处理，不能当「不过滤」）。
func resolveChannelIDsByType(channels []store.NotificationChannel, channelType string) []string {
	ids := make([]string, 0, len(channels))
	for _, ch := range channels {
		if ch.ChannelType == channelType {
			ids = append(ids, ch.ID)
		}
	}
	return ids
}

func (s *server) handleListOutbox(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.Status = queryTrimmed(q, "status")
	channelTypeFilter := queryTrimmed(q, "channel_type")
	// 渠道懒加载：仅 channel_type 过滤（需 ID 集合下沉 SQL 保证分页/total 正确）
	// 与响应类型回填两种场景才需要；无筛选且结果为空时完全跳过查询
	// （渠道 List 本身有短 TTL 缓存，这里省掉缓存未命中时的无谓访问）。
	var channels []store.NotificationChannel
	if channelTypeFilter != "" {
		var chErr error
		channels, chErr = s.dependencies.Store.Channels().List(r.Context())
		if chErr != nil {
			s.writeMappedError(w, r, chErr)
			return
		}
	}
	var ids []string
	if channelTypeFilter != "" {
		ids = make([]string, 0, len(channels))
	}
	for _, ch := range channels {
		if channelTypeFilter != "" && ch.ChannelType == channelTypeFilter {
			ids = append(ids, ch.ID)
		}
	}
	if channelTypeFilter != "" {
		if len(ids) == 0 {
			// 早退分支同样归一化分页参数，保持与其他列表端点响应一致。
			normalized := store.NormalizeListFilter(f)
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "page": normalized.Page, "per_page": normalized.PerPage, "total": 0})
			return
		}
		f.ChannelIDs = ids
	}
	items, page, err := s.dependencies.Store.Outbox().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if channelTypeFilter == "" && len(items) > 0 {
		// 类型回填所需映射在结果非空时才加载。
		var chErr error
		channels, chErr = s.dependencies.Store.Channels().List(r.Context())
		if chErr != nil {
			s.writeMappedError(w, r, chErr)
			return
		}
	}
	chMap := make(map[string]string, len(channels))
	for _, ch := range channels {
		chMap[ch.ID] = ch.ChannelType
	}
	enriched := make([]map[string]any, 0, len(items))
	for _, item := range items {
		entry := map[string]any{
			"id": item.ID, "channel_id": item.ChannelID, "status": item.Status,
			"title": item.Title, "attempt_count": item.AttemptCount,
			"last_error_code": item.LastErrorCode, "html_url": item.HTMLURL,
			"created_at": item.CreatedAt, "updated_at": item.UpdatedAt,
			"channel_type": chMap[item.ChannelID],
			// 正文随列表返回：详情抽屉展示通知内容（管理台内部，不做明文过滤）。
			"body_text":        item.BodyText,
			"error_diagnostic": explainDeliveryErrorCode(item.LastErrorCode),
		}
		// 死信附加归因分类与重试建议：运维可据此区分「配置要修」与「可直接重投」。
		if item.Status == store.OutboxDead {
			category, retryRecommended, hint := notify.ClassifyDeadLetter(item.LastErrorCode)
			entry["failure_category"] = category
			entry["retry_recommended"] = retryRecommended
			entry["retry_hint"] = hint
		}
		enriched = append(enriched, entry)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": enriched, "page": page.Page, "per_page": page.PerPage, "total": page.Total})
}

// explainDeliveryErrorCode 提供人类友好的投递错误诊断释义，辅助运维在控制台一眼定位问题根因。
func explainDeliveryErrorCode(code string) string {
	if code == "" {
		return ""
	}
	// 平台数字错误码（企微/飞书等）走共享转译器，避免同一套码表在两处各写一份。
	for _, channelType := range []string{store.ChannelWeCom, store.ChannelFeishu} {
		if explanation := notify.InterpretPlatformError(channelType, code); explanation.Code != "general" {
			return explanation.Meaning + "；" + explanation.FixGuidance
		}
	}
	switch {
	case strings.Contains(code, "rate_limited"):
		return "触发上游服务端频率限制（429），系统已自动设置退避重试"
	case strings.Contains(code, "client_error_400"):
		return "客户端参数错误（400），请检查 Target 地址、Chat ID 是否正确或机器人是否已加入群组"
	case strings.Contains(code, "client_error_401") || strings.Contains(code, "client_error_403"):
		return "凭证鉴权失败（401/403），Token 或 Webhook 密钥无效或无权限"
	case strings.Contains(code, "client_error_404") || strings.Contains(code, "not_found"):
		return "目标资源不存在（404）或通知渠道配置已丢失"
	case strings.Contains(code, "not_configured"):
		return "通知渠道关键配置缺失（未提供 Token 或目标地址）"
	case strings.Contains(code, "decrypt_secret") || strings.Contains(code, "keyring"):
		return "渠道密文解密失败，请检查 KeyRing 密钥环状态"
	case strings.Contains(code, "timeout"):
		return "网络连接或网关超时，系统已自动排期重试"
	default:
		// 未知原因不透传内部原始错误串，原始码仍在 last_error_code 字段单独返回。
		return "投递未完成：原因未归类，请结合渠道状态与系统日志排查"
	}
}

func queryTrimmed(q url.Values, key string) string {
	return strings.TrimSpace(q.Get(key))
}

func listFilterFromQuery(q url.Values) store.ListFilter {
	page, _ := strconv.Atoi(strings.TrimSpace(q.Get("page")))
	perPage, _ := strconv.Atoi(strings.TrimSpace(q.Get("per_page")))
	return store.ListFilter{Page: page, PerPage: perPage}
}

// mapCheckStatusParam 将对外 API 的检查状态词映射为存储值；未知值视为不过滤。
func mapCheckStatusParam(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "passed", "success":
		return "success"
	case "failed", "failure":
		return "failure"
	case "pending":
		return "pending"
	default:
		return ""
	}
}

func (s *server) handleListInstallations(w http.ResponseWriter, r *http.Request) {
	items, err := s.dependencies.Store.Installations().List(r.Context())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	activeByID := make(map[int64]githubx.AppInstallation)
	verified := s.dependencies.AppClient != nil && s.dependencies.AppClient.Configured()
	if verified {
		current, err := s.dependencies.AppClient.ListInstallations(r.Context())
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		for _, installation := range current {
			activeByID[installation.ID] = installation
		}
	}
	counts := make(map[int64]int)
	states := s.dependencies.Store.ForkSyncStates()
	for page := 1; ; page++ {
		rows, meta, err := states.List(r.Context(), store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		for _, state := range rows {
			counts[state.InstallationID]++
		}
		if len(rows) == 0 || page*meta.PerPage >= meta.Total {
			break
		}
	}
	repoCounts := make(map[int64]int)
	repoStore := s.dependencies.Store.Repositories()
	for page := 1; ; page++ {
		rows, meta, err := repoStore.List(r.Context(), store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		for _, repo := range rows {
			if repo.InstallationID != nil && *repo.InstallationID != "" {
				if instID, parseErr := strconv.ParseInt(strings.TrimSpace(*repo.InstallationID), 10, 64); parseErr == nil && instID > 0 {
					repoCounts[instID]++
				}
			}
		}
		if len(rows) == 0 || page*meta.PerPage >= meta.Total {
			break
		}
	}
	type installationManagementItem struct {
		store.GitHubInstallation
		AvatarURL            string `json:"avatar_url"`
		Authorized           bool   `json:"authorized"`
		AuthorizationStatus  string `json:"authorization_status"`
		DiscoveredForks      int    `json:"discovered_forks"`
		RepositoryCount      int    `json:"repository_count"`
		CurrentAuthorization bool   `json:"current_authorization"`
	}
	managementItems := make([]installationManagementItem, 0, len(items))
	for _, item := range items {
		current, isCurrent := activeByID[item.InstallationID]
		status := "active"
		if verified && !isCurrent {
			status = "unavailable"
		} else if item.Suspended == "true" || current.SuspendedAt != nil {
			status = "suspended"
		}
		avatar := current.Account.AvatarURL
		if avatar == "" && item.AccountID > 0 {
			avatar = fmt.Sprintf("https://avatars.githubusercontent.com/u/%d?v=4", item.AccountID)
		} else if avatar == "" && item.AccountLogin != "" {
			avatar = "https://github.com/" + url.PathEscape(item.AccountLogin) + ".png"
		}
		managementItems = append(managementItems, installationManagementItem{
			GitHubInstallation: item, AvatarURL: avatar, Authorized: status == "active",
			AuthorizationStatus:  status,
			DiscoveredForks:      counts[item.InstallationID],
			RepositoryCount:      repoCounts[item.InstallationID],
			CurrentAuthorization: isCurrent || !verified,
		})
		delete(activeByID, item.InstallationID)
	}
	for id, installation := range activeByID {
		status := "active"
		if installation.SuspendedAt != nil {
			status = "suspended"
		}
		managementItems = append(managementItems, installationManagementItem{
			GitHubInstallation: store.GitHubInstallation{
				InstallationID: id, AccountID: installation.Account.ID,
				AccountLogin: installation.Account.Login, AccountType: installation.Account.Type,
			},
			AvatarURL: installation.Account.AvatarURL, Authorized: status == "active",
			AuthorizationStatus:  status,
			RepositoryCount:      repoCounts[id],
			CurrentAuthorization: true,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": managementItems})
}

func (s *server) handleInstallationScope(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var body struct {
		Monitor *bool `json:"monitor_enabled"`
		Fork    *bool `json:"fork_sync_enabled"`
	}
	if err != nil || id <= 0 || json.NewDecoder(r.Body).Decode(&body) != nil || body.Monitor == nil || body.Fork == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	installations := s.dependencies.Store.Installations()
	existing, lookupErr := installations.GetByInstallationID(r.Context(), id)
	if lookupErr != nil && !errors.Is(lookupErr, store.ErrNotFound) {
		s.writeMappedError(w, r, lookupErr)
		return
	}
	if existing.AccountID == 0 &&
		s.dependencies.AppClient != nil && s.dependencies.AppClient.Configured() {
		current, err := s.dependencies.AppClient.ListInstallations(r.Context())
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		for _, installation := range current {
			if installation.ID != id || installation.Account.ID <= 0 || installation.SuspendedAt != nil {
				continue
			}
			_, err = installations.Upsert(r.Context(), store.GitHubInstallation{
				InstallationID: id, AccountID: installation.Account.ID, AccountLogin: installation.Account.Login,
				AccountType: installation.Account.Type, TargetType: installation.Account.Type, Suspended: "false",
				PermissionsJSON: existing.PermissionsJSON,
			})
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			break
		}
	}
	if err := installations.SetModuleScope(r.Context(), id, *body.Monitor, *body.Fork); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSyncInstallationRepositories 触发安装仓库清单同步（基线状态）。
// 同步逻辑在 syncx.Reconciler.SyncInstallations，handler 仅做配置校验与结果映射。
func (s *server) handleSyncInstallationRepositories(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	// Reconciler 持有 GitHub App client；nil 视为未装配/未配置。
	if s.dependencies.Reconciler == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeGitHubAppNotConfigured, nil)
		return
	}
	result, err := s.dependencies.Reconciler.SyncInstallations(r.Context(), 20)
	if err != nil {
		switch {
		case errors.Is(err, syncx.ErrAppNotConfigured):
			s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeGitHubAppNotConfigured, nil)
		case errors.Is(err, syncx.ErrNoInstallation):
			s.writeAPIError(w, r, http.StatusConflict, errorCodeGitHubNoInstallation, nil)
		default:
			s.writeMappedError(w, r, err)
		}
		return
	}
	s.dependencies.Logger.Info(
		"github installation repositories synced",
		"request_id", requestIDFromContext(r.Context()),
		"installations", result.Installations,
		"imported_or_updated", result.Imported,
	)
	out := map[string]any{
		"installations":       result.Installations,
		"imported_or_updated": result.Imported,
	}
	if result.LastError != "" {
		out["last_error"] = result.LastError
		if result.Imported == 0 {
			writeJSON(w, http.StatusBadGateway, out)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleReconcileRepository(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Reconciler == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeReconcileUnavailable, nil)
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	repo, err := s.dependencies.Store.Repositories().Get(r.Context(), id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	s.safeGo("reconcile_repo", func() {
		_ = s.dependencies.Reconciler.ReconcileRepository(s.dependencies.Background, repo)
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "repository_id": id})
}

func (s *server) handleReconcileAll(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Reconciler == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeReconcileUnavailable, nil)
		return
	}
	// 全量对账互斥：连点按钮并发多轮会打爆 GitHub 配额并争抢数据库连接。
	if !s.reconcileAllRunning.CompareAndSwap(false, true) {
		s.writeAPIError(w, r, http.StatusConflict, errorCodeReconcileInProgress, nil)
		return
	}
	s.safeGo("reconcile_all", func() {
		defer s.reconcileAllRunning.Store(false)
		_ = s.dependencies.Reconciler.ReconcileAll(s.dependencies.Background, 20)
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued"})
}

func (s *server) handleGetWorkItemAIReview(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}

	settingKey := "ai.pr_review." + id
	setting, err := s.dependencies.Store.Settings().Get(r.Context(), settingKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, map[string]any{"message": "review not found for this work item"})
			return
		}
		s.writeMappedError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(setting.ValueJSON)
}

// handleTriggerWorkItemAIReview 手动触发指定 PR 工作项的 AI 代码审查。
// 审查管线在后台异步执行（同步执行会超过 HTTP WriteTimeout，导致前端误判失败），
// 返回 202 与 head SHA，前端凭其轮询 GET 同端点比对 head_sha/reviewed_at 获取结果。
// 错误按类别映射：不存在 → 404，能力未启用/依赖缺失 → 503，在途冲突 → 409，
// 目标不可审查 → 400；其余内部错误经 writeMappedError 脱敏，不回传原始错误信息。
func (s *server) handleTriggerWorkItemAIReview(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	if s.webhookSvc == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeInternal, map[string]any{"message": "webhook service unavailable"})
		return
	}
	var opts webhooksvc.ReviewOptions
	if r.Body != nil {
		var payload struct {
			ForceDeepReview bool `json:"force_deep_review"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&payload)
		opts.ForceDeepReview = payload.ForceDeepReview
	}
	headSHA, err := s.webhookSvc.TriggerWorkItemReviewWithOptions(r.Context(), id, opts)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, map[string]any{"message": "work item not found"})
		case errors.Is(err, webhooksvc.ErrReviewNotEnabled):
			s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeAIReviewNotEnabled, nil)
		case errors.Is(err, webhooksvc.ErrReviewUnavailable):
			s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		case errors.Is(err, webhooksvc.ErrReviewInProgress):
			s.writeAPIError(w, r, http.StatusConflict, errorCodeAIReviewInProgress, nil)
		case errors.Is(err, webhooksvc.ErrInvalidReviewTarget):
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"message": err.Error()})
		default:
			s.writeMappedError(w, r, err)
		}
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "work_item_id": id, "head_sha": headSHA})
}

// handleGetWorkItemAITriage 获取指定 Issue 工作项的 AI 分诊与首响应建议结果。
func (s *server) handleGetWorkItemAITriage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}

	settingKey := "ai.issue_triage." + id
	setting, err := s.dependencies.Store.Settings().Get(r.Context(), settingKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, map[string]any{"message": "triage not found for this issue"})
			return
		}
		s.writeMappedError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(setting.ValueJSON)
}

// handleTriggerWorkItemAITriage 手动触发或重新运行指定 Issue 的 AI 智能分诊与首响应建议。
func (s *server) handleTriggerWorkItemAITriage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeInternal, map[string]any{"message": "store unavailable"})
		return
	}

	item, err := s.dependencies.Store.WorkItems().Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, map[string]any{"message": "work item not found"})
			return
		}
		s.writeMappedError(w, r, err)
		return
	}
	if item.Kind != store.WorkItemKindIssue {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"message": "work item is not an issue"})
		return
	}
	started := time.Now().UTC()
	repo, err := monitoredRepository(r.Context(), s.dependencies.Store, item.RepositoryID)
	if err != nil {
		s.writeAPIError(w, r, http.StatusForbidden, errorCodeForbidden, nil)
		return
	}
	if s.dependencies.AI == nil || !s.dependencies.AI.IsIssueTriageEnabled() {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeAITriageNotEnabled, nil)
		return
	}
	if _, loaded := s.triageInFlight.LoadOrStore(id, struct{}{}); loaded {
		s.writeAPIError(w, r, http.StatusConflict, errorCodeAITriageInProgress, nil)
		return
	}
	s.safeGo("issue_triage", func() {
		defer s.triageInFlight.Delete(id)
		if err := s.runWorkItemAITriage(item, repo, started); err != nil && s.dependencies.Logger != nil {
			s.dependencies.Logger.Warn("issue triage failed", "work_item_id", id, "error_code", "issue_triage_failed", "error", err.Error())
		}
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "work_item_id": id})
}

func (s *server) runWorkItemAITriage(item store.WorkItem, repo store.Repository, started time.Time) error {
	ctx := s.dependencies.Background
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.dependencies.AI.EffectiveTimeout())
	defer cancel()

	// 正文取自该 Issue 最新事件载荷中的副本（归一化时按 textutil.MaxBodyTextBytes 截断）。
	// 键缺失说明该事件创建时未采集正文（历史数据或作者未填写），留痕以便区分「无正文」与「正文为空」。
	subjectNumber := int64(item.Number)
	events, _, err := s.dependencies.Store.Events().List(ctx, store.ListFilter{
		RepositoryID:  item.RepositoryID,
		Kind:          store.WorkItemKindIssue,
		SubjectNumber: &subjectNumber,
		Page:          1,
		PerPage:       1,
	})
	if err != nil {
		return fmt.Errorf("load issue event: %w", err)
	}

	var bodyText string
	for _, ev := range events {
		if body, ok := ev.PayloadSummary["body"].(string); ok {
			bodyText = body
		} else if s.dependencies.Logger != nil {
			s.dependencies.Logger.Warn("issue triage body not captured in event payload",
				"work_item_id", item.ID, "event_id", ev.ID, "reason", "body_not_captured")
		}
		break
	}

	allowed, err := store.MonitorScopeAt(ctx, s.dependencies.Store, repo, started)
	if err != nil {
		return err
	}
	if !allowed || !store.RepositoryAllowsModule(ctx, s.dependencies.Store, repo, store.ModuleIssues) {
		return errRepositoryMonitorScope
	}
	current, err := currentTriageIssue(ctx, s.dependencies.Store, item, repo)
	if err != nil {
		return err
	}
	res, err := s.dependencies.AI.TriageIssue(ctx, repo.FullName, current.Title, current.Author, bodyText)
	if err != nil {
		return fmt.Errorf("triage issue: %w", err)
	}

	raw, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("marshal triage result: %w", err)
	}
	persist := func(tx store.Store) error {
		if _, err := currentTriageIssue(ctx, tx, item, repo); err != nil {
			return err
		}
		_, err := tx.Settings().Upsert(ctx, store.SystemSetting{
			ID:        ulid.Make().String(),
			Key:       "ai.issue_triage." + item.ID,
			ValueJSON: raw,
			UpdatedAt: time.Now().UTC(),
			UpdatedBy: "issue_triage",
		})
		return err
	}
	data := s.dependencies.Store
	if repo.Type == store.RepositoryTypeInstallation {
		err = store.WithMonitorRepository(ctx, data, repo, started, persist)
	} else {
		err = data.WithTx(ctx, persist)
	}
	if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) || errors.Is(err, errRepositoryMonitorScope) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("persist triage result: %w", err)
	}
	return nil
}

func currentTriageIssue(ctx context.Context, data store.Store, item store.WorkItem, repo store.Repository) (store.WorkItem, error) {
	current, err := data.WorkItems().Get(ctx, item.ID)
	if err != nil {
		return store.WorkItem{}, err
	}
	if current.RepositoryID != repo.ID || current.Kind != store.WorkItemKindIssue || current.Number != item.Number {
		return store.WorkItem{}, store.ErrConflict
	}
	currentRepo, err := monitoredRepository(ctx, data, repo.ID)
	if err != nil || !sameMonitorBinding(currentRepo, repo) {
		return store.WorkItem{}, errRepositoryMonitorScope
	}
	return current, nil
}
