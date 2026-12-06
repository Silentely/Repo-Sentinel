package forksync

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestPRIntentsRemainIndependentAndReadLegacyKey(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "intents.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	service := &Service{Store: data}
	intents := []syncPRIntent{
		{Nonce: "dev-intent", BaseRef: "dev", HeadRef: "dev"},
		{Nonce: "unstable-intent", BaseRef: "upstream-unstable", HeadRef: "unstable"},
		{Nonce: "legacy-intent", BaseRef: "main", HeadRef: "trunk"},
	}
	for i := range intents {
		intent := &intents[i]
		intent.AppID, intent.RepositoryID, intent.ParentID, intent.InstallationID = 42, 2, 3, 1
		intent.BotLogin, intent.BaseSHA, intent.HeadSHA = "sync[bot]", "before", "after"
		intent.ExpiresAt = time.Now().Add(time.Hour)
		if i == 2 {
			body, _ := json.Marshal(intent)
			_, err = data.Settings().Upsert(ctx, store.SystemSetting{Key: syncPRIntentKey(2), ValueJSON: body})
		} else {
			err = service.saveSyncPRIntent(ctx, *intent)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, intent := range intents {
		var webhook syncPRWebhook
		webhook.Action, webhook.Repository.ID, webhook.Installation.ID = "opened", 2, 1
		webhook.Sender.Login, webhook.Sender.Type = "sync[bot]", "Bot"
		pr := &webhook.PullRequest
		pr.Number, pr.Body = 7, intent.marker()
		pr.User.Login, pr.User.Type, pr.App.ID = "sync[bot]", "Bot", 42
		pr.Base.Ref, pr.Base.SHA, pr.Base.Repository.ID = intent.BaseRef, intent.BaseSHA, 2
		pr.Head.Ref, pr.Head.SHA, pr.Head.Repository.ID = intent.HeadRef, intent.HeadSHA, 3
		body, _ := json.Marshal(webhook)
		if !IsSyncPROpened(ctx, data.Settings(), "pull_request", body) {
			t.Fatalf("branch-specific or legacy intent lost: %s", intent.Nonce)
		}
		pr.Body = intents[0].marker() + intents[1].marker()
		pr.Head.Ref = "unconfigured"
		body, _ = json.Marshal(webhook)
		if IsSyncPROpened(ctx, data.Settings(), "pull_request", body) {
			t.Fatalf("another mapping's marker was accepted for %s", intent.Nonce)
		}
	}
}

func TestObservePullRequestLifecycleBeforeRunResult(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "pr.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 2, InstallationID: 1, Authorized: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	intent := syncPRIntent{Nonce: "fixture-intent", AppID: 42, RepositoryID: 2, ParentID: 3, InstallationID: 1,
		BotLogin: "sync[bot]", BaseRef: "dev", HeadRef: "dev", BaseSHA: "before", HeadSHA: "after", ExpiresAt: now.Add(time.Hour)}
	if err := (&Service{Store: data}).saveSyncPRIntent(ctx, intent); err != nil {
		t.Fatal(err)
	}
	mappings := data.ForkSyncBranchMappings()
	observe := func(action string, number int, at time.Time, attributed bool) {
		t.Helper()
		pr := map[string]any{"number": number, "updated_at": at}
		if attributed {
			pr["html_url"] = "https://github.com/fork/repo/pull/7"
			pr["body"] = intent.marker()
			pr["user"] = map[string]any{"login": "sync[bot]", "type": "Bot"}
			pr["base"] = map[string]any{"ref": "dev", "sha": "before", "repo": map[string]any{"id": 2}}
			pr["head"] = map[string]any{"ref": "dev", "sha": "after", "repo": map[string]any{"id": 3}}
		}
		body, _ := json.Marshal(map[string]any{"action": action, "repository": map[string]any{"id": 2},
			"installation": map[string]any{"id": 1}, "sender": map[string]any{"login": "sync[bot]", "type": "Bot"}, "pull_request": pr})
		if err := ObservePullRequestLifecycle(ctx, data, body, at); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(number int, open, attributed bool) {
		t.Helper()
		prs, err := mappings.PullRequests(ctx, 2)
		pr, exists := prs[number]
		if err != nil || !exists || pr.Open != open || (pr.URL != "") != attributed {
			t.Fatalf("PR %d state: %+v, %v", number, pr, err)
		}
	}
	observe("closed", 7, now.Add(time.Second), false)
	assert(7, false, false)
	observe("opened", 7, now, true)
	assert(7, false, true)
	observe("reopened", 7, now.Add(2*time.Second), false)
	assert(7, true, true)
	observe("closed", 7, now.Add(time.Second), false)
	assert(7, true, true)
	observe("opened", 8, now, true)
	assert(8, true, true)
	observe("opened", 88, now, false)
	prs, err := mappings.PullRequests(ctx, 2)
	if _, known := prs[88]; err != nil || known {
		t.Fatalf("ordinary PR was attributed: %+v, %v", prs[88], err)
	}
	observe("closed", 9, now, false)
	observe("reopened", 9, now.Add(time.Second), false)
	if err := mappings.SaveConfirmedPullRequest(ctx, 2, store.ForkSyncPullRequest{
		Number: 9, URL: "https://github.com/fork/repo/pull/9", InstallationID: 1, Open: true, ObservedAt: now.Add(-time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	assert(9, true, true)
}
