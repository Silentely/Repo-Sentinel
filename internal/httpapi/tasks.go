package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

const (
	taskModuleForkSync             = "fork_sync"
	taskModuleReconcile            = "reconcile"
	taskModuleExternalPoll         = "external_poll"
	taskModuleStarredPoll          = "starred_poll"
	taskModuleReleasePoll          = "release_poll"
	taskModuleNotificationDelivery = "notification_delivery"
)

const (
	taskStatusNeverRun      = "never_run"
	taskStatusQueued        = "queued"
	taskStatusRunning       = "running"
	taskStatusSucceeded     = "succeeded"
	taskStatusPartialFailed = "partial_failed"
	taskStatusFailed        = "failed"
	taskStatusCancelled     = "cancelled"
	taskStatusInterrupted   = "interrupted"
	taskStatusSkipped       = "skipped"
)

const taskForkSyncHistoryLimit = 100

var allTaskModules = []string{
	taskModuleForkSync,
	taskModuleReconcile,
	taskModuleExternalPoll,
	taskModuleStarredPoll,
	taskModuleReleasePoll,
	taskModuleNotificationDelivery,
}

var validTaskModules = map[string]int{
	taskModuleForkSync:             0,
	taskModuleReconcile:            1,
	taskModuleExternalPoll:         2,
	taskModuleStarredPoll:          3,
	taskModuleReleasePoll:          4,
	taskModuleNotificationDelivery: 5,
}

var validTaskStatuses = map[string]bool{
	taskStatusNeverRun:      true,
	taskStatusQueued:        true,
	taskStatusRunning:       true,
	taskStatusSucceeded:     true,
	taskStatusPartialFailed: true,
	taskStatusFailed:        true,
	taskStatusCancelled:     true,
	taskStatusInterrupted:   true,
	taskStatusSkipped:       true,
}

// TaskCapabilities 描述后端对该任务模块实际支持的只读/控制能力。
type TaskCapabilities struct {
	Cancel bool `json:"cancel"`
	Retry  bool `json:"retry"`
}

// TaskDrilldown 描述前端可下钻的模块定位信息。
type TaskDrilldown struct {
	Module string `json:"module"`
	Path   string `json:"path"`
	Tab    string `json:"tab,omitempty"`
	RunID  string `json:"run_id,omitempty"`
}

// TaskRunSummary 是统一任务中心的只读聚合视图。
type TaskRunSummary struct {
	Module       string           `json:"module"`
	RunID        string           `json:"run_id,omitempty"`
	Status       string           `json:"status"`
	Trigger      string           `json:"trigger,omitempty"`
	StartedAt    *time.Time       `json:"started_at,omitempty"`
	FinishedAt   *time.Time       `json:"finished_at,omitempty"`
	DurationMS   *int64           `json:"duration_ms,omitempty"`
	Total        int              `json:"total"`
	Processed    int              `json:"processed"`
	Succeeded    int              `json:"succeeded,omitempty"`
	Failed       int              `json:"failed,omitempty"`
	ErrorCode    string           `json:"error_code,omitempty"`
	ErrorMessage string           `json:"error_message,omitempty"`
	Capabilities TaskCapabilities `json:"capabilities"`
	Drilldown    TaskDrilldown    `json:"drilldown"`
}

type taskOverview struct {
	Total             int        `json:"total"`
	Running           int        `json:"running"`
	Failed            int        `json:"failed"`
	Succeeded         int        `json:"succeeded"`
	NeverRun          int        `json:"never_run"`
	LatestSucceededAt *time.Time `json:"latest_succeeded_at,omitempty"`
}

func (o *taskOverview) add(item TaskRunSummary) {
	o.Total++
	switch item.Status {
	case taskStatusRunning, taskStatusQueued:
		o.Running++
	case taskStatusFailed, taskStatusPartialFailed, taskStatusInterrupted:
		o.Failed++
	case taskStatusNeverRun:
		o.NeverRun++
	case taskStatusSucceeded:
		o.Succeeded++
		stamp := item.FinishedAt
		if stamp == nil {
			stamp = item.StartedAt
		}
		if stamp != nil && (o.LatestSucceededAt == nil || stamp.After(*o.LatestSucceededAt)) {
			o.LatestSucceededAt = stamp
		}
	}
}

func parseCSVParam(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		v := strings.TrimSpace(p)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (s *server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()

	modules := parseCSVParam(query.Get("module"))
	moduleSet := make(map[string]bool, len(modules))
	for _, m := range modules {
		if _, ok := validTaskModules[m]; !ok {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "module", "value": m})
			return
		}
		moduleSet[m] = true
	}

	statuses := parseCSVParam(query.Get("status"))
	statusSet := make(map[string]bool, len(statuses))
	for _, st := range statuses {
		if !validTaskStatuses[st] {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "status", "value": st})
			return
		}
		statusSet[st] = true
	}

	var fromTime, toTime *time.Time
	if raw := strings.TrimSpace(query.Get("from")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "from"})
			return
		}
		u := t.UTC()
		fromTime = &u
	}
	if raw := strings.TrimSpace(query.Get("to")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "to"})
			return
		}
		u := t.UTC()
		toTime = &u
	}
	if fromTime != nil && toTime != nil && fromTime.After(*toTime) {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "from"})
		return
	}

	page := 1
	if raw := strings.TrimSpace(query.Get("page")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "page"})
			return
		}
		page = min(v, 100000)
	}
	pageSize := 25
	if raw := strings.TrimSpace(query.Get("page_size")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "page_size"})
			return
		}
		pageSize = v
	}

	targetModules := allTaskModules
	if len(moduleSet) > 0 {
		targetModules = make([]string, 0, len(moduleSet))
		for _, m := range allTaskModules {
			if moduleSet[m] {
				targetModules = append(targetModules, m)
			}
		}
	}

	now := time.Now().UTC()
	collected := make([]TaskRunSummary, 0, len(targetModules))
	for _, mod := range targetModules {
		items, err := s.collectModuleTasks(ctx, mod, now)
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		collected = append(collected, items...)
	}

	filtered := make([]TaskRunSummary, 0, len(collected))
	var overview taskOverview
	for _, item := range collected {
		if fromTime != nil || toTime != nil {
			ts := taskActivityTime(item)
			if ts == nil {
				continue
			}
			if fromTime != nil && ts.Before(*fromTime) {
				continue
			}
			if toTime != nil && ts.After(*toTime) {
				continue
			}
		}
		overview.add(item)
		if len(statusSet) == 0 || statusSet[item.Status] {
			filtered = append(filtered, item)
		}
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		ti := taskActivityTime(filtered[i])
		tj := taskActivityTime(filtered[j])
		switch {
		case ti != nil && tj != nil && !ti.Equal(*tj):
			return ti.After(*tj)
		case ti != nil && tj == nil:
			return true
		case ti == nil && tj != nil:
			return false
		default:
			return validTaskModules[filtered[i].Module] < validTaskModules[filtered[j].Module]
		}
	})

	total := len(filtered)
	start := (page - 1) * pageSize
	var paged []TaskRunSummary
	if start < total {
		end := min(start+pageSize, total)
		paged = filtered[start:end]
	} else {
		paged = []TaskRunSummary{}
	}

	for i := range paged {
		if paged[i].Module == taskModuleForkSync && paged[i].RunID != "" {
			if err := s.loadForkSyncTaskProgress(ctx, &paged[i]); err != nil {
				s.writeMappedError(w, r, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": paged, "page": page, "page_size": pageSize, "total": total, "overview": overview,
	})
}

func taskActivityTime(item TaskRunSummary) *time.Time {
	if item.StartedAt != nil {
		return item.StartedAt
	}
	if item.FinishedAt != nil {
		return item.FinishedAt
	}
	return nil
}

func durationPtr(start, end *time.Time, running bool, now time.Time) *int64 {
	if start == nil {
		return nil
	}
	var ms int64
	if end != nil {
		ms = max(int64(0), end.Sub(*start).Milliseconds())
	} else if running {
		ms = max(int64(0), now.Sub(*start).Milliseconds())
	} else {
		return nil
	}
	return &ms
}

func (s *server) collectModuleTasks(ctx context.Context, module string, now time.Time) ([]TaskRunSummary, error) {
	switch module {
	case taskModuleForkSync:
		return s.collectForkSyncTasks(ctx, now)
	case taskModuleReconcile:
		item, err := s.collectScheduledTask(ctx, module, "reconcile", "/repos", "reconcile", now)
		if err != nil {
			return nil, err
		}
		return []TaskRunSummary{item}, nil
	case taskModuleExternalPoll:
		item, err := s.collectScheduledTask(ctx, module, "external_poll", "/repos", "external_poll", now)
		if err != nil {
			return nil, err
		}
		return []TaskRunSummary{item}, nil
	case taskModuleStarredPoll:
		item, err := s.collectScheduledTask(ctx, module, "star_sync", "/starred-releases", "", now)
		if err != nil {
			return nil, err
		}
		return []TaskRunSummary{item}, nil
	case taskModuleReleasePoll:
		item, err := s.collectScheduledTask(ctx, module, "release_poll", "/starred-releases", "", now)
		if err != nil {
			return nil, err
		}
		return []TaskRunSummary{item}, nil
	case taskModuleNotificationDelivery:
		item, err := s.collectNotificationDeliveryTask(ctx, now)
		if err != nil {
			return nil, err
		}
		return []TaskRunSummary{item}, nil
	default:
		return nil, nil
	}
}

func (s *server) collectForkSyncTasks(ctx context.Context, now time.Time) ([]TaskRunSummary, error) {
	runs, _, err := s.dependencies.Store.ForkSyncRuns().List(ctx, store.ListFilter{Page: 1, PerPage: taskForkSyncHistoryLimit})
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return []TaskRunSummary{{
			Module:       taskModuleForkSync,
			Status:       taskStatusNeverRun,
			Capabilities: TaskCapabilities{Cancel: true, Retry: true},
			Drilldown:    TaskDrilldown{Module: taskModuleForkSync, Path: "/fork-sync", Tab: "runs"},
		}}, nil
	}

	out := make([]TaskRunSummary, 0, len(runs))
	for _, run := range runs {
		status := run.Status
		switch status {
		case "completed":
			status = taskStatusSucceeded
		case "partial_success":
			status = taskStatusPartialFailed
		}
		startedAt := run.StartedAt
		if startedAt == nil {
			startedAt = &run.CreatedAt
		}
		out = append(out, TaskRunSummary{
			Module:       taskModuleForkSync,
			RunID:        run.ID,
			Status:       status,
			Trigger:      run.Trigger,
			StartedAt:    startedAt,
			FinishedAt:   run.FinishedAt,
			DurationMS:   durationPtr(run.StartedAt, run.FinishedAt, status == taskStatusRunning, now),
			Capabilities: TaskCapabilities{Cancel: true, Retry: true},
			Drilldown:    TaskDrilldown{Module: taskModuleForkSync, Path: "/fork-sync", Tab: "runs", RunID: run.ID},
		})
	}
	return out, nil
}

func (s *server) loadForkSyncTaskProgress(ctx context.Context, item *TaskRunSummary) error {
	runs := s.dependencies.Store.ForkSyncRuns()
	counts, err := runs.ItemCounts(ctx, item.RunID)
	if err != nil {
		return err
	}
	for status, count := range counts {
		item.Total += count
		if status != taskStatusQueued && status != taskStatusRunning {
			item.Processed += count
		}
		switch status {
		case "synced", "already_current":
			item.Succeeded += count
		case taskStatusFailed:
			item.Failed += count
		}
	}
	if item.Failed > 0 {
		failedItems, _, err := runs.ListItems(ctx, item.RunID, store.ListFilter{Status: taskStatusFailed, Page: 1, PerPage: 1})
		if err != nil {
			return err
		}
		if len(failedItems) > 0 {
			item.ErrorCode = failedItems[0].ErrorCode
			item.ErrorMessage = failedItems[0].ErrorMessage
		}
	}
	return nil
}

func (s *server) activeLease(ctx context.Context, taskName string, now time.Time) (*store.SystemLease, error) {
	lease, err := s.dependencies.Store.Leases().Get(ctx, taskName)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if lease != nil && lease.ExpiresAt.After(now) {
		return lease, nil
	}
	return nil, nil
}

func (s *server) collectScheduledTask(ctx context.Context, module, task, path, leaseTask string, now time.Time) (TaskRunSummary, error) {
	summary := TaskRunSummary{
		Module:    module,
		Status:    taskStatusNeverRun,
		Drilldown: TaskDrilldown{Module: module, Path: path},
	}
	snap, hasSnapshot := s.dependencies.Scheduler.TaskSnapshot(task)
	if leaseTask != "" && (!hasSnapshot || snap.Status != taskStatusRunning) {
		lease, err := s.activeLease(ctx, leaseTask, now)
		if err != nil {
			return TaskRunSummary{}, err
		}
		if lease != nil && (!hasSnapshot || (snap.FinishedAt != nil && lease.AcquiredAt.After(*snap.FinishedAt))) {
			acquired := lease.AcquiredAt.UTC()
			summary.RunID = lease.ID
			summary.Status = taskStatusRunning
			summary.Trigger = "scheduled"
			summary.StartedAt = &acquired
			summary.DurationMS = durationPtr(&acquired, nil, true, now)
			return summary, nil
		}
	}
	if hasSnapshot {
		summary.RunID = snap.RunID
		summary.Status = snap.Status
		summary.Trigger = snap.Trigger
		summary.StartedAt = snap.StartedAt
		summary.FinishedAt = snap.FinishedAt
		summary.DurationMS = durationPtr(snap.StartedAt, snap.FinishedAt, snap.Status == taskStatusRunning, now)
		summary.ErrorCode = snap.ErrorCode
	}
	return summary, nil
}

func (s *server) collectNotificationDeliveryTask(ctx context.Context, now time.Time) (TaskRunSummary, error) {
	summary := TaskRunSummary{
		Module:       taskModuleNotificationDelivery,
		Status:       taskStatusNeverRun,
		Capabilities: TaskCapabilities{Cancel: false, Retry: false},
		Drilldown:    TaskDrilldown{Module: taskModuleNotificationDelivery, Path: "/notifications/outbox", Tab: "outbox"},
	}

	outbox := s.dependencies.Store.Outbox()
	pending, err := outbox.CountByStatus(ctx, store.OutboxPending)
	if err != nil {
		return TaskRunSummary{}, err
	}
	sending, err := outbox.CountByStatus(ctx, store.OutboxSending)
	if err != nil {
		return TaskRunSummary{}, err
	}
	sent, err := outbox.CountByStatus(ctx, store.OutboxSent)
	if err != nil {
		return TaskRunSummary{}, err
	}
	dead, err := outbox.CountByStatus(ctx, store.OutboxDead)
	if err != nil {
		return TaskRunSummary{}, err
	}

	total := pending + sending + sent + dead
	summary.Total = total
	summary.Processed = sent + dead
	summary.Succeeded = sent
	summary.Failed = dead
	if total == 0 {
		return summary, nil
	}

	summary.Trigger = "outbox"
	switch {
	case sending > 0:
		summary.Status = taskStatusRunning
	case pending > 0:
		summary.Status = taskStatusQueued
	case dead > 0 && sent > 0:
		summary.Status = taskStatusPartialFailed
	case dead > 0:
		summary.Status = taskStatusFailed
	default:
		summary.Status = taskStatusSucceeded
	}

	latest, _, err := outbox.List(ctx, store.ListFilter{Page: 1, PerPage: 1})
	if err != nil {
		return TaskRunSummary{}, err
	}
	if len(latest) > 0 {
		summary.RunID = latest[0].ID
		created := latest[0].CreatedAt.UTC()
		updated := latest[0].UpdatedAt.UTC()
		summary.StartedAt = &created
		if summary.Status != taskStatusRunning && summary.Status != taskStatusQueued {
			summary.FinishedAt = &updated
		}
		summary.DurationMS = durationPtr(summary.StartedAt, summary.FinishedAt, summary.Status == taskStatusRunning, now)
	}

	if dead > 0 {
		deadRows, _, err := outbox.List(ctx, store.ListFilter{Status: store.OutboxDead, Page: 1, PerPage: 1})
		if err != nil {
			return TaskRunSummary{}, err
		}
		if len(deadRows) > 0 {
			summary.ErrorCode = deadRows[0].LastErrorCode
			summary.ErrorMessage = explainDeliveryErrorCode(summary.ErrorCode)
		}
	}
	return summary, nil
}
