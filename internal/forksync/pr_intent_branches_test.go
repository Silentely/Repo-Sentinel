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
