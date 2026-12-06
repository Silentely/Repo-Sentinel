package forksync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

const syncPRMarkerPrefix = "<!-- reposentinel:fork-sync:"

type syncPRIntent struct {
	Nonce          string      `json:"nonce"`
	AppID          int64       `json:"app_id"`
	BotLogin       string      `json:"bot_login"`
	InstallationID int64       `json:"installation_id"`
	RepositoryID   int64       `json:"repository_id"`
	ParentID       int64       `json:"parent_id"`
	BaseRef        string      `json:"base_ref"`
	BaseSHA        string      `json:"base_sha"`
	HeadRef        string      `json:"head_ref"`
	HeadSHA        string      `json:"head_sha"`
	ExpiresAt      time.Time   `json:"expires_at"`
	Generated      *syncPRText `json:"generated,omitempty"`
	Pending        *syncPRText `json:"pending,omitempty"`
}

type syncPRText struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

func syncPRIntentKey(repositoryID int64) string {
	return "fork_sync.pr_intent." + strconv.FormatInt(repositoryID, 10)
}

func branchPRIntentKey(repositoryID int64, base, head string) string {
	hash := sha256.Sum256([]byte(base + "\x00" + head))
	return fmt.Sprintf("%s.%x", syncPRIntentKey(repositoryID), hash)
}

func loadPRIntent(ctx context.Context, settings store.SettingsStore, repositoryID int64, base, head string) (store.SystemSetting, error) {
	row, err := settings.Get(ctx, branchPRIntentKey(repositoryID, base, head))
	if errors.Is(err, store.ErrNotFound) {
		return settings.Get(ctx, syncPRIntentKey(repositoryID))
	}
	return row, err
}

func (i syncPRIntent) marker() string {
	return syncPRMarkerPrefix + i.Nonce + " -->"
}

// recordSyncPRIntent stores correlation state before the HTTP request so a
// valid webhook can be recognized even if it arrives before the API response.
func (s *Service) recordSyncPRIntent(ctx context.Context, installationID int64, fork githubx.ForkDetails, branches branchPair, inspection Inspection) (string, error) {
	if fork.Parent == nil || fork.ID <= 0 || fork.Parent.ID <= 0 || installationID <= 0 ||
		branches.Target == "" || branches.Source == "" || inspection.ForkSHA == "" || inspection.ParentSHA == "" {
		return "", errors.New("invalid Fork Sync PR intent")
	}
	token, err := s.GitHub.AppJWT()
	if err != nil {
		return "", err
	}
	var app struct {
		ID   int64  `json:"id"`
		Slug string `json:"slug"`
	}
	if _, err := s.GitHub.DoJSON(ctx, http.MethodGet, "/app", token, &app); err != nil {
		return "", err
	}
	if app.ID <= 0 || !githubx.ValidGitHubUsername(app.Slug) {
		return "", errors.New("GitHub App identity is unavailable")
	}
	intent := syncPRIntent{
		Nonce: ulid.Make().String(), AppID: app.ID, BotLogin: app.Slug + "[bot]", InstallationID: installationID,
		RepositoryID: fork.ID, ParentID: fork.Parent.ID, BaseRef: branches.Target, BaseSHA: inspection.ForkSHA,
		HeadRef: branches.Source, HeadSHA: inspection.ParentSHA, ExpiresAt: time.Now().UTC().Add(24 * time.Hour),
	}
	input := githubx.ForkSyncPullRequestInput{Repository: fork.FullName, ParentRepository: fork.Parent.FullName,
		Base: branches.Target, Head: branches.Source}
	intent.Generated = &syncPRText{Title: "Sync upstream " + fork.Parent.FullName,
		Body: syncPRBody(input, inspection.ForkSHA, inspection.ParentSHA) + "\n\n" + intent.marker()}
	if err := s.saveSyncPRIntent(ctx, intent); err != nil {
		return "", err
	}
	return intent.marker(), nil
}

func (s *Service) saveSyncPRIntent(ctx context.Context, intent syncPRIntent) error {
	body, err := json.Marshal(intent)
	if err != nil {
		return err
	}
	_, err = s.Store.Settings().Upsert(ctx, store.SystemSetting{
		Key: branchPRIntentKey(intent.RepositoryID, intent.BaseRef, intent.HeadRef), ValueJSON: body, UpdatedBy: NotificationKind,
	})
	return err
}

func (s *Service) refreshSyncPR(ctx context.Context, installationID int64, readToken string, fork githubx.ForkDetails,
	inspection Inspection, pr githubx.ForkSyncPullRequest, input githubx.ForkSyncPullRequestInput, authorize writeAccess, beforeWrite func(context.Context) error) error {
	row, err := loadPRIntent(ctx, s.Store.Settings(), fork.ID, input.Base, input.Head)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var intent syncPRIntent
	if json.Unmarshal(row.ValueJSON, &intent) != nil || intent.Nonce == "" || intent.BotLogin == "" || intent.AppID != s.GitHub.AppID ||
		intent.InstallationID != installationID || intent.RepositoryID != fork.ID || intent.ParentID != fork.Parent.ID ||
		intent.BaseRef != input.Base || intent.HeadRef != input.Head {
		return nil
	}
	if intent.Generated == nil {
		intent.Generated = &syncPRText{Title: input.Title, Body: syncPRBody(input, intent.BaseSHA, intent.HeadSHA) + "\n\n" + intent.marker()}
	}
	desired := syncPRText{Title: input.Title, Body: input.Body + "\n\n" + intent.marker()}
	isOwned := func(pr githubx.ForkSyncPullRequest) bool {
		return strings.EqualFold(pr.Author, intent.BotLogin) && (pr.AppID == 0 || pr.AppID == intent.AppID) &&
			pr.State == "open" && pr.Base.Repository.ID == intent.RepositoryID && pr.Head.Repository.ID == intent.ParentID &&
			pr.Base.Ref == intent.BaseRef && pr.Head.Ref == intent.HeadRef
	}
	if !isOwned(pr) {
		return nil
	}
	live, err := s.GitHub.GetForkSyncPullRequest(ctx, readToken, input.Repository, pr.Number)
	if err != nil {
		return err
	}
	current := syncPRText{Title: live.Title, Body: live.Body}
	if !isOwned(live) || current == desired ||
		(current != *intent.Generated && (intent.Pending == nil || current != *intent.Pending)) {
		return nil
	}
	token, err := authorize(ctx, "pull_requests")
	if err != nil || token == "" {
		return err
	}
	if err := verifyHeads(ctx, s.GitHub, readToken, fork, branchPair{Source: input.Head, Target: input.Base}, inspection); err != nil {
		return err
	}
	// Keep both snapshots so a lost PATCH response can be reconciled next run.
	intent.Generated, intent.Pending = &current, &desired
	if err := s.saveSyncPRIntent(ctx, intent); err != nil {
		return err
	}
	live, err = s.GitHub.GetForkSyncPullRequest(ctx, readToken, input.Repository, pr.Number)
	if err != nil {
		return err
	}
	if !isOwned(live) || live.Title != current.Title || live.Body != current.Body {
		return nil
	}
	if err := beforeWrite(ctx); err != nil {
		return err
	}
	return s.GitHub.UpdateForkSyncPullRequest(ctx, token, input.Repository, pr.Number, desired.Title, desired.Body)
}

type syncPRWebhookActor struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

type syncPRWebhookRepo struct {
	ID int64 `json:"id"`
}

type syncPRWebhookRef struct {
	Ref        string            `json:"ref"`
	SHA        string            `json:"sha"`
	Repository syncPRWebhookRepo `json:"repo"`
}

type syncPRWebhook struct {
	Action       string             `json:"action"`
	Repository   syncPRWebhookRepo  `json:"repository"`
	Installation syncPRWebhookRepo  `json:"installation"`
	Sender       syncPRWebhookActor `json:"sender"`
	PullRequest  struct {
		Number    int                `json:"number"`
		UpdatedAt time.Time          `json:"updated_at"`
		URL       string             `json:"html_url"`
		Body      string             `json:"body"`
		User      syncPRWebhookActor `json:"user"`
		Base      syncPRWebhookRef   `json:"base"`
		Head      syncPRWebhookRef   `json:"head"`
		App       syncPRWebhookRepo  `json:"performed_via_github_app"`
	} `json:"pull_request"`
}

// IsSyncPROpened verifies attribution of a signed GitHub webhook to a durable
// Fork Sync write intent. A missing or mismatched claim leaves normal event
// handling in place. Other webhook actions and event types are unaffected.
func IsSyncPROpened(ctx context.Context, settings store.SettingsStore, eventType string, body []byte) bool {
	if settings == nil || eventType != "pull_request" || !bytes.Contains(body, []byte("reposentinel:fork-sync:")) {
		return false
	}
	var webhook syncPRWebhook
	if json.Unmarshal(body, &webhook) != nil || webhook.Action != "opened" || webhook.Repository.ID <= 0 ||
		webhook.Installation.ID <= 0 || webhook.PullRequest.Number <= 0 ||
		webhook.Sender.Type != "Bot" || webhook.PullRequest.User.Type != "Bot" {
		return false
	}
	return matchesSyncPRIntent(ctx, settings, webhook, true)
}

func matchesSyncPRIntent(ctx context.Context, settings store.SettingsStore, webhook syncPRWebhook, opened bool) bool {
	row, err := loadPRIntent(ctx, settings, webhook.Repository.ID, webhook.PullRequest.Base.Ref, webhook.PullRequest.Head.Ref)
	if err != nil {
		return false
	}
	var intent syncPRIntent
	if json.Unmarshal(row.ValueJSON, &intent) != nil || intent.Nonce == "" || intent.AppID <= 0 ||
		intent.BotLogin == "" || !intent.ExpiresAt.After(time.Now().UTC()) {
		return false
	}
	pr := webhook.PullRequest
	return (!opened || (webhook.Sender.Type == "Bot" && strings.EqualFold(webhook.Sender.Login, intent.BotLogin))) && pr.User.Type == "Bot" && strings.EqualFold(pr.User.Login, intent.BotLogin) &&
		(pr.App.ID == 0 || pr.App.ID == intent.AppID) && strings.Contains(pr.Body, intent.marker()) &&
		intent.InstallationID == webhook.Installation.ID && intent.RepositoryID == webhook.Repository.ID &&
		intent.RepositoryID == pr.Base.Repository.ID && intent.ParentID == pr.Head.Repository.ID &&
		intent.BaseRef == pr.Base.Ref && intent.HeadRef == pr.Head.Ref && (!opened || (intent.BaseSHA == pr.Base.SHA && intent.HeadSHA == pr.Head.SHA))
}
