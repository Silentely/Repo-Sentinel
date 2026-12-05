package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncstate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
)

// ForkSyncState represents the last observed state of a GitHub App-authorized fork.
type ForkSyncState struct {
	GitHubRepoID        int64      `json:"github_repo_id"`
	InstallationID      int64      `json:"installation_id"`
	FullName            string     `json:"full_name"`
	DefaultBranch       string     `json:"default_branch"`
	ParentRepoID        int64      `json:"parent_repo_id"`
	ParentFullName      string     `json:"parent_full_name"`
	ParentDefaultBranch string     `json:"parent_default_branch"`
	SourceRepoID        int64      `json:"source_repo_id"`
	SourceFullName      string     `json:"source_full_name"`
	SourceDefaultBranch string     `json:"source_default_branch"`
	Visibility          string     `json:"visibility"`
	Archived            bool       `json:"archived"`
	Disabled            bool       `json:"disabled"`
	Authorized          bool       `json:"authorized"`
	ContentsRead        bool       `json:"contents_read"`
	ContentsWrite       bool       `json:"contents_write"`
	PullRequestsRead    bool       `json:"pull_requests_read"`
	PullRequestsWrite   bool       `json:"pull_requests_write"`
	WorkflowsRead       bool       `json:"workflows_read"`
	WorkflowsWrite      bool       `json:"workflows_write"`
	Status              string     `json:"status"`
	ErrorCode           string     `json:"error_code,omitempty"`
	ErrorMessage        string     `json:"error_message,omitempty"`
	ForkSHA             string     `json:"fork_sha"`
	UpstreamSHA         string     `json:"upstream_sha"`
	Ahead               int        `json:"ahead"`
	Behind              int        `json:"behind"`
	PRNumber            int        `json:"pr_number"`
	PRURL               string     `json:"pr_url"`
	LastCheckedAt       *time.Time `json:"last_checked_at,omitempty"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// ForkSyncObservation identifies the state read before collecting GitHub data.
type ForkSyncObservation struct {
	StateUpdatedAt        time.Time
	InstallationUpdatedAt time.Time
}

type ForkSyncStateStore interface {
	// Upsert replaces the snapshot for a GitHub repository ID.
	Upsert(context.Context, ForkSyncState) (ForkSyncState, error)
	// UpsertObserved writes only if no newer repository state has been persisted.
	UpsertObserved(context.Context, ForkSyncState, ForkSyncObservation) (ForkSyncState, error)
	Invalidate(context.Context, int64, int64, bool, bool) error
	Get(context.Context, int64) (ForkSyncState, error)
	List(context.Context, ListFilter) ([]ForkSyncState, PageResult, error)
	ListForInstallations(context.Context, []int64, ListFilter) ([]ForkSyncState, PageResult, error)
}

type forkSyncStateStore struct {
	store  *storeImpl
	client *entclient.Client
	driver dialect.Driver
}

func (s *storeImpl) ForkSyncStates() ForkSyncStateStore {
	return &forkSyncStateStore{store: s, client: s.client, driver: s.driver}
}

func (s *forkSyncStateStore) Upsert(ctx context.Context, in ForkSyncState) (ForkSyncState, error) {
	return s.upsert(ctx, in, nil)
}

func (s *forkSyncStateStore) UpsertObserved(ctx context.Context, in ForkSyncState, expected ForkSyncObservation) (ForkSyncState, error) {
	return s.upsert(ctx, in, &expected)
}

func (s *forkSyncStateStore) upsert(ctx context.Context, in ForkSyncState, expected *ForkSyncObservation) (ForkSyncState, error) {
	if in.GitHubRepoID <= 0 || in.InstallationID <= 0 {
		return ForkSyncState{}, fmt.Errorf("fork sync state requires positive repository and installation IDs")
	}
	if (in.Authorized || expected != nil) && !s.store.inTx {
		var saved ForkSyncState
		err := s.store.WithTx(ctx, func(tx Store) error {
			var err error
			saved, err = tx.ForkSyncStates().(*forkSyncStateStore).upsert(ctx, in, expected)
			return err
		})
		return saved, err
	}
	invalidInstallation := false
	if in.Authorized {
		// Lock the installation before writing its snapshot, in the same order
		// as Uninstall. SQLite serializes the write transactions.
		installation := s.client.GitHubInstallation.Query().Where(
			githubinstallation.InstallationIDEQ(in.InstallationID), githubinstallation.SuspendedNEQ("true"))
		if s.driver.Dialect() == dialect.Postgres {
			installation.Where(func(selector *entsql.Selector) { selector.ForUpdate() })
		}
		active, err := installation.Only(ctx)
		if err != nil && !entclient.IsNotFound(err) {
			return ForkSyncState{}, mapStoreError(err)
		}
		if active != nil && !active.Revoked && !active.ForkSyncEnabled && expected != nil {
			return ForkSyncState{}, ErrConflict
		}
		invalidInstallation = active == nil || active.Revoked || (expected != nil && !active.UpdatedAt.Equal(expected.InstallationUpdatedAt))
		if invalidInstallation {
			if expected != nil && expected.StateUpdatedAt.IsZero() {
				return ForkSyncState{}, ErrConflict
			}
			in.Authorized, in.Status = false, "unauthorized"
		}
	}
	// PostgreSQL stores timestamps at microsecond precision.
	in.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
	if !in.Authorized || in.Archived || in.Disabled {
		in.ContentsRead, in.ContentsWrite = false, false
		in.PullRequestsRead, in.PullRequestsWrite = false, false
		in.WorkflowsRead, in.WorkflowsWrite = false, false
	}
	dialectSQL := entsql.Dialect(s.driver.Dialect())
	table := dialectSQL.Table(forksyncstate.Table)
	conflict := []entsql.ConflictOption{entsql.ConflictColumns(forksyncstate.FieldID), entsql.ResolveWithNewValues()}
	if expected != nil {
		if expected.StateUpdatedAt.IsZero() {
			// An absent row cannot be locked in PostgreSQL. A competing insert wins.
			conflict = []entsql.ConflictOption{entsql.ConflictColumns(forksyncstate.FieldID), entsql.DoNothing()}
		} else {
			query := s.client.ForkSyncState.Query().Where(forksyncstate.IDEQ(in.GitHubRepoID))
			if s.driver.Dialect() == dialect.Postgres {
				query.Where(func(selector *entsql.Selector) { selector.ForUpdate() })
			}
			current, err := query.Only(ctx)
			if entclient.IsNotFound(err) || (err == nil && !current.UpdatedAt.Equal(expected.StateUpdatedAt)) {
				return ForkSyncState{}, ErrConflict
			}
			if err != nil {
				return ForkSyncState{}, mapStoreError(err)
			}
			if invalidInstallation {
				// Keep the original binding and inspection data when the target is stale.
				if err := s.Invalidate(ctx, in.GitHubRepoID, in.InstallationID, false, false); err != nil {
					return ForkSyncState{}, err
				}
				return s.Get(ctx, in.GitHubRepoID)
			}
			if !in.Authorized && current.InstallationID != in.InstallationID {
				return ForkSyncState{}, ErrConflict
			}
		}
	} else {
		// Rebinding requires an observation of the target installation version.
		eligible := entsql.EQ(table.C(forksyncstate.FieldInstallationID), in.InstallationID)
		if in.Authorized {
			eligible = entsql.And(eligible, entsql.NEQ(table.C(forksyncstate.FieldStatus), "unauthorized"))
			if !in.Archived && !in.Disabled {
				eligible = entsql.And(eligible,
					entsql.EQ(table.C(forksyncstate.FieldArchived), false),
					entsql.EQ(table.C(forksyncstate.FieldDisabled), false),
				)
			}
		}
		conflict = append(conflict, entsql.UpdateWhere(eligible))
	}
	// An atomic upsert preserves the stable GitHub ID across discovery and retries.
	query, args := dialectSQL.Insert(forksyncstate.Table).Columns(
		forksyncstate.FieldID, forksyncstate.FieldInstallationID, forksyncstate.FieldFullName,
		forksyncstate.FieldDefaultBranch, forksyncstate.FieldParentRepoID,
		forksyncstate.FieldParentFullName, forksyncstate.FieldParentDefaultBranch,
		forksyncstate.FieldSourceRepoID, forksyncstate.FieldSourceFullName,
		forksyncstate.FieldSourceDefaultBranch, forksyncstate.FieldVisibility,
		forksyncstate.FieldArchived, forksyncstate.FieldDisabled, forksyncstate.FieldAuthorized,
		forksyncstate.FieldContentsRead, forksyncstate.FieldContentsWrite, forksyncstate.FieldPullRequestsRead, forksyncstate.FieldPullRequestsWrite, forksyncstate.FieldWorkflowsRead, forksyncstate.FieldWorkflowsWrite,
		forksyncstate.FieldStatus, forksyncstate.FieldErrorCode, forksyncstate.FieldErrorMessage, forksyncstate.FieldForkSha, forksyncstate.FieldUpstreamSha,
		forksyncstate.FieldAhead, forksyncstate.FieldBehind, forksyncstate.FieldPrNumber, forksyncstate.FieldPrURL, forksyncstate.FieldLastCheckedAt,
		forksyncstate.FieldLastSyncedAt, forksyncstate.FieldUpdatedAt,
	).Values(
		in.GitHubRepoID, in.InstallationID, in.FullName, in.DefaultBranch,
		in.ParentRepoID, in.ParentFullName, in.ParentDefaultBranch, in.SourceRepoID,
		in.SourceFullName, in.SourceDefaultBranch, in.Visibility, in.Archived, in.Disabled,
		in.Authorized, in.ContentsRead, in.ContentsWrite, in.PullRequestsRead, in.PullRequestsWrite, in.WorkflowsRead, in.WorkflowsWrite, in.Status, in.ErrorCode, in.ErrorMessage, in.ForkSHA, in.UpstreamSHA, in.Ahead, in.Behind, in.PRNumber, in.PRURL,
		in.LastCheckedAt, in.LastSyncedAt, in.UpdatedAt,
	).OnConflict(conflict...).Query()
	var result sql.Result
	if err := s.driver.Exec(ctx, query, args, &result); err != nil {
		return ForkSyncState{}, mapStoreError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return ForkSyncState{}, mapStoreError(err)
	}
	if n == 0 {
		return ForkSyncState{}, ErrConflict
	}
	return in, nil
}

// Invalidate clears effective permissions while preserving inspection history.
// A delivery from a previous installation cannot change a rebound repository.
func (s *forkSyncStateStore) Invalidate(ctx context.Context, repoID, installationID int64, archived, disabled bool) error {
	if repoID <= 0 || installationID <= 0 {
		return nil
	}
	// For a fork with no state yet, changing the installation revision fences
	// inventory already in flight without creating rows for ordinary repositories.
	if installationID > 0 && (archived || disabled) {
		if err := s.client.GitHubInstallation.Update().Where(githubinstallation.InstallationIDEQ(installationID)).
			SetUpdatedAt(time.Now().UTC()).Exec(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	update := s.client.ForkSyncState.Update().
		Where(forksyncstate.IDEQ(repoID), forksyncstate.InstallationIDEQ(installationID)).
		SetContentsRead(false).SetContentsWrite(false).
		SetPullRequestsRead(false).SetPullRequestsWrite(false).
		SetWorkflowsRead(false).SetWorkflowsWrite(false).
		SetUpdatedAt(time.Now().UTC())
	if archived || disabled {
		update.SetStatus("skipped")
		if archived {
			update.SetArchived(true)
		}
		if disabled {
			update.SetDisabled(true)
		}
	} else {
		update.SetAuthorized(false).SetStatus("unauthorized")
	}
	_, err := update.Save(ctx)
	return mapStoreError(err)
}

func (s *forkSyncStateStore) Get(ctx context.Context, githubRepoID int64) (ForkSyncState, error) {
	row, err := s.client.ForkSyncState.Get(ctx, githubRepoID)
	if err != nil {
		return ForkSyncState{}, mapStoreError(err)
	}
	return forkSyncStateFromEntity(row), nil
}

func (s *forkSyncStateStore) List(ctx context.Context, f ListFilter) ([]ForkSyncState, PageResult, error) {
	return s.list(ctx, nil, f)
}

func (s *forkSyncStateStore) ListForInstallations(ctx context.Context, installationIDs []int64, f ListFilter) ([]ForkSyncState, PageResult, error) {
	if len(installationIDs) == 0 {
		f = NormalizeListFilter(f)
		return []ForkSyncState{}, PageResult{Page: f.Page, PerPage: f.PerPage}, nil
	}
	return s.list(ctx, installationIDs, f)
}

func (s *forkSyncStateStore) list(ctx context.Context, installationIDs []int64, f ListFilter) ([]ForkSyncState, PageResult, error) {
	f = NormalizeListFilter(f)
	q := s.client.ForkSyncState.Query()
	if installationIDs != nil {
		q.Where(forksyncstate.InstallationIDIn(installationIDs...))
	}
	if f.Status != "" {
		q.Where(forksyncstate.StatusEQ(f.Status))
	}
	if search := strings.TrimSpace(f.SearchText); search != "" {
		q.Where(forksyncstate.Or(
			forksyncstate.FullNameContainsFold(search),
			forksyncstate.ParentFullNameContainsFold(search),
		))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	switch f.Sort {
	case "name":
		q.Order(forksyncstate.ByFullName())
	case "behind":
		q.Order(forksyncstate.ByBehind(entsql.OrderDesc()))
	case "last_checked_at":
		q.Order(forksyncstate.ByLastCheckedAt(entsql.OrderDesc(), entsql.OrderNullsLast()))
	}
	rows, err := q.Order(forksyncstate.ByID()).Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	items := make([]ForkSyncState, 0, len(rows))
	for _, row := range rows {
		items = append(items, forkSyncStateFromEntity(row))
	}
	return items, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func forkSyncStateFromEntity(row *entclient.ForkSyncState) ForkSyncState {
	return ForkSyncState{
		GitHubRepoID: row.ID, InstallationID: row.InstallationID, FullName: row.FullName,
		DefaultBranch: row.DefaultBranch, ParentRepoID: row.ParentRepoID, ParentFullName: row.ParentFullName,
		ParentDefaultBranch: row.ParentDefaultBranch, SourceRepoID: row.SourceRepoID,
		SourceFullName: row.SourceFullName, SourceDefaultBranch: row.SourceDefaultBranch, Visibility: row.Visibility,
		Archived: row.Archived, Disabled: row.Disabled, Authorized: row.Authorized,
		ContentsRead: row.ContentsRead, ContentsWrite: row.ContentsWrite,
		PullRequestsRead: row.PullRequestsRead, PullRequestsWrite: row.PullRequestsWrite,
		WorkflowsRead: row.WorkflowsRead, WorkflowsWrite: row.WorkflowsWrite,
		Status: row.Status, ErrorCode: row.ErrorCode, ErrorMessage: row.ErrorMessage, ForkSHA: row.ForkSha, UpstreamSHA: row.UpstreamSha,
		Ahead: row.Ahead, Behind: row.Behind, PRNumber: row.PrNumber, PRURL: row.PrURL, LastCheckedAt: row.LastCheckedAt,
		LastSyncedAt: row.LastSyncedAt, UpdatedAt: row.UpdatedAt,
	}
}
