package reposqlc

import (
	"context"
	"database/sql"
	"errors"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// CollectionRepo handles persistence for Collection records.
type CollectionRepo struct {
	d *db.DB
}

// NewCollectionRepo returns a CollectionRepo backed by sqlc-generated queries.
func NewCollectionRepo(d *db.DB) *CollectionRepo {
	return &CollectionRepo{d: d}
}

func (r *CollectionRepo) GetByID(ctx context.Context, workspaceID, id string) (repository.Collection, error) {
	row, err := r.d.RQ.GetCollection(ctx, dbgen.GetCollectionParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.Collection{}, apperr.ErrNotFound
		}
		return repository.Collection{}, err
	}
	col := toCollection(row)
	count, err := r.CountAssets(ctx, id)
	if err != nil {
		return repository.Collection{}, err
	}
	col.AssetCount = count
	return col, nil
}

func (r *CollectionRepo) List(ctx context.Context, workspaceID string) ([]repository.Collection, error) {
	rows, err := r.d.RQ.ListCollections(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.Collection, len(rows))
	for i, row := range rows {
		out[i] = repository.Collection{
			ID:          row.ID,
			WorkspaceID: row.WorkspaceID,
			Name:        row.Name,
			Description: row.Description,
			CreatedBy:   row.CreatedBy,
			AssetCount:  row.AssetCount,
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
		}
	}
	return out, nil
}

func (r *CollectionRepo) Create(ctx context.Context, c repository.Collection) (repository.Collection, error) {
	row, err := r.d.WQ.CreateCollection(ctx, dbgen.CreateCollectionParams{
		ID:          c.ID,
		WorkspaceID: c.WorkspaceID,
		Name:        c.Name,
		Description: c.Description,
		CreatedBy:   c.CreatedBy,
	})
	if err != nil {
		return repository.Collection{}, err
	}
	return toCollection(row), nil
}

func (r *CollectionRepo) Update(ctx context.Context, c repository.Collection) (repository.Collection, error) {
	row, err := r.d.WQ.UpdateCollection(ctx, dbgen.UpdateCollectionParams{
		ID:          c.ID,
		WorkspaceID: c.WorkspaceID,
		Name:        c.Name,
		Description: c.Description,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.Collection{}, apperr.ErrNotFound
		}
		return repository.Collection{}, err
	}
	col := toCollection(row)
	count, err := r.CountAssets(ctx, c.ID)
	if err != nil {
		return repository.Collection{}, err
	}
	col.AssetCount = count
	return col, nil
}

func (r *CollectionRepo) Delete(ctx context.Context, workspaceID, id string) error {
	return r.d.WQ.DeleteCollection(ctx, dbgen.DeleteCollectionParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
}

func (r *CollectionRepo) AddAsset(ctx context.Context, collectionID, assetID string) error {
	return r.d.WQ.AddCollectionAsset(ctx, dbgen.AddCollectionAssetParams{
		CollectionID:   collectionID,
		AssetID:        assetID,
		CollectionID_2: collectionID,
	})
}

func (r *CollectionRepo) RemoveAsset(ctx context.Context, collectionID, assetID string) error {
	return r.d.WQ.RemoveCollectionAsset(ctx, dbgen.RemoveCollectionAssetParams{
		CollectionID: collectionID,
		AssetID:      assetID,
	})
}

// ListForAsset returns all collections (with asset counts) that contain the asset.
func (r *CollectionRepo) ListForAsset(
	ctx context.Context,
	workspaceID, assetID string,
) ([]repository.Collection, error) {
	rows, err := r.d.RQ.ListCollectionsForAsset(ctx, dbgen.ListCollectionsForAssetParams{
		AssetID:     assetID,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.Collection, len(rows))
	for i, row := range rows {
		out[i] = repository.Collection{
			ID:          row.ID,
			WorkspaceID: row.WorkspaceID,
			Name:        row.Name,
			Description: row.Description,
			CreatedBy:   row.CreatedBy,
			AssetCount:  row.AssetCount,
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
		}
	}
	return out, nil
}

// CountAssets returns the number of assets in the collection.
func (r *CollectionRepo) CountAssets(ctx context.Context, collectionID string) (int64, error) {
	row := r.d.R().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM collection_assets WHERE collection_id = ?`,
		collectionID,
	)
	var count int64
	if err := row.Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// ListAssetIDs returns the asset IDs in the collection.
func (r *CollectionRepo) ListAssetIDs(ctx context.Context, collectionID string) ([]string, error) {
	rows, err := r.d.RQ.ListCollectionAssets(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i, a := range rows {
		out[i] = a.ID
	}
	return out, nil
}

func toCollection(c dbgen.Collection) repository.Collection {
	return repository.Collection{
		ID:          c.ID,
		WorkspaceID: c.WorkspaceID,
		Name:        c.Name,
		Description: c.Description,
		CreatedBy:   c.CreatedBy,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
	}
}
