package forksync

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/rules"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// NotificationKind 复用 store 领域常量，确保订阅白名单、前端可选项与通知发送三处同源。
const NotificationKind = store.ForkSyncKind

type forkAlert struct {
	kind, severity, title, key string
}

func (s *Service) notifyItem(ctx context.Context, config Settings, run store.ForkSyncRun, previous store.ForkSyncState, item store.ForkSyncRunItem, created bool) error {
	if run.Mode == "dry_run" || item.Status == "cancelled" || item.Status == "skipped" {
		return nil
	}
	now := time.Now().UTC()
	if item.FinishedAt != nil {
		now = item.FinishedAt.UTC()
	}
	var alerts []forkAlert
	day := now.Format("2006-01-02")
	permission := strings.HasSuffix(item.ErrorCode, "_write_required")
	switch {
	case config.NotifyFailure && permission:
		alerts = append(alerts, forkAlert{"permission", "medium", "Fork Sync 缺少 GitHub 写入权限", item.ErrorCode + ":" + day})
	case config.NotifyFailure && item.Status == "failed":
		title := "Fork Sync 失败"
		if previous.Status == "failed" {
			title = "Fork Sync 连续失败"
		}
		alerts = append(alerts, forkAlert{"failure", "medium", title, item.ErrorCode + ":" + day})
	case config.NotifyConflict && item.Status == "conflict":
		alerts = append(alerts, forkAlert{"conflict", "medium", "Fork Sync 存在合并冲突", strconv.Itoa(item.PRNumber) + ":" + day})
	case config.NotifyPR && created && item.PRNumber > 0:
		alerts = append(alerts, forkAlert{"new_pr", "low", "Fork Sync 创建了待审核 PR", strconv.Itoa(item.PRNumber)})
	}
	if config.NotifyFailure && previous.Status == "failed" && item.ErrorCode == "" && item.Status != "failed" {
		alerts = append(alerts, forkAlert{"recovery", "low", "Fork Sync 已恢复", run.ID})
	}
	if len(alerts) == 0 {
		return nil
	}
	if err := checkRepositoryPolicy(ctx, s.Store.Settings(), item.GitHubRepoID); err != nil {
		if errors.Is(err, errRepositorySyncDisabled) {
			return nil
		}
		return err
	}
	if item.MappingID != "" {
		mappings, err := s.Store.ForkSyncBranchMappings().List(ctx, item.GitHubRepoID)
		if err != nil {
			return err
		}
		current := false
		for _, mapping := range mappings {
			if mapping.ID == item.MappingID && mapping.Enabled && mapping.ConfigVersion == item.MappingVersion {
				current = true
				break
			}
		}
		if !current {
			return nil
		}
	}
	channels, err := s.Store.Channels().List(ctx)
	if err != nil {
		return err
	}
	branch := previous.DefaultBranch
	var trackedID string
	repo, err := s.Store.Repositories().GetByGitHubRepoID(ctx, item.GitHubRepoID)
	if err == nil {
		trackedID = repo.ID
		if branch == "" {
			branch = repo.DefaultBranch
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if current, err := s.Store.ForkSyncStates().Get(ctx, item.GitHubRepoID); err == nil {
		if !current.Authorized || current.Archived || current.Disabled {
			return nil
		}
		installation, err := s.Store.Installations().GetByInstallationID(ctx, current.InstallationID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !installation.AllowsForkSync()) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.DefaultBranch != "" {
			branch = current.DefaultBranch
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if item.TargetBranch != "" {
		branch = item.TargetBranch
	}
	muted, _ := rules.CheckEmergencyMute(ctx, s.Store, trackedID)
	repositoryKey := strconv.FormatInt(item.GitHubRepoID, 10)
	for _, alert := range alerts {
		body := "<b>" + html.EscapeString(alert.title) + "</b>\n仓库 " + html.EscapeString(item.Repository)
		if item.ParentFullName != "" {
			body += "\n上游 " + html.EscapeString(item.ParentFullName)
		}
		if item.SourceBranch != "" && item.TargetBranch != "" {
			body += "\n分支 " + html.EscapeString(item.SourceBranch) + " → " + html.EscapeString(item.TargetBranch)
		}
		if item.ErrorCode != "" {
			body += "\n错误代码 <code>" + html.EscapeString(item.ErrorCode) + "</code>"
		}
		if item.PRNumber > 0 {
			body += "\nPull Request #" + strconv.Itoa(item.PRNumber)
		}
		key := repositoryKey + ":" + alert.kind + ":" + alert.key
		if item.MappingID != "" {
			key += ":" + item.MappingID
		}
		event := &store.Event{Kind: NotificationKind, Action: alert.kind, Severity: alert.severity}
		for _, channel := range channels {
			if !channel.Enabled || !channel.AcceptsKind(NotificationKind) ||
				(branch == "" && strings.TrimSpace(channel.BranchFilter) != "") ||
				!rules.MatchChannelFilter(channel, event, item.Repository, branch) {
				continue
			}
			payload := map[string]any{
				"kind": NotificationKind, "action": alert.kind, "run_id": run.ID,
				"repository": item.Repository, "github_repo_id": repositoryKey,
				"status": item.Status, "error_code": item.ErrorCode, "pr_number": item.PRNumber,
				"mapping_id": item.MappingID, "source_branch": item.SourceBranch, "target_branch": item.TargetBranch,
			}
			if err := s.enqueueForkAlert(ctx, channel, event, key, alert.title, body, safeForkPRURL(item.PRURL), payload, now, muted); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) notifySummary(ctx context.Context, config Settings, run store.ForkSyncRun, status string) error {
	if !config.NotifySummary || run.Mode == "dry_run" {
		return nil
	}
	channels, err := s.Store.Channels().List(ctx)
	if err != nil {
		return err
	}
	event := &store.Event{Kind: NotificationKind, Action: "summary", Severity: "low"}
	var targets []store.NotificationChannel
	for _, channel := range channels {
		if channel.Enabled && channel.AcceptsKind(NotificationKind) && strings.TrimSpace(channel.RepoPattern) == "" &&
			strings.TrimSpace(channel.BranchFilter) == "" && rules.MatchChannelFilter(channel, event, "", "") {
			targets = append(targets, channel)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	counts := make(map[string]int)
	var total, scanned int
	for page := 1; ; page++ {
		items, result, err := s.Store.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return err
		}
		for _, item := range items {
			if IsUserDisabledItem(item) {
				counts["user_disabled"]++
				continue
			}
			counts[item.Status]++
			total++
		}
		scanned += len(items)
		if len(items) == 0 || scanned >= result.Total {
			break
		}
	}
	const title = "Fork Sync 批次摘要"
	body := fmt.Sprintf("<b>%s</b>\n状态 %s · 共 %d 个仓库\n已同步 %d · 已是最新 %d · 输入冲突 %d · 待审核 PR %d\n失败 %d · 跳过 %d · 取消 %d",
		title, html.EscapeString(status), total, counts["synced"], counts[string(AlreadyCurrent)], counts["conflict"],
		counts["pending_pr"], counts["failed"], counts["skipped"], counts["cancelled"])
	if counts["user_disabled"] > 0 {
		body += fmt.Sprintf(" · 已停用 %d", counts["user_disabled"])
	}
	payload := map[string]any{"kind": NotificationKind, "action": "summary", "run_id": run.ID, "status": status, "total": total, "counts": counts}
	muted, _ := rules.CheckEmergencyMute(ctx, s.Store, "")
	now := time.Now().UTC()
	for _, channel := range targets {
		if err := s.enqueueForkAlert(ctx, channel, event, "summary:"+run.ID, title, body, "", payload, now, muted); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) enqueueForkAlert(ctx context.Context, channel store.NotificationChannel, event *store.Event, key, title, body, href string, payload map[string]any, now time.Time, muted bool) error {
	next := now
	status, reason := store.OutboxPending, ""
	if muted {
		status, reason = store.OutboxSuppressed, "emergency_mute"
		if event.Action != "summary" {
			key = "suppressed:" + key
		}
	} else if action, resumeAt := rules.DecideQuietHours(channel, event, now); action == rules.ActionDeferQuietHours {
		next = resumeAt
	}
	_, err := s.Store.Outbox().Create(ctx, store.NotificationOutbox{
		ChannelID: channel.ID, IdempotencyKey: NotificationKind + ":" + channel.ID + ":" + key,
		Status: status, SuppressedReason: reason, NextAttemptAt: next,
		Title: title, BodyText: body, HTMLURL: href, BodyJSON: payload, ParseMode: "HTML",
	})
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

func safeForkPRURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil {
		return ""
	}
	return u.String()
}
