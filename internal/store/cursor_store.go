package store

import (
	"context"
	"errors"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/synccursor"
	"time"
)

type cursorStore struct{ client *entclient.Client }

func (s *cursorStore) Get(ctx context.Context, repoID, resource string) (SyncCursor, error) {
	entity, err := s.client.SyncCursor.Query().
		Where(synccursor.RepositoryIDEQ(repoID), synccursor.ResourceEQ(resource)).
		Only(ctx)
	if err != nil {
		return SyncCursor{}, mapStoreError(err)
	}
	return cursorFromEntity(entity), nil
}

func (s *cursorStore) Upsert(ctx context.Context, in SyncCursor) (SyncCursor, error) {
	now := time.Now().UTC()
	existing, err := s.Get(ctx, in.RepositoryID, in.Resource)
	if err == nil {
		upd := s.client.SyncCursor.UpdateOneID(existing.ID).
			SetCursorValue(in.CursorValue).
			SetEtag(in.ETag).
			SetLastErrorCode(in.LastErrorCode).
			SetUpdatedAt(now)
		if in.LastSuccessAt != nil {
			upd.SetLastSuccessAt(*in.LastSuccessAt)
		}
		entity, err := upd.Save(ctx)
		if err != nil {
			return SyncCursor{}, mapStoreError(err)
		}
		return cursorFromEntity(entity), nil
	}
	if !errors.Is(err, ErrNotFound) {
		return SyncCursor{}, err
	}
	if in.ID == "" {
		in.ID = newID()
	}
	c := s.client.SyncCursor.Create().
		SetID(in.ID).
		SetRepositoryID(in.RepositoryID).
		SetResource(in.Resource).
		SetCursorValue(in.CursorValue).
		SetEtag(in.ETag).
		SetLastErrorCode(in.LastErrorCode).
		SetUpdatedAt(now)
	if in.LastSuccessAt != nil {
		c.SetLastSuccessAt(*in.LastSuccessAt)
	}
	entity, err := c.Save(ctx)
	if err != nil {
		return SyncCursor{}, mapStoreError(err)
	}
	return cursorFromEntity(entity), nil
}

func cursorFromEntity(e *entclient.SyncCursor) SyncCursor {
	return SyncCursor{
		ID: e.ID, RepositoryID: e.RepositoryID, Resource: e.Resource, CursorValue: e.CursorValue,
		ETag: e.Etag, LastSuccessAt: e.LastSuccessAt, LastErrorCode: e.LastErrorCode, UpdatedAt: e.UpdatedAt,
	}
}
