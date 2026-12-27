package reposqlc

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// EmbedTokenRepo handles persistence for public asset embed tokens.
type EmbedTokenRepo struct {
	d *db.DB
}

// NewEmbedTokenRepo returns an EmbedTokenRepo backed by sqlc-generated queries.
func NewEmbedTokenRepo(d *db.DB) *EmbedTokenRepo {
	return &EmbedTokenRepo{d: d}
}

// Create inserts a new token row. Returns apperr.ErrConflict if an active
// token already exists for this asset (unique index violation).
func (r *EmbedTokenRepo) Create(
	ctx context.Context,
	params repository.CreateEmbedTokenParams,
) (repository.EmbedToken, error) {
	row, err := r.d.WQ.CreateEmbedToken(ctx, dbgen.CreateEmbedTokenParams{
		ID:          params.ID,
		WorkspaceID: params.WorkspaceID,
		AssetID:     params.AssetID,
		CreatedBy:   params.CreatedBy,
		Label:       params.Label,
	})
	if err != nil {
		if isUniqueConstraintErr(err) {
			return repository.EmbedToken{}, apperr.ErrConflict
		}
		return repository.EmbedToken{}, err
	}
	return toEmbedToken(row), nil
}

// GetByID loads a token by its 16-char id regardless of revocation status.
// Returns apperr.ErrNotFound if id does not exist.
func (r *EmbedTokenRepo) GetByID(ctx context.Context, id string) (repository.EmbedToken, error) {
	row, err := r.d.RQ.GetEmbedTokenByID(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.EmbedToken{}, apperr.ErrNotFound
		}
		return repository.EmbedToken{}, err
	}
	return toEmbedToken(row), nil
}

// GetActiveByAssetID returns the single non-revoked token for an asset.
// Returns apperr.ErrNotFound if none exists.
func (r *EmbedTokenRepo) GetActiveByAssetID(
	ctx context.Context,
	workspaceID, assetID string,
) (repository.EmbedToken, error) {
	row, err := r.d.RQ.GetActiveEmbedTokenByAssetID(ctx, dbgen.GetActiveEmbedTokenByAssetIDParams{
		WorkspaceID: workspaceID,
		AssetID:     assetID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.EmbedToken{}, apperr.ErrNotFound
		}
		return repository.EmbedToken{}, err
	}
	return toEmbedToken(row), nil
}

// Revoke sets revoked_at = now() on the given token id, scoped to workspace.
// Returns apperr.ErrNotFound if the token does not exist or is already revoked.
func (r *EmbedTokenRepo) Revoke(ctx context.Context, workspaceID, id string) error {
	rows, err := r.d.WQ.RevokeEmbedToken(ctx, dbgen.RevokeEmbedTokenParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		return err
	}
	if rows == 0 {
		return apperr.ErrNotFound
	}
	return nil
}

func toEmbedToken(t dbgen.AssetEmbedToken) repository.EmbedToken {
	return repository.EmbedToken{
		ID:          t.ID,
		WorkspaceID: t.WorkspaceID,
		AssetID:     t.AssetID,
		CreatedBy:   t.CreatedBy,
		Label:       t.Label,
		CreatedAt:   t.CreatedAt,
		RevokedAt:   t.RevokedAt,
	}
}

// isUniqueConstraintErr reports whether err is a SQLite unique-constraint violation.
func isUniqueConstraintErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
