package syncx

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// A separate per-repository cursor carries the IDs of persisted compensation
// events until their notification decisions complete. The issues cursor is
// independent, so retries still work when GitHub returns no changed items.
const reconcileNotificationsCursor = "issues_notification_pending"

func readPendingReconciledNotifications(ctx context.Context, data store.Store, repoID string) (store.SyncCursor, []string, error) {
	cursor, err := data.Cursors().Get(ctx, repoID, reconcileNotificationsCursor)
	if errors.Is(err, store.ErrNotFound) {
		return store.SyncCursor{RepositoryID: repoID, Resource: reconcileNotificationsCursor}, nil, nil
	}
	if err != nil || cursor.CursorValue == "" {
		return cursor, nil, err
	}
	var pending []string
	err = json.Unmarshal([]byte(cursor.CursorValue), &pending)
	return cursor, pending, err
}

func writePendingReconciledNotifications(ctx context.Context, data store.Store, cursor store.SyncCursor, pending []string) error {
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	cursor.CursorValue = string(raw)
	_, err = data.Cursors().Upsert(ctx, cursor)
	return err
}

func stageReconciledNotification(ctx context.Context, tx store.Store, repoID, eventID string) error {
	cursor, pending, err := readPendingReconciledNotifications(ctx, tx, repoID)
	if err != nil {
		return err
	}
	if len(pending) >= maxCompensatoryNotificationsPerRound {
		return errCompensationBudget
	}
	return writePendingReconciledNotifications(ctx, tx, cursor, append(pending, eventID))
}

func (r *Reconciler) finishReconciledNotification(ctx context.Context, repo store.Repository, eventID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return r.monitorCommit(ctx, repo, func(tx store.Store) error {
		cursor, pending, err := readPendingReconciledNotifications(ctx, tx, repo.ID)
		if err != nil {
			return err
		}
		if idx := slices.Index(pending, eventID); idx >= 0 {
			pending = slices.Delete(pending, idx, idx+1)
			return writePendingReconciledNotifications(ctx, tx, cursor, pending)
		}
		return nil
	})
}

func (r *Reconciler) retryReconciledNotifications(ctx context.Context, repo store.Repository) (int, error) {
	_, pending, err := readPendingReconciledNotifications(ctx, r.Store, repo.ID)
	if err != nil {
		return 0, err
	}
	var retryErrors error
	for _, id := range pending {
		ev, err := r.Store.Events().Get(ctx, id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			err = r.finishReconciledNotification(ctx, repo, id)
		case err == nil:
			err = r.evaluateReconciledNotification(ctx, repo, ev, true)
		}
		retryErrors = errors.Join(retryErrors, err)
	}
	return len(pending), retryErrors
}

func (r *Reconciler) evaluateReconciledNotification(ctx context.Context, repo store.Repository, ev store.Event, retry bool) error {
	res := normalizer.Result{Event: &ev, Repository: &repo, Updated: !retry}
	if retry {
		res.ExistingEvent = &ev
	}
	finish := func(err error) error {
		if err == nil {
			err = r.finishReconciledNotification(ctx, repo, ev.ID)
		}
		if err != nil && r.Logger != nil {
			r.Logger.Warn("compensatory notification evaluation failed", "repo", repo.FullName, "event_id", ev.ID, "error_code", "compensatory_eval_failed", "error", err.Error())
		}
		return err
	}
	if evaluator, ok := r.Evaluator.(interface {
		EvaluateWithCompletion(context.Context, normalizer.Result, string, func(error)) (bool, error)
	}); ok {
		deferred, err := evaluator.EvaluateWithCompletion(ctx, res, repo.FullName, func(err error) { _ = finish(err) })
		if deferred && err == nil {
			return nil
		}
		return finish(err)
	}
	return finish(r.Evaluator.Evaluate(ctx, res, repo.FullName))
}
