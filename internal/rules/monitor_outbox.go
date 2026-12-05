package rules

import (
	"context"
	"errors"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// enqueueMonitorOutbox rechecks scope at commit time, including for delayed
// aggregates and notifications prepared before installation cleanup.
func enqueueMonitorOutbox(ctx context.Context, data store.Store, ev *store.Event, repo *store.Repository, input store.NotificationOutbox) (store.NotificationOutbox, error) {
	var created store.NotificationOutbox
	write := func(tx store.Store) error {
		var err error
		created, err = tx.Outbox().Create(ctx, input)
		return err
	}
	resolved, err := monitorEventRepository(ctx, data, ev, repo)
	if err != nil {
		return created, err
	}
	if resolved == nil {
		err := write(data)
		return created, err
	}
	if resolved.Type == store.RepositoryTypeInstallation && resolved.InstallationID != nil {
		if input.BodyJSON == nil {
			input.BodyJSON = make(map[string]any)
		}
		input.BodyJSON["repository_id"] = resolved.ID
		input.BodyJSON["monitor_installation_binding"] = *resolved.InstallationID
	}
	err = store.WithMonitorRepository(ctx, data, *resolved, ev.CreatedAt, write)
	return created, err
}

func monitorEventRepository(ctx context.Context, data store.Store, ev *store.Event, repo *store.Repository) (*store.Repository, error) {
	if ev.Kind == store.ForkSyncKind || ev.RepositoryID == nil {
		return nil, nil
	}
	if repo != nil {
		return repo, nil
	}
	row, err := data.Repositories().Get(ctx, *ev.RepositoryID)
	if errors.Is(err, store.ErrNotFound) {
		if !ev.CreatedAt.IsZero() {
			return nil, store.ErrConflict
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
