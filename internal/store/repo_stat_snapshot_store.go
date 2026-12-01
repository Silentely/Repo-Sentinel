package store

import (
	"context"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repostatsnapshot"
	"time"
)

type repoStatSnapshotStore struct{ client *entclient.Client }

func (s *repoStatSnapshotStore) Upsert(ctx context.Context, in RepoStatSnapshot) (RepoStatSnapshot, error) {
	now := time.Now().UTC()
	existing, err := s.client.RepoStatSnapshot.Query().
		Where(
			repostatsnapshot.RepositoryIDEQ(in.RepositoryID),
			repostatsnapshot.MetricEQ(in.Metric),
			repostatsnapshot.SampleDateEQ(in.SampleDate),
		).
		Only(ctx)
	if err == nil {
		entity, err := s.client.RepoStatSnapshot.UpdateOneID(existing.ID).
			SetValue(in.Value).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			return RepoStatSnapshot{}, mapStoreError(err)
		}
		return repoStatSnapshotFromEntity(entity), nil
	}
	if mapStoreError(err) != ErrNotFound {
		return RepoStatSnapshot{}, mapStoreError(err)
	}
	if in.ID == "" {
		in.ID = newID()
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}
	entity, err := s.client.RepoStatSnapshot.Create().
		SetID(in.ID).
		SetRepositoryID(in.RepositoryID).
		SetMetric(in.Metric).
		SetValue(in.Value).
		SetSampleDate(in.SampleDate).
		SetCreatedAt(in.CreatedAt.UTC()).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return RepoStatSnapshot{}, mapStoreError(err)
	}
	return repoStatSnapshotFromEntity(entity), nil
}

func (s *repoStatSnapshotStore) ListInRange(ctx context.Context, repoIDs []string, metric, fromDate, toDate string) ([]RepoStatSnapshot, error) {
	q := s.client.RepoStatSnapshot.Query().
		Where(
			repostatsnapshot.MetricEQ(metric),
			repostatsnapshot.SampleDateGTE(fromDate),
			repostatsnapshot.SampleDateLTE(toDate),
		)
	if len(repoIDs) > 0 {
		q = q.Where(repostatsnapshot.RepositoryIDIn(repoIDs...))
	}
	rows, err := q.Order(entclient.Asc(repostatsnapshot.FieldSampleDate)).All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]RepoStatSnapshot, 0, len(rows))
	for _, row := range rows {
		out = append(out, repoStatSnapshotFromEntity(row))
	}
	return out, nil
}

func repoStatSnapshotFromEntity(e *entclient.RepoStatSnapshot) RepoStatSnapshot {
	return RepoStatSnapshot{
		ID: e.ID, RepositoryID: e.RepositoryID, Metric: e.Metric, Value: e.Value,
		SampleDate: e.SampleDate, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// --- system leases ---
