package reposqlc

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// VersionRepo handles persistence for AssetVersion records.
type VersionRepo struct {
	d *db.DB
}

// NewVersionRepo returns a VersionRepo backed by sqlc-generated queries.
func NewVersionRepo(d *db.DB) *VersionRepo {
	return &VersionRepo{d: d}
}

func (r *VersionRepo) GetByID(ctx context.Context, id string) (repository.AssetVersion, error) {
	row, err := r.d.RQ.GetVersionByIDUnchecked(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.AssetVersion{}, apperr.ErrNotFound
		}
		return repository.AssetVersion{}, err
	}
	return toVersion(row), nil
}

func (r *VersionRepo) ListByAsset(ctx context.Context, assetID string) ([]repository.AssetVersion, error) {
	rows, err := r.d.RQ.ListVersions(ctx, assetID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.AssetVersion, len(rows))
	for i, row := range rows {
		out[i] = toVersion(row)
	}
	return out, nil
}

func (r *VersionRepo) Create(ctx context.Context, v repository.AssetVersion) (repository.AssetVersion, error) {
	row, err := r.d.WQ.CreateAssetVersion(ctx, dbgen.CreateAssetVersionParams{
		ID:           v.ID,
		AssetID:      v.AssetID,
		WorkspaceID:  v.WorkspaceID,
		VersionNum:   v.VersionNum,
		StorageKey:   v.StorageKey,
		ContentHash:  v.ContentHash,
		MimeType:     v.MimeType,
		Size:         v.Size,
		Width:        v.Width,
		Height:       v.Height,
		DurationSec:  v.DurationSec,
		ThumbnailKey: v.ThumbnailKey,
		Comment:      v.Comment,
		CreatedBy:    v.CreatedBy,
	})
	if err != nil {
		return repository.AssetVersion{}, err
	}
	return toVersion(row), nil
}

// GetCurrentByAsset returns the current (active) version for an asset.
func (r *VersionRepo) GetCurrentByAsset(ctx context.Context, assetID string) (repository.AssetVersion, error) {
	row, err := r.d.RQ.GetCurrentVersion(ctx, assetID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.AssetVersion{}, apperr.ErrNotFound
		}
		return repository.AssetVersion{}, err
	}
	return toVersion(row), nil
}

// GetFirstByAsset returns the oldest non-deleted version for an asset.
func (r *VersionRepo) GetFirstByAsset(ctx context.Context, assetID string) (repository.AssetVersion, error) {
	row, err := r.d.RQ.GetFirstVersion(ctx, assetID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.AssetVersion{}, apperr.ErrNotFound
		}
		return repository.AssetVersion{}, err
	}
	return toVersion(row), nil
}

// GetByIDForWorkspace returns the version only if it belongs to the workspace.
func (r *VersionRepo) GetByIDForWorkspace(
	ctx context.Context,
	workspaceID, id string,
) (repository.AssetVersion, error) {
	row, err := r.d.RQ.GetVersionByID(ctx, dbgen.GetVersionByIDParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.AssetVersion{}, apperr.ErrNotFound
		}
		return repository.AssetVersion{}, err
	}
	return toVersion(row), nil
}

// SoftDelete marks the version as deleted without removing the storage file.
func (r *VersionRepo) SoftDelete(ctx context.Context, id string) error {
	return r.d.WQ.SoftDeleteVersion(ctx, id)
}

// Delete hard-deletes the version row (used by retention job).
func (r *VersionRepo) Delete(ctx context.Context, id string) error {
	return r.d.WQ.HardDeleteVersion(ctx, id)
}

// IsReferencedAsCover returns true when the version is set as a project cover or workspace icon.
func (r *VersionRepo) IsReferencedAsCover(ctx context.Context, versionID string) (bool, error) {
	count, err := r.d.RQ.IsVersionReferencedAsCover(ctx, dbgen.IsVersionReferencedAsCoverParams{
		CoverVersionID: &versionID,
		IconVersionID:  &versionID,
	})
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *VersionRepo) CountByAsset(ctx context.Context, assetID string) (int64, error) {
	return r.d.RQ.CountActiveVersions(ctx, assetID)
}

// GetByHash returns a version matching assetID + contentHash, or ErrNotFound.
func (r *VersionRepo) GetByHash(ctx context.Context, assetID, contentHash string) (repository.AssetVersion, error) {
	row, err := r.d.RQ.GetVersionByHash(ctx, dbgen.GetVersionByHashParams{
		AssetID:     assetID,
		ContentHash: contentHash,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.AssetVersion{}, apperr.ErrNotFound
		}
		return repository.AssetVersion{}, err
	}
	return toVersion(row), nil
}

// NextVersionNum returns MAX(version_num)+1 for the asset (1 if no versions exist).
func (r *VersionRepo) NextVersionNum(ctx context.Context, assetID string) (int64, error) {
	var maxNum sql.NullInt64
	err := r.d.R().QueryRowContext(ctx,
		`SELECT MAX(version_num) FROM asset_versions WHERE asset_id = ?`, assetID,
	).Scan(&maxNum)
	if err != nil {
		return 0, err
	}
	return maxNum.Int64 + 1, nil
}

// SetCurrent atomically promotes versionID to current for assetID.
func (r *VersionRepo) SetCurrent(ctx context.Context, assetID, versionID string) error {
	// InTx joins the caller's transaction when r is tx-scoped.
	return r.d.InTx(ctx, func(tx *db.DB) error {
		return setCurrentVersion(ctx, tx.WQ, assetID, versionID)
	})
}

func setCurrentVersion(ctx context.Context, q *dbgen.Queries, assetID, versionID string) error {
	if err := q.ClearCurrentVersionFlags(ctx, assetID); err != nil {
		return err
	}
	if err := q.SetCurrentVersionFlag(ctx, versionID); err != nil {
		return err
	}
	return q.UpdateAssetCurrentVersion(ctx, dbgen.UpdateAssetCurrentVersionParams{
		CurrentVersionID: &versionID,
		ID:               assetID,
	})
}

// SetAssetThumbnail updates assets.thumbnail_key for the given asset.
func (r *VersionRepo) SetAssetThumbnail(ctx context.Context, assetID string, key *string) error {
	return r.d.WQ.UpdateAssetThumbnail(ctx, dbgen.UpdateAssetThumbnailParams{
		ThumbnailKey: key,
		ID:           assetID,
	})
}

// ListWithVariantCount returns versions with per-version variant counts.
func (r *VersionRepo) ListWithVariantCount(
	ctx context.Context,
	assetID string,
) ([]repository.AssetVersionWithCount, error) {
	rows, err := r.d.RQ.ListVersionsWithVariantCount(ctx, assetID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.AssetVersionWithCount, len(rows))
	for i, row := range rows {
		out[i] = repository.AssetVersionWithCount{
			AssetVersion: repository.AssetVersion{
				ID:           row.ID,
				AssetID:      row.AssetID,
				WorkspaceID:  row.WorkspaceID,
				VersionNum:   row.VersionNum,
				StorageKey:   row.StorageKey,
				ContentHash:  row.ContentHash,
				MimeType:     row.MimeType,
				Size:         row.Size,
				Width:        row.Width,
				Height:       row.Height,
				DurationSec:  row.DurationSec,
				ThumbnailKey: row.ThumbnailKey,
				Comment:      row.Comment,
				CreatedBy:    row.CreatedBy,
				CreatedAt:    parseVersionTime(row.CreatedAt),
				IsCurrent:    row.IsCurrent != 0,
				DeletedAt:    row.DeletedAt,
			},
			VariantCount: row.VariantCount,
		}
	}
	return out, nil
}

// FindDuplicateVersions returns every version in the workspace sharing
// contentHash, excluding excludeAssetID, INCLUDING soft-deleted versions,
// ranked most-actionable-first (live/non-deleted, then most recent).
func (r *VersionRepo) FindDuplicateVersions(
	ctx context.Context,
	workspaceID, contentHash, excludeAssetID string,
) ([]repository.DuplicateVersionMatch, error) {
	rows, err := r.d.RQ.FindVersionsByContentHash(ctx, dbgen.FindVersionsByContentHashParams{
		WorkspaceID:    workspaceID,
		ContentHash:    contentHash,
		ExcludeAssetID: excludeAssetID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.DuplicateVersionMatch, len(rows))
	for i, row := range rows {
		out[i] = repository.DuplicateVersionMatch{
			VersionID:  row.VersionID,
			AssetID:    row.AssetID,
			VersionNum: row.VersionNum,
			StorageKey: row.StorageKey,
			IsCurrent:  row.IsCurrent != 0,
			DeletedAt:  row.DeletedAt,
			CreatedAt:  parseVersionTime(row.CreatedAt),
		}
	}
	return out, nil
}

func toVersion(v dbgen.AssetVersion) repository.AssetVersion {
	return repository.AssetVersion{
		ID:           v.ID,
		AssetID:      v.AssetID,
		WorkspaceID:  v.WorkspaceID,
		VersionNum:   v.VersionNum,
		StorageKey:   v.StorageKey,
		ContentHash:  v.ContentHash,
		MimeType:     v.MimeType,
		Size:         v.Size,
		Width:        v.Width,
		Height:       v.Height,
		DurationSec:  v.DurationSec,
		ThumbnailKey: v.ThumbnailKey,
		Comment:      v.Comment,
		CreatedBy:    v.CreatedBy,
		CreatedAt:    parseVersionTime(v.CreatedAt),
		IsCurrent:    v.IsCurrent != 0,
		DeletedAt:    v.DeletedAt,
	}
}

func parseVersionTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t, _ = time.Parse("2006-01-02 15:04:05", s)
	}
	return t
}
