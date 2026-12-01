package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/syncx"
	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"
)

// starredReleasesConfigResponse star release 追踪配置视图。
type starredReleasesConfigResponse struct {
	Username                string `json:"username"`
	StarSyncInterval        string `json:"star_sync_interval"`
	ReleasePollInterval     string `json:"release_poll_interval"`
	MaxTrackers             int    `json:"max_trackers"`
	NotifyPrerelease        bool   `json:"notify_prerelease"`
	Enabled                 bool   `json:"enabled"`
	AIReleaseSummaryEnabled bool   `json:"ai_release_summary_enabled"`
	// LastStarSyncAt 最近一次完整 star 同步的落定时刻（RFC3339，未同步过为空）。
	// 「立即同步」是异步执行的：前端需等该时刻推进后再刷新追踪列表，
	// 否则刷新的仍是同步前数据，unstar 移除看似未生效。
	LastStarSyncAt string         `json:"last_star_sync_at,omitempty"`
	Counts         map[string]int `json:"counts"`
}

type starredReleasesConfigPutRequest struct {
	Username            *string `json:"username"`
	StarSyncInterval    *string `json:"star_sync_interval"`
	ReleasePollInterval *string `json:"release_poll_interval"`
	MaxTrackers         *int    `json:"max_trackers"`
	NotifyPrerelease    *bool   `json:"notify_prerelease"`
	Enabled             *bool   `json:"enabled"`
}

// normalizeUsername 归一化 GitHub 用户名：容忍粘贴 URL 与 @ 前缀。
func normalizeUsername(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "@")
	if strings.HasPrefix(v, "https://github.com/") {
		v = strings.TrimPrefix(v, "https://github.com/")
	} else if strings.HasPrefix(v, "http://github.com/") {
		v = strings.TrimPrefix(v, "http://github.com/")
	}
	return strings.TrimSuffix(v, "/")
}

// handleGetStarredReleasesConfig 返回配置与追踪状态概览。
func (s *server) handleGetStarredReleasesConfig(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	ctx := r.Context()
	settings := s.dependencies.Store.Settings()
	counts, err := s.dependencies.Store.StarredTrackers().CountByState(ctx)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	resp := starredReleasesConfigResponse{
		Username:            syncx.StarredUsername(ctx, settings),
		StarSyncInterval:    syncx.StarSyncInterval(ctx, settings).String(),
		ReleasePollInterval: syncx.ReleasePollInterval(ctx, settings).String(),
		MaxTrackers:         syncx.MaxTrackers(ctx, settings),
		NotifyPrerelease:    syncx.NotifyPrerelease(ctx, settings),
		Enabled:             store.FeatureEnabled(ctx, settings, store.SettingFeatureStarredReleases),
		Counts:              counts,
	}
	if rt := s.aiRuntime(); rt != nil {
		resp.AIReleaseSummaryEnabled = rt.Snapshot().ReleaseSummaryEnabled
	}
	if at := s.dependencies.StarredPoller.LastStarSyncAt(); !at.IsZero() {
		resp.LastStarSyncAt = at.Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handlePutStarredReleasesConfig 保存配置；用户名变更后异步触发一轮 star 同步。
func (s *server) handlePutStarredReleasesConfig(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	var body starredReleasesConfigPutRequest
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	settings := s.dependencies.Store.Settings()
	now := time.Now().UTC()
	upsert := func(key string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, err = settings.Upsert(ctx, store.SystemSetting{
			ID: ulid.Make().String(), Key: key, ValueJSON: raw, UpdatedAt: now, UpdatedBy: "admin",
		})
		return err
	}
	usernameChanged := false
	if body.Username != nil {
		username := normalizeUsername(*body.Username)
		if username != "" && !githubx.ValidGitHubUsername(username) {
			// 非法用户名（含 "/"、空格、超长）会拼出错误 API 路径，star 同步每轮失败但
			// 用户侧无反馈；在写入边界直接拒绝。空值保留“未配置”语义，允许用户清空设置。
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "username"})
			return
		}
		if err := upsert(syncx.SettingStarredUsername, username); err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		usernameChanged = true
	}
	if body.StarSyncInterval != nil {
		d, err := time.ParseDuration(*body.StarSyncInterval)
		if err != nil || d < time.Minute || d > 30*24*time.Hour {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "star_sync_interval"})
			return
		}
		if err := upsert(syncx.SettingStarSyncInterval, d.String()); err != nil {
			s.writeMappedError(w, r, err)
			return
		}
	}
	if body.ReleasePollInterval != nil {
		d, err := time.ParseDuration(*body.ReleasePollInterval)
		if err != nil || d < time.Minute || d > 24*time.Hour {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "release_poll_interval"})
			return
		}
		if err := upsert(syncx.SettingReleasePollInterval, d.String()); err != nil {
			s.writeMappedError(w, r, err)
			return
		}
	}
	if body.MaxTrackers != nil {
		if *body.MaxTrackers < 1 || *body.MaxTrackers > 10000 {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "max_trackers"})
			return
		}
		if err := upsert(syncx.SettingMaxTrackers, *body.MaxTrackers); err != nil {
			s.writeMappedError(w, r, err)
			return
		}
	}
	if body.NotifyPrerelease != nil {
		if err := upsert(syncx.SettingNotifyPrerelease, *body.NotifyPrerelease); err != nil {
			s.writeMappedError(w, r, err)
			return
		}
	}
	if body.Enabled != nil {
		if err := upsert(store.SettingFeatureStarredReleases, *body.Enabled); err != nil {
			s.writeMappedError(w, r, err)
			return
		}
	}
	// 用户名变更即时生效：异步强制立即同步，不受定时周期拦截与 HTTP 请求生命周期约束。
	if usernameChanged && s.dependencies.StarredPoller != nil {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			if err := s.dependencies.StarredPoller.SyncStarsNow(bgCtx); err != nil && s.dependencies.Logger != nil {
				s.dependencies.Logger.Warn("starred releases sync after config failed", "error_code", "star_sync_failed", "error", err.Error())
			}
		}()
	}
	s.handleGetStarredReleasesConfig(w, r)
}

// handleSyncStarredReleases 立即触发一轮 star 同步（异步执行，避免 HTTP 阻塞超时）。
func (s *server) handleSyncStarredReleases(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil || s.dependencies.StarredPoller == nil {
		writeJSON(w, http.StatusOK, map[string]any{"started": false})
		return
	}
	if syncx.StarredUsername(r.Context(), s.dependencies.Store.Settings()) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"started": false})
		return
	}
	// 异步触发 star 同步，避免成百上千仓库分页拉取导致 HTTP 请求超时。
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := s.dependencies.StarredPoller.SyncStarsNow(bgCtx); err != nil && s.dependencies.Logger != nil {
			s.dependencies.Logger.Warn("manual starred releases sync failed", "error_code", "star_sync_failed", "error", err.Error())
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{"started": true})
}

// starredTrackerItem 管理台追踪列表条目。
type starredTrackerItem struct {
	ID                     string     `json:"id"`
	FullName               string     `json:"full_name"`
	State                  string     `json:"state"`
	LastReleaseTag         string     `json:"last_release_tag,omitempty"`
	LastReleasePublishedAt *time.Time `json:"last_release_published_at,omitempty"`
	LastPollAt             *time.Time `json:"last_poll_at,omitempty"`
	FirstSeenAt            time.Time  `json:"first_seen_at"`
}

// handleListStarredTrackers 追踪列表（分页 + state 筛选）。
func (s *server) handleListStarredTrackers(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	q := r.URL.Query()
	f := listFilterFromQuery(q)
	f.State = queryTrimmed(q, "state")
	items, page, err := s.dependencies.Store.StarredTrackers().List(r.Context(), f)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	out := make([]starredTrackerItem, 0, len(items))
	for _, it := range items {
		out = append(out, starredTrackerItem{
			ID: it.ID, FullName: it.FullName, State: it.State,
			LastReleaseTag:         it.LastReleaseTag,
			LastReleasePublishedAt: it.LastReleasePublishedAt,
			LastPollAt:             it.LastPollAt,
			FirstSeenAt:            it.FirstSeenAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "page": page.Page, "per_page": page.PerPage, "total": page.Total})
}

// handleSetStarredTrackerState 单仓停用 / 恢复（仅允许 disabled 与 tracking 两个目标态）。
func (s *server) handleSetStarredTrackerState(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	if body.State != store.TrackerStateDisabled && body.State != store.TrackerStateTracking {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "state"})
		return
	}
	if err := s.dependencies.Store.StarredTrackers().UpdateState(r.Context(), id, body.State); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleDeleteStarredTracker 删除单条追踪记录（脱管语义）。
// 仅允许删除 disabled / unavailable 这类终态记录：tracking（正常轮询）与 inactive
// （无 release 待复查）不允许直接删除，避免误删仍在值守的仓库。删除同时取消该仓
// 尚未投递的 Release 通知；若用户重新 star 且触发同步，仓库会被重新注册。
func (s *server) handleDeleteStarredTracker(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.Store == nil {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, errorCodeServiceUnavailable, nil)
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "id"})
		return
	}
	ctx := r.Context()
	tracker, err := s.dependencies.Store.StarredTrackers().GetByID(ctx, id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if tracker.State != store.TrackerStateDisabled && tracker.State != store.TrackerStateUnavailable {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{
			"field": "state", "state": tracker.State,
		})
		return
	}
	if err := s.dependencies.Store.StarredTrackers().Delete(ctx, id); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	// 取消该仓尚未投递的 Release 通知（best-effort：失败不影响删除结果，留痕。
	// 记录已删，残留 pending 通知无从关联追踪，故必须一并清理）。
	cancelled := 0
	if n, cerr := s.dependencies.Store.Outbox().CancelPendingByRepository(ctx, tracker.FullName); cerr != nil {
		if s.dependencies.Logger != nil {
			s.dependencies.Logger.Warn("starred tracker delete outbox cancel failed", "repo", tracker.FullName, "error_code", "outbox_cancel_failed", "error", cerr.Error())
		}
	} else {
		cancelled = n
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled_outbox": cancelled})
}
