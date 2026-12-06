package webhooksvc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestManualAndQueuedReviewRespectModuleCapabilities(t *testing.T) {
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

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("denied review must not call GitHub")
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(remote.Close)
	svc := &Service{
		Store: data,
		AI: &ai.Client{
			Enabled:           true,
			CodeReviewEnabled: true,
			APIKey:            "test-key",
			Model:             "gpt-4o-mini",
		},
		GitHub: &githubx.AppClient{AppID: 1234, BaseURL: remote.URL, HTTP: remote.Client()},
	}
	for _, enabled := range []bool{false, true} {
		if _, err := data.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
			AccountID: inst.AccountID, Module: store.ModuleAIReview, Enabled: enabled,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.TriggerWorkItemReview(ctx, item.ID); !errors.Is(err, ErrReviewUnavailable) {
			t.Errorf("expected unavailable manual review when manual capability disabled (module enabled=%v), got %v", enabled, err)
		}
		if err := svc.checkReviewScope(ctx, prReviewRequest{repository: repo, startedAt: time.Now().UTC()}); !errors.Is(err, ErrReviewUnavailable) {
			t.Errorf("expected queued manual review to recheck capability (module enabled=%v), got %v", enabled, err)
		}
		if err := svc.checkReviewScope(ctx, prReviewRequest{repository: repo, automatic: true, startedAt: time.Now().UTC()}); !errors.Is(err, ErrReviewUnavailable) {
			t.Errorf("expected queued automatic review to recheck capability (module enabled=%v), got %v", enabled, err)
		}
	}
}
