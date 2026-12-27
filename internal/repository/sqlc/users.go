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

// UserRepo handles persistence for User records.
type UserRepo struct {
	d *db.DB
	// writerDB/readerDB carry the raw-SQL handles used by getOne (reads) and
	// the hand-rolled UPDATE/DELETE statements (writes). Both are the open
	// transaction when d is tx-scoped (see db.DB.W and db.DB.R).
	writerDB rawDB
	readerDB rawDB
}

// NewUserRepo returns an UserRepo backed by sqlc-generated queries.
func NewUserRepo(d *db.DB) *UserRepo {
	return &UserRepo{d: d, writerDB: d.W(), readerDB: d.R()}
}

func (r *UserRepo) GetByID(ctx context.Context, id string) (repository.User, error) {
	return r.getOne(
		ctx,
		`SELECT id, email, password_hash, name, created_at, updated_at, oidc_sub, oidc_issuer, canva_user_id, google_user_id, avatar_url, auth_methods, avatar_storage_key, pending_email, display_name, deleted_at FROM users WHERE id = ? AND deleted_at IS NULL LIMIT 1`,
		id,
	)
}

func (r *UserRepo) GetByEmail(ctx context.Context, email string) (repository.User, error) {
	return r.getOne(
		ctx,
		`SELECT id, email, password_hash, name, created_at, updated_at, oidc_sub, oidc_issuer, canva_user_id, google_user_id, avatar_url, auth_methods, avatar_storage_key, pending_email, display_name, deleted_at FROM users WHERE email = ? AND deleted_at IS NULL LIMIT 1`,
		email,
	)
}

func (r *UserRepo) Create(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.CreateUser(ctx, dbgen.CreateUserParams{
		ID:           u.ID,
		Email:        u.Email,
		PasswordHash: u.PasswordHash,
		Name:         u.Name,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

func (r *UserRepo) Update(ctx context.Context, u repository.User) (repository.User, error) {
	return r.GetByID(ctx, u.ID)
}

func (r *UserRepo) UpdateProfile(ctx context.Context, id, displayName string) (repository.User, error) {
	if _, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET display_name = ?, updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		displayName,
		id,
	); err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, id)
}

func (r *UserRepo) UpdateAvatarKey(ctx context.Context, id, storageKey string) (repository.User, error) {
	if _, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET avatar_storage_key = ?, updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		storageKey,
		id,
	); err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, id)
}

func (r *UserRepo) ClearAvatarKey(ctx context.Context, id string) (repository.User, error) {
	if _, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET avatar_storage_key = NULL, updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		id,
	); err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, id)
}

func (r *UserRepo) SetPassword(ctx context.Context, id, passwordHash string) error {
	_, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET password_hash = ?, updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		passwordHash,
		id,
	)
	return err
}

func (r *UserRepo) SetAuthMethods(ctx context.Context, id, authMethods string) (repository.User, error) {
	if _, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET auth_methods = ?, updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		authMethods,
		id,
	); err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, id)
}

func (r *UserRepo) SetPendingEmail(ctx context.Context, id, email string) error {
	_, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET pending_email = ?, updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		email,
		id,
	)
	return err
}

func (r *UserRepo) ClearPendingEmail(ctx context.Context, id string) error {
	_, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET pending_email = NULL, updated_at = datetime('now') WHERE id = ?`,
		id,
	)
	return err
}

func (r *UserRepo) ConfirmEmailChange(ctx context.Context, id, pendingEmail string) (repository.User, error) {
	if _, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET email = pending_email, pending_email = NULL, updated_at = datetime('now') WHERE id = ? AND pending_email = ? AND deleted_at IS NULL`,
		id,
		pendingEmail,
	); err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, id)
}

func (r *UserRepo) SoftDelete(ctx context.Context, id string) error {
	_, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET deleted_at = datetime('now'), updated_at = datetime('now') WHERE id = ? AND deleted_at IS NULL`,
		id,
	)
	return err
}

func (r *UserRepo) AnonymizeDeletedUser(ctx context.Context, id string) error {
	_, err := r.writerDB.ExecContext(
		ctx,
		`UPDATE users SET email = 'deleted_' || id || '@deleted.invalid', display_name = 'Deleted user', password_hash = '', avatar_storage_key = NULL, avatar_url = NULL, pending_email = NULL, auth_methods = '[]', updated_at = datetime('now') WHERE id = ?`,
		id,
	)
	return err
}

func (r *UserRepo) HardDelete(ctx context.Context, id string) error {
	_, err := r.writerDB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return err
}

// GetByGoogleID returns the user linked to this Google sub ID.
func (r *UserRepo) GetByGoogleID(ctx context.Context, googleUserID string) (repository.User, error) {
	return r.getOne(
		ctx,
		`SELECT id, email, password_hash, name, created_at, updated_at, oidc_sub, oidc_issuer, canva_user_id, google_user_id, avatar_url, auth_methods, avatar_storage_key, pending_email, display_name, deleted_at FROM users WHERE google_user_id = ? AND deleted_at IS NULL LIMIT 1`,
		googleUserID,
	)
}

// GetByCanvaID returns the user linked to this Canva user ID.
func (r *UserRepo) GetByCanvaID(ctx context.Context, canvaUserID string) (repository.User, error) {
	return r.getOne(
		ctx,
		`SELECT id, email, password_hash, name, created_at, updated_at, oidc_sub, oidc_issuer, canva_user_id, google_user_id, avatar_url, auth_methods, avatar_storage_key, pending_email, display_name, deleted_at FROM users WHERE canva_user_id = ? AND deleted_at IS NULL LIMIT 1`,
		canvaUserID,
	)
}

// GetByOIDC returns the user linked to this OIDC issuer+sub pair.
func (r *UserRepo) GetByOIDC(ctx context.Context, issuer, sub string) (repository.User, error) {
	return r.getOne(
		ctx,
		`SELECT id, email, password_hash, name, created_at, updated_at, oidc_sub, oidc_issuer, canva_user_id, google_user_id, avatar_url, auth_methods, avatar_storage_key, pending_email, display_name, deleted_at FROM users WHERE oidc_issuer = ? AND oidc_sub = ? AND deleted_at IS NULL LIMIT 1`,
		issuer,
		sub,
	)
}

// CreateWithGoogle creates a new user with a Google identity in one query.
func (r *UserRepo) CreateWithGoogle(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.CreateUserWithGoogle(ctx, dbgen.CreateUserWithGoogleParams{
		ID:           u.ID,
		Email:        u.Email,
		Name:         u.Name,
		GoogleUserID: u.GoogleUserID,
		AvatarUrl:    u.AvatarURL,
		AuthMethods:  u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// CreateWithOIDC creates a new user with an OIDC identity in one query.
func (r *UserRepo) CreateWithOIDC(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.CreateUserWithOIDC(ctx, dbgen.CreateUserWithOIDCParams{
		ID:          u.ID,
		Email:       u.Email,
		Name:        u.Name,
		OidcIssuer:  u.OidcIssuer,
		OidcSub:     u.OidcSub,
		AvatarUrl:   u.AvatarURL,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// CreateWithCanva creates a new user with a Canva identity in one query.
func (r *UserRepo) CreateWithCanva(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.CreateUserWithCanva(ctx, dbgen.CreateUserWithCanvaParams{
		ID:          u.ID,
		Email:       u.Email,
		Name:        u.Name,
		CanvaUserID: u.CanvaUserID,
		AvatarUrl:   u.AvatarURL,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// LinkGoogle sets google_user_id + avatar_url + auth_methods on an existing user.
func (r *UserRepo) LinkGoogle(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.LinkGoogle(ctx, dbgen.LinkGoogleParams{
		ID:           u.ID,
		GoogleUserID: u.GoogleUserID,
		AvatarUrl:    u.AvatarURL,
		AuthMethods:  u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// LinkOIDC sets oidc_issuer + oidc_sub + avatar_url + auth_methods on an existing user.
func (r *UserRepo) LinkOIDC(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.LinkOIDC(ctx, dbgen.LinkOIDCParams{
		ID:          u.ID,
		OidcIssuer:  u.OidcIssuer,
		OidcSub:     u.OidcSub,
		AvatarUrl:   u.AvatarURL,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// LinkCanva sets canva_user_id + avatar_url + auth_methods on an existing user.
func (r *UserRepo) LinkCanva(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.LinkCanva(ctx, dbgen.LinkCanvaParams{
		ID:          u.ID,
		CanvaUserID: u.CanvaUserID,
		AvatarUrl:   u.AvatarURL,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// UnlinkGoogle clears google_user_id and updates auth_methods.
func (r *UserRepo) UnlinkGoogle(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.UnlinkGoogle(ctx, dbgen.UnlinkGoogleParams{
		ID:          u.ID,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// UnlinkOIDC clears oidc_sub/oidc_issuer and updates auth_methods.
func (r *UserRepo) UnlinkOIDC(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.UnlinkOIDC(ctx, dbgen.UnlinkOIDCParams{
		ID:          u.ID,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// UnlinkCanva clears canva_user_id and updates auth_methods.
func (r *UserRepo) UnlinkCanva(ctx context.Context, u repository.User) (repository.User, error) {
	_, err := r.d.WQ.UnlinkCanva(ctx, dbgen.UnlinkCanvaParams{
		ID:          u.ID,
		AuthMethods: u.AuthMethods,
	})
	if err != nil {
		return repository.User{}, err
	}
	return r.GetByID(ctx, u.ID)
}

// ListWorkspaceIDs returns the workspace IDs the user belongs to (ordered by join date).
func (r *UserRepo) ListWorkspaceIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := r.d.RQ.ListWorkspacesByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, w := range rows {
		ids[i] = w.ID
	}
	return ids, nil
}

func (r *UserRepo) getOne(ctx context.Context, query string, args ...any) (repository.User, error) {
	row := r.readerDB.QueryRowContext(ctx, query, args...)
	var u repository.User
	err := row.Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.Name,
		&u.CreatedAt,
		&u.UpdatedAt,
		&u.OidcSub,
		&u.OidcIssuer,
		&u.CanvaUserID,
		&u.GoogleUserID,
		&u.AvatarURL,
		&u.AuthMethods,
		&u.AvatarStorageKey,
		&u.PendingEmail,
		&u.DisplayName,
		&u.DeletedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.User{}, apperr.ErrNotFound
		}
		return repository.User{}, err
	}
	return u, nil
}
