package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncrun"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncrunitem"
)

const (
	forkSyncQueued      = "queued"
	forkSyncRunning     = "running"
	forkSyncCancelled   = "cancelled"
	forkSyncInterrupted = "interrupted"
)

type ForkSyncRun struct {
	ID                string          `json:"id"`
	Trigger           string          `json:"trigger"`
	Mode              string          `json:"mode"`
	Status            string          `json:"status"`
	RequestedBy       string          `json:"requested_by"`
	ClaimToken        string          `json:"-"`
	Config            json.RawMessage `json:"config"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
	StartedAt         *time.Time      `json:"started_at,omitempty"`
	FinishedAt        *time.Time      `json:"finished_at,omitempty"`
	CancelRequestedAt *time.Time      `json:"cancel_requested_at,omitempty"`
}

type ForkSyncAttempt struct {
	Number     int       `json:"number"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	ErrorCode  string    `json:"error_code,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	Result     string    `json:"result"`
}

type ForkSyncRunItem struct {
	ID             string            `json:"id"`
	RunID          string            `json:"run_id"`
	GitHubRepoID   int64             `json:"github_repo_id"`
	MappingID      string            `json:"mapping_id,omitempty"`
	MappingVersion string            `json:"mapping_version,omitempty"`
	SourceBranch   string            `json:"source_branch,omitempty"`
	TargetBranch   string            `json:"target_branch,omitempty"`
	Repository     string            `json:"repository"`
	ParentFullName string            `json:"parent_full_name"`
	Strategy       string            `json:"strategy"`
	Status         string            `json:"status"`
	ErrorCode      string            `json:"error_code"`
	ErrorMessage   string            `json:"error_message"`
	ForkSHA        string            `json:"fork_sha"`
	UpstreamSHA    string            `json:"upstream_sha"`
	AfterSHA       string            `json:"after_sha"`
	PRURL          string            `json:"pr_url"`
	Attempts       int               `json:"attempts"`
	AttemptHistory []ForkSyncAttempt `json:"attempt_history,omitempty"`
	Ahead          int               `json:"ahead"`
	Behind         int               `json:"behind"`
	PRNumber       int               `json:"pr_number"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	FinishedAt     *time.Time        `json:"finished_at,omitempty"`
}

type ForkSyncRunStore interface {
	Enqueue(context.Context, ForkSyncRun) (ForkSyncRun, error)
	Get(context.Context, string) (ForkSyncRun, error)
	List(context.Context, ListFilter) ([]ForkSyncRun, PageResult, error)
	LatestFinishedSync(context.Context) (ForkSyncRun, error)
	// ClaimNext atomically assigns the oldest queued batch a private claim token.
	// The scheduler must hold the fork_sync lease before calling it.
	ClaimNext(context.Context) (ForkSyncRun, error)
	RequestCancel(context.Context, string) (ForkSyncRun, error)
	Finish(context.Context, string, string, string) error
	// InterruptRunning recovers a previous holder's running batch. Call only
	// after obtaining the exclusive fork_sync lease.
	InterruptRunning(context.Context) (int, error)
	AddItems(context.Context, string, string, []ForkSyncRunItem) error
	ListItems(context.Context, string, ListFilter) ([]ForkSyncRunItem, PageResult, error)
	ListMappingItems(context.Context, int64, string, ListFilter) ([]ForkSyncRunItem, PageResult, error)
	ItemCounts(context.Context, string) (map[string]int, error)
	StartItem(context.Context, string, string, string) error
	SaveAttempts(context.Context, string, string, ForkSyncRunItem) error
	FinishItem(context.Context, string, string, ForkSyncRunItem) error
	Prune(context.Context, time.Time) (int, error)
}

type forkSyncRunStore struct {
	store  *storeImpl
	client *entclient.Client
}

func (s *storeImpl) ForkSyncRuns() ForkSyncRunStore {
	return &forkSyncRunStore{store: s, client: s.client}
}

func (s *forkSyncRunStore) Enqueue(ctx context.Context, in ForkSyncRun) (ForkSyncRun, error) {
	if in.ID == "" {
		in.ID = newID()
	}
	if len(in.Config) == 0 {
		in.Config = json.RawMessage("{}")
	}
	if !json.Valid(in.Config) {
		return ForkSyncRun{}, fmt.Errorf("invalid fork sync run configuration")
	}
	now := time.Now().UTC()
	row, err := s.client.ForkSyncRun.Create().
		SetID(in.ID).SetTrigger(in.Trigger).SetMode(in.Mode).SetRequestedBy(in.RequestedBy).
		SetConfig(in.Config).SetStatus(forkSyncQueued).SetCreatedAt(now).SetUpdatedAt(now).Save(ctx)
	if err != nil {
		return ForkSyncRun{}, mapStoreError(err)
	}
	return forkSyncRunFromEntity(row), nil
}

func (s *forkSyncRunStore) Get(ctx context.Context, id string) (ForkSyncRun, error) {
	row, err := s.client.ForkSyncRun.Get(ctx, id)
	if err != nil {
		return ForkSyncRun{}, mapStoreError(err)
	}
	return forkSyncRunFromEntity(row), nil
}

func (s *forkSyncRunStore) LatestFinishedSync(ctx context.Context) (ForkSyncRun, error) {
	row, err := s.client.ForkSyncRun.Query().
		Where(forksyncrun.ModeEQ("sync"), forksyncrun.FinishedAtNotNil()).
		Order(entclient.Desc(forksyncrun.FieldFinishedAt), entclient.Desc(forksyncrun.FieldID)).
		First(ctx)
	if err != nil {
		return ForkSyncRun{}, mapStoreError(err)
	}
	return forkSyncRunFromEntity(row), nil
}

func (s *forkSyncRunStore) List(ctx context.Context, f ListFilter) ([]ForkSyncRun, PageResult, error) {
	f = NormalizeListFilter(f)
	q := s.client.ForkSyncRun.Query()
	if f.Kind != "" {
		q.Where(forksyncrun.TriggerEQ(f.Kind))
	}
	if f.Status != "" {
		q.Where(forksyncrun.StatusEQ(f.Status))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	rows, err := q.Order(entclient.Desc(forksyncrun.FieldCreatedAt), entclient.Desc(forksyncrun.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	runs := make([]ForkSyncRun, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, forkSyncRunFromEntity(row))
	}
	return runs, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func (s *forkSyncRunStore) ClaimNext(ctx context.Context) (ForkSyncRun, error) {
	inFlight, err := s.client.ForkSyncRun.Query().Where(forksyncrun.StatusEQ(forkSyncRunning)).Exist(ctx)
	if err != nil {
		return ForkSyncRun{}, mapStoreError(err)
	}
	if inFlight {
		return ForkSyncRun{}, ErrNotFound
	}
	id, err := s.client.ForkSyncRun.Query().Where(forksyncrun.StatusEQ(forkSyncQueued)).
		Order(forksyncrun.ByCreatedAt(), forksyncrun.ByID()).FirstID(ctx)
	if err != nil {
		return ForkSyncRun{}, mapStoreError(err)
	}
	now := time.Now().UTC()
	row, err := s.client.ForkSyncRun.UpdateOneID(id).Where(forksyncrun.StatusEQ(forkSyncQueued)).
		SetClaimToken(newID()).SetStatus(forkSyncRunning).SetStartedAt(now).SetUpdatedAt(now).Save(ctx)
	if err != nil {
		if entclient.IsConstraintError(err) {
			// The partial unique index permits one running batch across instances.
			return ForkSyncRun{}, ErrNotFound
		}
		return ForkSyncRun{}, mapStoreError(err)
	}
	return forkSyncRunFromEntity(row), nil
}

func (s *forkSyncRunStore) RequestCancel(ctx context.Context, id string) (result ForkSyncRun, err error) {
	err = s.atomic(ctx, func(client *entclient.Client) error {
		now := time.Now().UTC()
		row, err := client.ForkSyncRun.UpdateOneID(id).Where(forksyncrun.StatusEQ(forkSyncQueued)).
			SetStatus(forkSyncCancelled).SetCancelRequestedAt(now).SetFinishedAt(now).SetUpdatedAt(now).Save(ctx)
		if entclient.IsNotFound(err) {
			row, err = client.ForkSyncRun.UpdateOneID(id).
				Where(forksyncrun.StatusEQ(forkSyncRunning), forksyncrun.CancelRequestedAtIsNil()).
				SetCancelRequestedAt(now).SetUpdatedAt(now).Save(ctx)
		}
		if entclient.IsNotFound(err) {
			row, err = client.ForkSyncRun.Get(ctx, id)
		}
		if err != nil {
			return mapStoreError(err)
		}
		result = forkSyncRunFromEntity(row)
		return nil
	})
	return result, err
}

func (s *forkSyncRunStore) Finish(ctx context.Context, id, claim, status string) error {
	if status == "" || status == forkSyncQueued || status == forkSyncRunning {
		return fmt.Errorf("invalid terminal fork sync run status")
	}
	return s.atomic(ctx, func(client *entclient.Client) error {
		return finishForkSyncRun(ctx, client, id, claim, status)
	})
}

func finishForkSyncRun(ctx context.Context, client *entclient.Client, id, claim, status string) error {
	now := time.Now().UTC()
	row, err := lockForkSyncRun(ctx, client, id, claim, true, now)
	if err != nil {
		return err
	}
	itemStatus := forkSyncInterrupted
	if row.CancelRequestedAt != nil || status == forkSyncCancelled {
		status, itemStatus = forkSyncCancelled, forkSyncCancelled
	}
	if _, err := client.ForkSyncRunItem.Update().
		Where(forksyncrunitem.RunIDEQ(id), forksyncrunitem.StatusIn(forkSyncQueued, forkSyncRunning)).
		SetStatus(itemStatus).SetFinishedAt(now).SetUpdatedAt(now).Save(ctx); err != nil {
		return mapStoreError(err)
	}
	return mapStoreError(client.ForkSyncRun.UpdateOneID(id).
		SetStatus(status).SetClaimToken("").SetFinishedAt(now).SetUpdatedAt(now).Exec(ctx))
}

func (s *forkSyncRunStore) InterruptRunning(ctx context.Context) (int, error) {
	run, err := s.client.ForkSyncRun.Query().Where(forksyncrun.StatusEQ(forkSyncRunning)).Only(ctx)
	if entclient.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, mapStoreError(err)
	}
	if err := s.Finish(ctx, run.ID, run.ClaimToken, forkSyncInterrupted); err != nil {
		if errors.Is(err, ErrConflict) {
			return 0, nil
		}
		return 0, err
	}
	return 1, nil
}

func (s *forkSyncRunStore) AddItems(ctx context.Context, id, claim string, items []ForkSyncRunItem) error {
	return s.atomic(ctx, func(client *entclient.Client) error {
		now := time.Now().UTC()
		if _, err := lockForkSyncRun(ctx, client, id, claim, false, now); err != nil {
			return err
		}
		// Bound the number of SQL placeholders while keeping the entire operation atomic.
		const batchSize = 30
		for start := 0; start < len(items); start += batchSize {
			batch := items[start:min(start+batchSize, len(items))]
			creates := make([]*entclient.ForkSyncRunItemCreate, 0, len(batch))
			for _, item := range batch {
				if item.ID == "" {
					item.ID = newID()
				}
				creates = append(creates, client.ForkSyncRunItem.Create().
					SetID(item.ID).SetRunID(id).SetGithubRepoID(item.GitHubRepoID).
					SetMappingID(item.MappingID).SetMappingVersion(item.MappingVersion).SetSourceBranch(item.SourceBranch).SetTargetBranch(item.TargetBranch).
					SetRepository(item.Repository).SetParentFullName(item.ParentFullName).
					SetStrategy(item.Strategy).SetStatus(forkSyncQueued).SetCreatedAt(now).SetUpdatedAt(now))
			}
			if err := client.ForkSyncRunItem.CreateBulk(creates...).Exec(ctx); err != nil {
				return mapStoreError(err)
			}
		}
		return nil
	})
}

func (s *forkSyncRunStore) ListItems(ctx context.Context, id string, f ListFilter) ([]ForkSyncRunItem, PageResult, error) {
	q := s.client.ForkSyncRunItem.Query().Where(forksyncrunitem.RunIDEQ(id))
	q.Order(forksyncrunitem.ByGithubRepoID(), forksyncrunitem.ByID())
	return listForkSyncRunItems(ctx, q, f)
}

func (s *forkSyncRunStore) ListMappingItems(ctx context.Context, repoID int64, mappingID string, f ListFilter) ([]ForkSyncRunItem, PageResult, error) {
	q := s.client.ForkSyncRunItem.Query().Where(forksyncrunitem.GithubRepoIDEQ(repoID), forksyncrunitem.MappingIDEQ(mappingID)).
		Order(entclient.Desc(forksyncrunitem.FieldCreatedAt), entclient.Desc(forksyncrunitem.FieldID))
	return listForkSyncRunItems(ctx, q, f)
}

func listForkSyncRunItems(ctx context.Context, q *entclient.ForkSyncRunItemQuery, f ListFilter) ([]ForkSyncRunItem, PageResult, error) {
	f = NormalizeListFilter(f)
	if f.Status != "" {
		q.Where(forksyncrunitem.StatusEQ(f.Status))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	rows, err := q.Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	items := make([]ForkSyncRunItem, 0, len(rows))
	for _, row := range rows {
		item, err := forkSyncRunItemFromEntity(row)
		if err != nil {
			return nil, PageResult{}, err
		}
		items = append(items, item)
	}
	return items, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func (s *forkSyncRunStore) ItemCounts(ctx context.Context, id string) (map[string]int, error) {
	var grouped []struct {
		Status string `json:"status"`
		Count  int    `json:"count"`
	}
	err := s.client.ForkSyncRunItem.Query().Where(forksyncrunitem.RunIDEQ(id)).
		GroupBy(forksyncrunitem.FieldStatus).Aggregate(entclient.Count()).Scan(ctx, &grouped)
	if err != nil {
		return nil, mapStoreError(err)
	}
	counts := make(map[string]int, len(grouped))
	for _, row := range grouped {
		counts[row.Status] = row.Count
	}
	return counts, nil
}

func (s *forkSyncRunStore) StartItem(ctx context.Context, id, claim, itemID string) error {
	return s.atomic(ctx, func(client *entclient.Client) error {
		now := time.Now().UTC()
		if _, err := lockForkSyncRun(ctx, client, id, claim, false, now); err != nil {
			return err
		}
		err := client.ForkSyncRunItem.UpdateOneID(itemID).
			Where(forksyncrunitem.RunIDEQ(id), forksyncrunitem.StatusEQ(forkSyncQueued)).
			SetStatus(forkSyncRunning).SetStartedAt(now).SetUpdatedAt(now).Exec(ctx)
		return forkSyncTransitionError(err)
	})
}

func (s *forkSyncRunStore) SaveAttempts(ctx context.Context, id, claim string, item ForkSyncRunItem) error {
	history, err := json.Marshal(item.AttemptHistory)
	if err != nil {
		return err
	}
	return s.atomic(ctx, func(client *entclient.Client) error {
		now := time.Now().UTC()
		if _, err := lockForkSyncRun(ctx, client, id, claim, true, now); err != nil {
			return err
		}
		err := client.ForkSyncRunItem.UpdateOneID(item.ID).
			Where(forksyncrunitem.RunIDEQ(id), forksyncrunitem.StatusEQ(forkSyncRunning)).
			SetAttempts(item.Attempts).SetAttemptHistory(history).SetUpdatedAt(now).Exec(ctx)
		return forkSyncTransitionError(err)
	})
}

func (s *forkSyncRunStore) FinishItem(ctx context.Context, id, claim string, item ForkSyncRunItem) error {
	if item.Status == "" || item.Status == forkSyncQueued || item.Status == forkSyncRunning {
		return fmt.Errorf("invalid terminal fork sync item status")
	}
	var history json.RawMessage
	if len(item.AttemptHistory) > 0 {
		encoded, err := json.Marshal(item.AttemptHistory)
		if err != nil {
			return err
		}
		history = encoded
	}
	return s.atomic(ctx, func(client *entclient.Client) error {
		now := time.Now().UTC()
		if _, err := lockForkSyncRun(ctx, client, id, claim, true, now); err != nil {
			return err
		}
		update := client.ForkSyncRunItem.UpdateOneID(item.ID).
			Where(forksyncrunitem.RunIDEQ(id), forksyncrunitem.StatusEQ(forkSyncRunning)).
			SetRepository(item.Repository).SetParentFullName(item.ParentFullName).SetStatus(item.Status).SetErrorCode(item.ErrorCode).SetErrorMessage(item.ErrorMessage).
			SetSourceBranch(item.SourceBranch).SetTargetBranch(item.TargetBranch).
			SetForkSha(item.ForkSHA).SetUpstreamSha(item.UpstreamSHA).SetAfterSha(item.AfterSHA).
			SetAhead(item.Ahead).SetBehind(item.Behind).SetAttempts(item.Attempts).
			SetPrNumber(item.PRNumber).SetPrURL(item.PRURL).SetFinishedAt(now).SetUpdatedAt(now)
		if history != nil {
			update.SetAttemptHistory(history)
		}
		return forkSyncTransitionError(update.Exec(ctx))
	})
}

func (s *forkSyncRunStore) Prune(ctx context.Context, before time.Time) (int, error) {
	ids, err := s.client.ForkSyncRun.Query().Where(forksyncrun.FinishedAtLT(before)).
		Order(forksyncrun.ByFinishedAt(), forksyncrun.ByID()).Limit(500).IDs(ctx)
	if err != nil {
		return 0, mapStoreError(err)
	}
	count, err := s.client.ForkSyncRun.Delete().Where(forksyncrun.IDIn(ids...)).Exec(ctx)
	return count, mapStoreError(err)
}

func (s *forkSyncRunStore) atomic(ctx context.Context, fn func(*entclient.Client) error) error {
	if s.store.inTx {
		return fn(s.client)
	}
	return s.store.WithTx(ctx, func(tx Store) error {
		return fn(tx.(*storeImpl).client)
	})
}

// Updating the parent locks it until item changes commit, serializing item
// transitions with cancellation, recovery and terminal run updates.
func lockForkSyncRun(ctx context.Context, client *entclient.Client, id, claim string, allowCancel bool, now time.Time) (*entclient.ForkSyncRun, error) {
	if claim == "" {
		return nil, ErrConflict
	}
	update := client.ForkSyncRun.UpdateOneID(id).
		Where(forksyncrun.ClaimTokenEQ(claim), forksyncrun.StatusEQ(forkSyncRunning))
	if !allowCancel {
		update.Where(forksyncrun.CancelRequestedAtIsNil())
	}
	row, err := update.SetUpdatedAt(now).Save(ctx)
	return row, forkSyncTransitionError(err)
}

func forkSyncTransitionError(err error) error {
	if entclient.IsNotFound(err) {
		return ErrConflict
	}
	return mapStoreError(err)
}

func forkSyncRunFromEntity(row *entclient.ForkSyncRun) ForkSyncRun {
	return ForkSyncRun{
		ID: row.ID, Trigger: row.Trigger, Mode: row.Mode, Status: row.Status,
		RequestedBy: row.RequestedBy, ClaimToken: row.ClaimToken, Config: row.Config,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, StartedAt: row.StartedAt,
		FinishedAt: row.FinishedAt, CancelRequestedAt: row.CancelRequestedAt,
	}
}

func forkSyncRunItemFromEntity(row *entclient.ForkSyncRunItem) (ForkSyncRunItem, error) {
	var history []ForkSyncAttempt
	if len(row.AttemptHistory) > 0 {
		if err := json.Unmarshal(row.AttemptHistory, &history); err != nil {
			return ForkSyncRunItem{}, fmt.Errorf("invalid recorded fork sync attempt history: %w", err)
		}
	}
	return ForkSyncRunItem{
		ID: row.ID, RunID: row.RunID, GitHubRepoID: row.GithubRepoID, Repository: row.Repository,
		MappingID: row.MappingID, SourceBranch: row.SourceBranch, TargetBranch: row.TargetBranch,
		MappingVersion: row.MappingVersion,
		ParentFullName: row.ParentFullName, Strategy: row.Strategy, Status: row.Status,
		ErrorCode: row.ErrorCode, ErrorMessage: row.ErrorMessage, ForkSHA: row.ForkSha,
		UpstreamSHA: row.UpstreamSha, AfterSHA: row.AfterSha, PRURL: row.PrURL, Attempts: row.Attempts, AttemptHistory: history,
		Ahead: row.Ahead, Behind: row.Behind, PRNumber: row.PrNumber, CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt,
	}, nil
}
