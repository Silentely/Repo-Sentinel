package webhooksvc

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestTriggerManualReviewDeniedWhenAIReviewModuleDisabled(t *testing.T) {
	ctx := context.Background()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "review_cap.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()

	inst, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 9101,
		AccountID:      9201,
		AccountLogin:   "review-owner",
		AccountType:    "User",
		MonitorEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		Type:           store.RepositoryTypeInstallation,
		InstallationID: &inst.ID,
		FullName:       "review-owner/app",
		Owner:          "review-owner",
		Name:           "app",
		MonitorEnabled: true,
		PrEnabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         inst.AccountID,
		Module:            store.ModuleAIReview,
		Enabled:           false,
		AutoEnabled:       false,
		ManualReadEnabled: false,
		WriteEnabled:      false,
	}); err != nil {
		t.Fatal(err)
	}
	item, _, err := data.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID:              "wi-review-cap-12",
		RepositoryID:    repo.ID,
		Kind:            store.WorkItemKindPR,
		Number:          12,
		Title:           "Refactor auth",
		State:           "open",
		Author:          "bob",
		SourceUpdatedAt: time.Now().UTC(),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	svc := &Service{
		Store: data,
		AI: &ai.Client{
			Enabled:           true,
			CodeReviewEnabled: true,
			APIKey:            "test-key",
			Model:             "gpt-4o-mini",
		},
		GitHub: githubx.NewAppClient(1234, ""),
	}

	_, err = svc.TriggerWorkItemReview(ctx, item.ID)
	if !errors.Is(err, ErrReviewUnavailable) {
		t.Fatalf("expected ErrReviewUnavailable when ai_review module disabled, got %v", err)
	}
}
