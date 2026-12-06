package forksync

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestBranchPolicyRejectsStaleTasks(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "mappings.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 42, InstallationID: 1}); err != nil {
		t.Fatal(err)
	}
	mappings := data.ForkSyncBranchMappings()
	original := store.ForkSyncBranchMapping{SourceBranch: "dev", TargetBranch: "dev", Enabled: true}
	policy := RepositoryPolicy{Strategy: Direct, PeriodMinutes: 60}
	for _, tc := range []struct {
		name string
		rows []store.ForkSyncBranchMapping
	}{
		{"disabled", []store.ForkSyncBranchMapping{{SourceBranch: "dev", TargetBranch: "dev"}}},
		{"strategy changed", []store.ForkSyncBranchMapping{{SourceBranch: "dev", TargetBranch: "dev", Enabled: true, Strategy: "pr"}}},
		{"deleted", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := mappings.Replace(ctx, 42, 1, []store.ForkSyncBranchMapping{original}); err != nil {
				t.Fatal(err)
			}
			rows, err := mappings.List(ctx, 42)
			if err != nil || len(rows) != 1 {
				t.Fatalf("list mappings: %+v, %v", rows, err)
			}
			task := candidate{item: store.ForkSyncRunItem{GitHubRepoID: 42}, mapping: rows[0], policy: policy}
			if err := checkBranchPolicy(ctx, data, task, policy); err != nil {
				t.Fatalf("current task rejected: %v", err)
			}
			if err := mappings.Replace(ctx, 42, 1, tc.rows); err != nil {
				t.Fatal(err)
			}
			if err := checkBranchPolicy(ctx, data, task, policy); !errors.Is(err, errBranchPolicyChanged) {
				t.Fatalf("stale task check returned %v", err)
			}
		})
	}
}

func TestBranchWriteLeaseFencesByTarget(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "leases.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	first, err := acquireBranchWriteLease(ctx, data.Leases(), 42, "release/next", "first", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer first.release(ctx)
	if _, err := acquireBranchWriteLease(ctx, data.Leases(), 42, "release/next", "second", time.Minute); !errors.Is(err, errBranchWriteBusy) {
		t.Fatalf("second writer accepted: %v", err)
	}
	other, err := acquireBranchWriteLease(ctx, data.Leases(), 42, "dev", "second", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	other.release(ctx)
	if err := first.check(ctx); err != nil {
		t.Fatal(err)
	}
	first.release(ctx)
	replacement, err := acquireBranchWriteLease(ctx, data.Leases(), 42, "release/next", "second", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.release(ctx)
	if err := first.check(ctx); !errors.Is(err, errBranchWriteBusy) {
		t.Fatalf("stale lease accepted: %v", err)
	}
}

func TestMappingPeriodAndDisabledInstallationScheduling(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "period.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1, AccountID: 11, AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 42, InstallationID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := data.Installations().SetModuleScope(ctx, 1, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 2, AccountID: 22, AccountType: "User"}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 43, InstallationID: 2}); err != nil {
		t.Fatal(err)
	}
	mappings := data.ForkSyncBranchMappings()
	if err := mappings.Replace(ctx, 43, 2, []store.ForkSyncBranchMapping{
		{SourceBranch: "main", TargetBranch: "main", Enabled: true, PeriodMinutes: 10},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mappings.Replace(ctx, 42, 1, []store.ForkSyncBranchMapping{
		{SourceBranch: "dev", TargetBranch: "dev", Enabled: true, PeriodMinutes: 5},
		{SourceBranch: "unstable", TargetBranch: "upstream-unstable", Enabled: true, PeriodMinutes: 30},
	}); err != nil {
		t.Fatal(err)
	}
	config := DefaultSettings()
	if period, err := SchedulingPeriod(ctx, data, config); err != nil || period != 5*time.Minute {
		t.Fatalf("mapping cadence: %s, %v", period, err)
	}
	rows, err := mappings.List(ctx, 42)
	if err != nil {
		t.Fatal(err)
	}
	checked := time.Now().Add(-6 * time.Minute)
	for _, row := range rows {
		item := store.ForkSyncRunItem{MappingID: row.ID, GitHubRepoID: 42, SourceBranch: row.SourceBranch,
			TargetBranch: row.TargetBranch, Status: "already_current", FinishedAt: &checked}
		if err := mappings.SaveResult(ctx, row, item); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{Store: data}
	task := candidate{item: store.ForkSyncRunItem{GitHubRepoID: 42}, install: store.GitHubInstallation{InstallationID: 1},
		policy: RepositoryPolicy{Strategy: Monitor, PeriodMinutes: 60}}
	due, err := service.branchCandidates(ctx, task, true)
	if err != nil || len(due) != 1 || due[0].mapping.SourceBranch != "dev" {
		t.Fatalf("independent mapping schedule: %+v, %v", due, err)
	}
	if err := data.Installations().SetModuleScope(ctx, 1, false, false); err != nil {
		t.Fatal(err)
	}
	if period, err := SchedulingPeriod(ctx, data, config); err != nil || period != 10*time.Minute {
		t.Fatalf("disabled organization changed cadence: %s, %v", period, err)
	}
}

func TestAggregateBranchMappingsKeepsIndependentResults(t *testing.T) {
	checked, synced := time.Now().UTC(), time.Now().UTC().Add(-time.Hour)
	state := store.ForkSyncState{GitHubRepoID: 42, InstallationID: 1, Authorized: true, ForkSHA: "legacy-sha"}
	result := AggregateBranchMappings(state, []store.ForkSyncBranchMapping{
		{InstallationID: 1, Enabled: true, LastSyncedAt: &synced, LastResult: &store.ForkSyncRunItem{Status: "already_current", FinishedAt: &checked}},
		{InstallationID: 1, Enabled: true, LastResult: &store.ForkSyncRunItem{Status: "failed", Behind: 3, ErrorCode: "target_branch_not_found"}},
		{InstallationID: 1, Enabled: false, LastResult: &store.ForkSyncRunItem{Status: "failed", Behind: 20}},
	})
	if !result.Authorized || result.ForkSHA != "" || result.Status != "failed" || result.Behind != 3 ||
		result.LastSyncedAt == nil || !result.LastSyncedAt.Equal(synced) {
		t.Fatalf("incorrect mapping aggregate: %+v", result)
	}
}
