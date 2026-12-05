package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/event"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/notificationoutbox"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/predicate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repostatsnapshot"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/securityalert"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/synccursor"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/systemsetting"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/webhookdelivery"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workflowrun"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workitem"
)

type MonitorCleanupMode string

const (
	MonitorCleanupStop     MonitorCleanupMode = "stop"
	MonitorCleanupBaseline MonitorCleanupMode = "baseline"
	MonitorCleanupAll      MonitorCleanupMode = "all"
)

func (m MonitorCleanupMode) Valid() bool {
	return m == MonitorCleanupStop || m == MonitorCleanupBaseline || m == MonitorCleanupAll
}

type MonitorCleanupTargets struct {
	Organizations []GitHubInstallation `json:"organizations"`
	Unconfirmed   []Repository         `json:"unconfirmed"`
}

type MonitorCleanupPreview struct {
	InstallationID int64              `json:"installation_id"`
	Mode           MonitorCleanupMode `json:"mode"`
	Repositories   []Repository       `json:"repositories"`
	Counts         map[string]int     `json:"counts"`
	Confirmation   string             `json:"confirmation"`
}

type monitorOwnership struct {
	targets      MonitorCleanupTargets
	repositories map[int64][]Repository
}

func (s *repositoryStore) MonitorCleanupTargets(ctx context.Context) (MonitorCleanupTargets, error) {
	ownership, err := loadMonitorOwnership(ctx, s.client)
	return ownership.targets, err
}

type historicalInstallation struct {
	ID      int64
	Account struct {
		ID    int64
		Login string
		Type  string
	}
}

type historicalRepository struct {
	ID       int64
	FullName string `json:"full_name"`
}

// Recover old bindings only from persisted, authenticated lifecycle deliveries.
// A missing UUID requires corroboration by GitHub repository ID and full name.
func loadMonitorOwnership(ctx context.Context, client *entclient.Client) (monitorOwnership, error) {
	result := monitorOwnership{
		targets:      MonitorCleanupTargets{Organizations: []GitHubInstallation{}, Unconfirmed: []Repository{}},
		repositories: make(map[int64][]Repository),
	}
	installations, err := client.GitHubInstallation.Query().Order(githubinstallation.ByInstallationID()).All(ctx)
	if err != nil {
		return result, mapStoreError(err)
	}
	bindings := make(map[string]GitHubInstallation, 2*len(installations))
	for _, row := range installations {
		in := installationFromEntity(row)
		bindings[in.ID] = in
		bindings[strconv.FormatInt(in.InstallationID, 10)] = in
		if strings.EqualFold(in.AccountType, "Organization") {
			result.targets.Organizations = append(result.targets.Organizations, in)
		}
	}

	repos, err := client.Repository.Query().Where(repository.TypeEQ(RepositoryTypeInstallation)).Order(repository.ByID()).All(ctx)
	if err != nil {
		return result, mapStoreError(err)
	}
	var unbound []Repository
	for _, row := range repos {
		repo := repositoryFromEntity(row)
		if repo.InstallationID != nil {
			if in, found := bindings[*repo.InstallationID]; found {
				switch {
				case strings.EqualFold(in.AccountType, "Organization"):
					result.repositories[in.InstallationID] = append(result.repositories[in.InstallationID], repo)
				case !strings.EqualFold(in.AccountType, "User"):
					result.targets.Unconfirmed = append(result.targets.Unconfirmed, repo)
				}
				continue
			}
		}
		unbound = append(unbound, repo)
	}
	if len(unbound) == 0 {
		return result, nil
	}

	type repoIdentity struct {
		id   int64
		name string
	}
	observed := make(map[repoIdentity]map[int64]struct{})
	historical := make(map[int64]GitHubInstallation)
	conflicting := make(map[int64]bool)
	for after := ""; ; {
		deliveries, err := client.WebhookDelivery.Query().Where(
			webhookdelivery.EventTypeIn("installation", "installation_repositories"),
			webhookdelivery.StatusEQ(DeliveryProcessed), webhookdelivery.IDGT(after),
		).Order(webhookdelivery.ByID()).Limit(100).All(ctx)
		if err != nil {
			return result, mapStoreError(err)
		}
		if len(deliveries) == 0 {
			break
		}
		for _, delivery := range deliveries {
			var payload struct {
				Installation historicalInstallation
				Repositories []historicalRepository
				Added        []historicalRepository `json:"repositories_added"`
				Removed      []historicalRepository `json:"repositories_removed"`
			}
			if json.Unmarshal(delivery.Payload, &payload) != nil {
				continue
			}
			installation := payload.Installation
			if installation.ID <= 0 || installation.Account.ID <= 0 || installation.Account.Type == "" {
				continue
			}
			if previous, found := historical[installation.ID]; found &&
				(previous.AccountID != installation.Account.ID || !strings.EqualFold(previous.AccountType, installation.Account.Type)) {
				conflicting[installation.ID] = true
			}
			historical[installation.ID] = GitHubInstallation{
				InstallationID: installation.ID, AccountID: installation.Account.ID,
				AccountType: installation.Account.Type, AccountLogin: installation.Account.Login, Revoked: true,
			}
			for _, repo := range slices.Concat(payload.Repositories, payload.Added, payload.Removed) {
				if repo.ID <= 0 || repo.FullName == "" {
					continue
				}
				key := repoIdentity{repo.ID, strings.ToLower(repo.FullName)}
				if observed[key] == nil {
					observed[key] = make(map[int64]struct{})
				}
				observed[key][installation.ID] = struct{}{}
			}
		}
		after = deliveries[len(deliveries)-1].ID
	}

	listed := make(map[int64]bool)
	for _, repo := range unbound {
		var id int64
		if repo.InstallationID != nil {
			id, _ = strconv.ParseInt(*repo.InstallationID, 10, 64)
		}
		if id == 0 && repo.GitHubRepoID != nil {
			matches := observed[repoIdentity{*repo.GitHubRepoID, strings.ToLower(repo.FullName)}]
			for match := range matches {
				// An existing installation with a different local binding cannot
				// be the one whose local record was lost.
				if repo.InstallationID != nil {
					if _, known := bindings[strconv.FormatInt(match, 10)]; known {
						continue
					}
				}
				if id != 0 {
					id = 0
					break
				}
				id = match
			}
		}
		in, found := historical[id]
		_, current := bindings[strconv.FormatInt(id, 10)]
		if !found || current || conflicting[id] || !strings.EqualFold(in.AccountType, "Organization") {
			result.targets.Unconfirmed = append(result.targets.Unconfirmed, repo)
			continue
		}
		if !listed[id] {
			listed[id] = true
			result.targets.Organizations = append(result.targets.Organizations, in)
		}
		result.repositories[id] = append(result.repositories[id], repo)
	}
	slices.SortFunc(result.targets.Organizations, func(a, b GitHubInstallation) int {
		switch {
		case a.InstallationID < b.InstallationID:
			return -1
		case a.InstallationID > b.InstallationID:
			return 1
		default:
			return 0
		}
	})
	return result, nil
}

type cleanupQuery struct {
	count  func(context.Context) (int, error)
	remove func(context.Context) (int, error)
}

type repositoryCleanup struct {
	queries  map[string]cleanupQuery
	settings []string
	outbox   predicate.NotificationOutbox
}

func planRepositoryCleanup(ctx context.Context, client *entclient.Client, ids []string, preserveForkSync bool) (repositoryCleanup, error) {
	scope := event.RepositoryIDIn(ids...)
	if preserveForkSync {
		scope = event.And(scope, event.KindNEQ(ForkSyncKind))
	}
	outbox := predicate.NotificationOutbox(func(out *entsql.Selector) {
		events := entsql.Table(event.Table)
		related := entsql.Select(events.C(event.FieldID)).From(events)
		scope(related)
		out.Where(entsql.In(out.C(notificationoutbox.FieldEventID), related))
	})
	items := workitem.RepositoryIDIn(ids...)
	itemIDs, err := client.WorkItem.Query().Where(items).IDs(ctx)
	if err != nil {
		return repositoryCleanup{}, err
	}
	keys := make([]string, 0, len(itemIDs)*2)
	for _, id := range itemIDs {
		keys = append(keys, "ai.pr_review."+id, "ai.issue_triage."+id)
	}
	if preserveForkSync {
		outbox = monitorOutboxScope(scope, ids, items)
	}
	deletableOutbox := outbox
	if preserveForkSync {
		deletableOutbox = notificationoutbox.And(outbox, notificationoutbox.StatusNEQ(OutboxSent),
			notificationoutbox.Or(notificationoutbox.StatusNEQ(OutboxCancelled), notificationoutbox.ClaimTokenIsNil()))
	}
	settings := systemsetting.KeyIn(keys...)
	workflows := workflowrun.RepositoryIDIn(ids...)
	alerts := securityalert.RepositoryIDIn(ids...)
	cursors := synccursor.RepositoryIDIn(ids...)
	snapshots := repostatsnapshot.RepositoryIDIn(ids...)
	return repositoryCleanup{
		settings: keys, outbox: outbox,
		queries: map[string]cleanupQuery{
			"outbox":          {client.NotificationOutbox.Query().Where(outbox).Count, client.NotificationOutbox.Delete().Where(deletableOutbox).Exec},
			"events":          {client.Event.Query().Where(scope).Count, client.Event.Delete().Where(scope).Exec},
			"review_settings": {client.SystemSetting.Query().Where(settings).Count, client.SystemSetting.Delete().Where(settings).Exec},
			"work_items":      {client.WorkItem.Query().Where(items).Count, client.WorkItem.Delete().Where(items).Exec},
			"workflow_runs":   {client.WorkflowRun.Query().Where(workflows).Count, client.WorkflowRun.Delete().Where(workflows).Exec},
			"security_alerts": {client.SecurityAlert.Query().Where(alerts).Count, client.SecurityAlert.Delete().Where(alerts).Exec},
			"sync_cursors":    {client.SyncCursor.Query().Where(cursors).Count, client.SyncCursor.Delete().Where(cursors).Exec},
			"snapshots":       {client.RepoStatSnapshot.Query().Where(snapshots).Count, client.RepoStatSnapshot.Delete().Where(snapshots).Exec},
		},
	}, nil
}

func monitorOutboxScope(scope predicate.Event, ids []string, items predicate.WorkItem) predicate.NotificationOutbox {
	return func(out *entsql.Selector) {
		events := entsql.Table(event.Table)
		works := entsql.Table(workitem.Table)
		writeField := func(b *entsql.Builder, key string) {
			b.Ident(out.C(notificationoutbox.FieldBodyJSON)).WriteString(" ->> '").WriteString(key).WriteString("'")
		}
		related := entsql.Select(events.C(event.FieldID)).From(events)
		scope(related)
		protected := entsql.Select(events.C(event.FieldID)).From(events)
		event.KindEQ(ForkSyncKind)(protected)
		workIDs := entsql.Select(works.C(workitem.FieldID)).From(works)
		items(workIDs)
		association := entsql.Or(
			entsql.In(out.C(notificationoutbox.FieldEventID), related),
			entsql.P(func(b *entsql.Builder) {
				writeField(b, "work_item_id")
				b.WriteString(" IN (").Join(workIDs).WriteString(")")
			}),
		)
		// Legacy reports lack scope metadata. Their rendered text cannot be
		// selectively redacted, so cleanup also cancels these ordinary reports.
		association = entsql.Or(association, entsql.P(func(b *entsql.Builder) {
			b.WriteString("(")
			writeField(b, "monitor_digest_repositories")
			b.WriteString(" IS NULL AND (")
			writeField(b, "digest")
			b.WriteString(" = ").Arg("true").WriteString(" OR ")
			writeField(b, "report")
			b.WriteString(" IN (").Arg("weekly").WriteString(", ").Arg("monthly").WriteString(")))")
		}))
		if len(ids) > 0 {
			repos := entsql.Table(repository.Table)
			relevant := entsql.Select(repos.C(repository.FieldID)).From(repos)
			repository.IDIn(ids...)(relevant)
			relevant.Where(entsql.P(func(b *entsql.Builder) {
				b.WriteString("(")
				b.Ident(out.C(notificationoutbox.FieldBodyJSON)).WriteString(" -> 'monitor_digest_repositories'")
				b.WriteString(") ->> ").Ident(repos.C(repository.FieldID)).WriteString(" IS NOT NULL")
			}))
			association = entsql.Or(association, entsql.Exists(relevant))
			names := entsql.Select(repos.C(repository.FieldFullName)).From(repos)
			repository.IDIn(ids...)(names)
			association = entsql.Or(association, entsql.P(func(b *entsql.Builder) {
				writeField(b, "repository")
				b.WriteString(" IN (").Join(names).WriteString(")")
			}), entsql.In(out.C(notificationoutbox.FieldRepositoryFullName), names.Clone()))
			association = entsql.Or(association, entsql.P(func(b *entsql.Builder) {
				writeField(b, "repository_id")
				b.WriteString(" IN (")
				for i, id := range ids {
					if i > 0 {
						b.WriteString(", ")
					}
					b.Arg(id)
				}
				b.WriteString(")")
			}))
		}
		out.Where(entsql.And(
			entsql.Or(entsql.IsNull(out.C(notificationoutbox.FieldEventID)), entsql.NotIn(out.C(notificationoutbox.FieldEventID), protected)),
			entsql.P(func(b *entsql.Builder) {
				b.WriteString("COALESCE(")
				writeField(b, "kind")
				b.WriteString(", '') <> ").Arg(ForkSyncKind)
			}),
			association,
		))
	}
}

func (p repositoryCleanup) remove(ctx context.Context) error {
	// Outbox references the event and sometimes the work item, so remove it first.
	if _, err := p.queries["outbox"].remove(ctx); err != nil {
		return mapStoreError(err)
	}
	for _, key := range []string{"events", "review_settings", "work_items", "workflow_runs", "security_alerts", "sync_cursors", "snapshots"} {
		if _, err := p.queries[key].remove(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	return nil
}

func deleteRepositoryData(ctx context.Context, tx *entclient.Tx, id string) ([]string, error) {
	plan, err := planRepositoryCleanup(ctx, tx.Client(), []string{id}, false)
	if err != nil {
		return nil, mapStoreError(err)
	}
	if err := plan.remove(ctx); err != nil {
		return nil, err
	}
	return plan.settings, mapStoreError(tx.Repository.DeleteOneID(id).Exec(ctx))
}

func buildMonitorCleanup(ctx context.Context, client *entclient.Client, id int64, mode MonitorCleanupMode) (MonitorCleanupPreview, repositoryCleanup, error) {
	preview := MonitorCleanupPreview{InstallationID: id, Mode: mode, Repositories: []Repository{}, Counts: map[string]int{}}
	if !mode.Valid() || id <= 0 {
		return preview, repositoryCleanup{}, ErrNotFound
	}
	ownership, err := loadMonitorOwnership(ctx, client)
	if err != nil {
		return preview, repositoryCleanup{}, err
	}
	idx := slices.IndexFunc(ownership.targets.Organizations, func(in GitHubInstallation) bool { return in.InstallationID == id })
	if idx < 0 {
		return preview, repositoryCleanup{}, ErrNotFound
	}
	ids := make([]string, 0, len(ownership.repositories[id]))
	owned := ownership.repositories[id]
	slices.SortFunc(owned, func(a, b Repository) int { return strings.Compare(a.ID, b.ID) })
	for _, repo := range owned {
		if mode != MonitorCleanupBaseline || (repo.BaselineFinishedAt == nil && (repo.SyncStatus == SyncStatusBaseline || repo.BaselineStartedAt != nil)) {
			preview.Repositories = append(preview.Repositories, repo)
			ids = append(ids, repo.ID)
		}
	}
	plan, err := planRepositoryCleanup(ctx, client, ids, true)
	if err != nil {
		return preview, plan, mapStoreError(err)
	}
	preview.Counts["repositories"] = len(ids)
	for key, operation := range plan.queries {
		n, err := operation.count(ctx)
		if err != nil {
			return preview, plan, mapStoreError(err)
		}
		preview.Counts[key] = n
	}
	encoded, err := json.Marshal(struct {
		Installation GitHubInstallation
		Preview      MonitorCleanupPreview
		Scope        []Repository
	}{ownership.targets.Organizations[idx], preview, owned})
	if err != nil {
		return preview, plan, err
	}
	preview.Confirmation = fmt.Sprintf("%x", sha256.Sum256(encoded))
	return preview, plan, nil
}

func (s *repositoryStore) PreviewMonitorCleanup(ctx context.Context, id int64, mode MonitorCleanupMode) (MonitorCleanupPreview, error) {
	preview, _, err := buildMonitorCleanup(ctx, s.client, id, mode)
	return preview, err
}

func (s *repositoryStore) ApplyMonitorCleanup(ctx context.Context, id int64, mode MonitorCleanupMode, confirmation string) error {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	defer tx.Rollback()
	// Acquire the installation row lock before reading the deletion scope. SQLite
	// also takes its writer reservation on this statement if the binding is absent.
	match := githubinstallation.InstallationIDEQ(id)
	if _, err := tx.GitHubInstallation.Update().Where(match).AddAccountID(0).Save(ctx); err != nil {
		return mapStoreError(err)
	}
	preview, plan, err := buildMonitorCleanup(ctx, tx.Client(), id, mode)
	if err != nil {
		return err
	}
	if confirmation != preview.Confirmation {
		return ErrConflict
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := tx.GitHubInstallation.Update().Where(match).SetMonitorEnabled(false).Save(ctx); err != nil {
		return mapStoreError(err)
	}
	fenceKey := monitorCleanupFenceKey(id)
	if err := writeMonitorFence(ctx, tx.Client(), id, now); err != nil {
		return err
	}
	// Baseline-only deletion still stops monitoring for the whole installation.
	stopPlan := plan
	if mode == MonitorCleanupBaseline {
		_, stopPlan, err = buildMonitorCleanup(ctx, tx.Client(), id, MonitorCleanupStop)
		if err != nil {
			return err
		}
	}
	if _, err := tx.NotificationOutbox.Update().Where(stopPlan.outbox, notificationoutbox.StatusIn(OutboxPending, OutboxSending)).
		SetStatus(OutboxCancelled).SetSuppressedReason(MonitorScopeDisabledReason).SetUpdatedAt(now).Save(ctx); err != nil {
		return mapStoreError(err)
	}
	if mode != MonitorCleanupStop {
		if err := plan.remove(ctx); err != nil {
			return err
		}
		for batch := range slices.Chunk(preview.Repositories, 250) {
			matches := make([]predicate.Repository, 0, len(batch))
			for _, repo := range batch {
				binding := repository.InstallationIDIsNil()
				if repo.InstallationID != nil {
					binding = repository.InstallationIDEQ(*repo.InstallationID)
				}
				match := repository.And(repository.IDEQ(repo.ID), binding, repository.SyncStatusEQ(repo.SyncStatus))
				if mode == MonitorCleanupBaseline {
					match = repository.And(match, repository.BaselineFinishedAtIsNil())
				}
				matches = append(matches, match)
			}
			n, err := tx.Repository.Delete().Where(repository.TypeEQ(RepositoryTypeInstallation), repository.Or(matches...)).Exec(ctx)
			if err != nil {
				return mapStoreError(err)
			}
			if n != len(batch) {
				return ErrConflict
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return mapStoreError(err)
	}
	s.onScopeInvalidate()
	s.invalidateSetting(fenceKey)
	if mode != MonitorCleanupStop {
		for _, key := range plan.settings {
			s.invalidateSetting(key)
		}
	}
	return nil
}
