package reposqlc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// APITokenRepo handles persistence for personal API tokens. Lookups by
// secret go through the sha256 hash only; the plaintext is never stored.
type APITokenRepo struct {
	d *db.DB
}

// NewAPITokenRepo returns an APITokenRepo backed by sqlc-generated queries.
func NewAPITokenRepo(d *db.DB) *APITokenRepo {
	return &APITokenRepo{d: d}
}

// Create inserts a token row. Returns apperr.ErrConflict on a hash collision.
func (r *APITokenRepo) Create(ctx context.Context, p repository.CreateAPITokenParams) (repository.APIToken, error) {
	row, err := r.d.WQ.CreateAPIToken(ctx, dbgen.CreateAPITokenParams{
		ID:          p.ID,
		WorkspaceID: p.WorkspaceID,
		UserID:      p.UserID,
		Name:        p.Name,
		TokenPrefix: p.TokenPrefix,
		TokenHash:   p.TokenHash,
		Role:        p.Role,
		ExpiresAt:   p.ExpiresAt,
	})
	if err != nil {
		if isUniqueConstraintErr(err) {
			return repository.APIToken{}, apperr.ErrConflict
		}
		return repository.APIToken{}, fmt.Errorf("create api token: %w", err)
	}
	return toAPIToken(row), nil
}

// GetByHash loads a token by sha256(secret) regardless of revocation or
// expiry. Returns apperr.ErrNotFound if no row matches.
func (r *APITokenRepo) GetByHash(ctx context.Context, hash string) (repository.APIToken, error) {
	row, err := r.d.RQ.GetAPITokenByHash(ctx, hash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.APIToken{}, apperr.ErrNotFound
		}
		return repository.APIToken{}, fmt.Errorf("get api token: %w", err)
	}
	return toAPIToken(row), nil
}

// ListByUser returns every token (including revoked) a user owns in a workspace.
func (r *APITokenRepo) ListByUser(ctx context.Context, workspaceID, userID string) ([]repository.APIToken, error) {
	rows, err := r.d.RQ.ListAPITokensByUser(ctx, dbgen.ListAPITokensByUserParams{
		WorkspaceID: workspaceID,
		UserID:      userID,
	})
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	out := make([]repository.APIToken, 0, len(rows))
	for _, row := range rows {
		out = append(out, toAPIToken(row))
	}
	return out, nil
}

// Revoke sets revoked_at on a token owned by userID in workspaceID.
// Returns apperr.ErrNotFound if no active token matches.
func (r *APITokenRepo) Revoke(ctx context.Context, workspaceID, userID, id string) error {
	n, err := r.d.WQ.RevokeAPIToken(ctx, dbgen.RevokeAPITokenParams{
		ID:          id,
		WorkspaceID: workspaceID,
		UserID:      userID,
	})
	if err != nil {
		return fmt.Errorf("revoke api token: %w", err)
	}
	if n == 0 {
		return apperr.ErrNotFound
	}
	return nil
}

// Touch records usage. Implementations may throttle writes.
func (r *APITokenRepo) Touch(ctx context.Context, id string) error {
	if err := r.d.WQ.TouchAPIToken(ctx, id); err != nil {
		return fmt.Errorf("touch api token: %w", err)
	}
	return nil
}

func toAPIToken(t dbgen.ApiToken) repository.APIToken {
	return repository.APIToken{
		ID:          t.ID,
		WorkspaceID: t.WorkspaceID,
		UserID:      t.UserID,
		Name:        t.Name,
		TokenPrefix: t.TokenPrefix,
		TokenHash:   t.TokenHash,
		Role:        t.Role,
		ExpiresAt:   t.ExpiresAt,
		LastUsedAt:  t.LastUsedAt,
		RevokedAt:   t.RevokedAt,
		CreatedAt:   t.CreatedAt,
	}
}
