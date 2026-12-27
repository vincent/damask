package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/auth"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/token"

	"github.com/google/uuid"
)

const (
	apiTokenSecretLength  = 40 // base62 chars ≈ 238 bits of entropy
	apiTokenDisplayPrefix = 12 // "dmk_" + 8 chars, shown in listings
	maxAPITokenNameLength = 100
	maxAPITokenLifetime   = 366 * 24 * time.Hour
)

// errInvalidAPIToken is returned for every unknown/revoked/expired token so
// callers cannot distinguish the cases.
var errInvalidAPIToken = errors.New("invalid api token")

// APITokenDTO describes a token without its secret.
type APITokenDTO struct {
	ID          string
	Name        string
	TokenPrefix string
	Role        string
	ExpiresAt   *time.Time
	LastUsedAt  *time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
}

// CreatedAPITokenDTO is returned once, at creation, and carries the plaintext secret.
type CreatedAPITokenDTO struct {
	APITokenDTO

	Secret string
}

// CreateAPITokenParams is the input for APITokenService.Create.
type CreateAPITokenParams struct {
	Name string
	Role string
	// ExpiresAt is optional; nil means the token never expires.
	ExpiresAt *time.Time
}

// Validate checks the static constraints of the params.
func (p CreateAPITokenParams) Validate(now time.Time) error {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return fmt.Errorf("name is required: %w", apperr.ErrInvalidInput)
	}
	if len(name) > maxAPITokenNameLength {
		return fmt.Errorf("name must not exceed %d characters: %w", maxAPITokenNameLength, apperr.ErrInvalidInput)
	}
	switch auth.Role(p.Role) {
	case auth.Viewer, auth.Editor, auth.Owner:
	default:
		return fmt.Errorf("role must be viewer, editor or owner: %w", apperr.ErrInvalidInput)
	}
	if p.ExpiresAt != nil {
		if !p.ExpiresAt.After(now) {
			return fmt.Errorf("expires_at must be in the future: %w", apperr.ErrInvalidInput)
		}
		if p.ExpiresAt.Sub(now) > maxAPITokenLifetime {
			return fmt.Errorf("expires_at must be within one year: %w", apperr.ErrInvalidInput)
		}
	}
	return nil
}

type apiTokenService struct {
	tokens    *reposqlc.APITokenRepo
	workspace repository.WorkspaceRepository
	now       func() time.Time
}

// NewAPITokenService returns an APITokenService.
func NewAPITokenService(
	tokens *reposqlc.APITokenRepo,
	workspace repository.WorkspaceRepository,
) APITokenService {
	return &apiTokenService{tokens: tokens, workspace: workspace, now: time.Now}
}

// hashAPIToken returns the hex sha256 of a plaintext token. A fast hash is
// appropriate here: the secret is high-entropy random, not a password.
func hashAPIToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (s *apiTokenService) Create(
	ctx context.Context,
	workspaceID, userID string,
	p CreateAPITokenParams,
) (*CreatedAPITokenDTO, error) {
	if err := p.Validate(s.now()); err != nil {
		return nil, err
	}
	member, err := s.workspace.GetMember(ctx, workspaceID, userID)
	if err != nil {
		return nil, fmt.Errorf("api token: load membership: %w", err)
	}
	if !auth.RoleAtLeast(auth.Role(member.Role), auth.Role(p.Role)) {
		return nil, fmt.Errorf("token role cannot exceed your workspace role: %w", apperr.ErrForbidden)
	}

	random, err := token.NewBase62(apiTokenSecretLength)
	if err != nil {
		return nil, fmt.Errorf("api token: generate secret: %w", err)
	}
	secret := auth.APITokenPrefix + random

	created, err := s.tokens.Create(ctx, repository.CreateAPITokenParams{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		UserID:      userID,
		Name:        strings.TrimSpace(p.Name),
		TokenPrefix: secret[:apiTokenDisplayPrefix],
		TokenHash:   hashAPIToken(secret),
		Role:        p.Role,
		ExpiresAt:   p.ExpiresAt,
	})
	if err != nil {
		return nil, err
	}
	return &CreatedAPITokenDTO{APITokenDTO: apiTokenToDTO(created), Secret: secret}, nil
}

func (s *apiTokenService) List(ctx context.Context, workspaceID, userID string) ([]*APITokenDTO, error) {
	rows, err := s.tokens.ListByUser(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	out := make([]*APITokenDTO, 0, len(rows))
	for _, r := range rows {
		d := apiTokenToDTO(r)
		out = append(out, &d)
	}
	return out, nil
}

func (s *apiTokenService) Revoke(ctx context.Context, workspaceID, userID, id string) error {
	return s.tokens.Revoke(ctx, workspaceID, userID, id)
}

// VerifyAPIToken implements auth.APITokenVerifier.
func (s *apiTokenService) VerifyAPIToken(ctx context.Context, secret string) (*auth.APITokenPrincipal, error) {
	if !auth.IsAPIToken(secret) {
		return nil, errInvalidAPIToken
	}
	t, err := s.tokens.GetByHash(ctx, hashAPIToken(secret))
	if err != nil {
		if errors.Is(err, apperr.ErrNotFound) {
			return nil, errInvalidAPIToken
		}
		return nil, fmt.Errorf("api token: lookup: %w", err)
	}
	if t.RevokedAt != nil || auth.TokenExpired(t.ExpiresAt, s.now()) {
		return nil, errInvalidAPIToken
	}
	// A token outlives sessions, so it must stop working as soon as its owner
	// leaves (or is removed from) the workspace.
	if _, memberErr := s.workspace.GetMember(ctx, t.WorkspaceID, t.UserID); memberErr != nil {
		if errors.Is(memberErr, apperr.ErrNotFound) {
			return nil, errInvalidAPIToken
		}
		return nil, fmt.Errorf("api token: load membership: %w", memberErr)
	}
	if touchErr := s.tokens.Touch(ctx, t.ID); touchErr != nil {
		// Usage tracking is best-effort; never fail authentication over it.
		slog.WarnContext(ctx, "api token: record usage", "token_id", t.ID, "error", touchErr)
	}
	return &auth.APITokenPrincipal{
		TokenID:     t.ID,
		UserID:      t.UserID,
		WorkspaceID: t.WorkspaceID,
		Role:        auth.Role(t.Role),
	}, nil
}

func apiTokenToDTO(t repository.APIToken) APITokenDTO {
	return APITokenDTO{
		ID:          t.ID,
		Name:        t.Name,
		TokenPrefix: t.TokenPrefix,
		Role:        t.Role,
		ExpiresAt:   t.ExpiresAt,
		LastUsedAt:  t.LastUsedAt,
		RevokedAt:   t.RevokedAt,
		CreatedAt:   t.CreatedAt,
	}
}
