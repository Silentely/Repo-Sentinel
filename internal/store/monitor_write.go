package store

import (
	"context"
	"errors"
	"time"
)

// WithMonitorRepository serializes local monitoring writes with installation cleanup.
// A refreshed repository binding is required so stale tasks cannot write against
// a deleted repository or a repository that has moved to a different installation.
func WithMonitorRepository(ctx context.Context, data Store, repo Repository, started time.Time, write func(Store) error) error {
	if repo.Type != RepositoryTypeInstallation || repo.InstallationID == nil {
		return write(data)
	}
	return data.WithTx(ctx, func(tx Store) error {
		allowed, err := tx.Installations().LockMonitorScope(ctx, *repo.InstallationID, started)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrConflict
		}
		current, err := tx.Repositories().Get(ctx, repo.ID)
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if current.InstallationID == nil || *current.InstallationID != *repo.InstallationID {
			return ErrConflict
		}
		return write(tx)
	})
}

// DigestScopeAt validates every repository represented in an indivisible report.
func DigestScopeAt(ctx context.Context, data Store, refs map[string]string, started time.Time) (bool, error) {
	for id, binding := range refs {
		repo, err := data.Repositories().Get(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		current := ""
		if repo.InstallationID != nil {
			current = *repo.InstallationID
		}
		if current != binding || repo.CreatedAt.After(started) {
			return false, nil
		}
		if allowed, err := MonitorScopeAt(ctx, data, repo, started); err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}

func IsMonitorDigest(payload map[string]any) bool {
	daily, _ := payload["digest"].(bool)
	report, _ := payload["report"].(string)
	return daily || report == "weekly" || report == "monthly"
}
