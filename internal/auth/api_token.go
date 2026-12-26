package auth

import (
	"context"
	"errors"
	"strings"
	"time"
)

// APITokenPrefix marks a bearer credential as a personal API token rather
// than a JWT. It also makes leaked tokens easy to grep for in secret scanners.
const APITokenPrefix = "dmk_"

var errAPITokensDisabled = errors.New("api tokens are not enabled")

// APITokenPrincipal is what a verified API token resolves to.
type APITokenPrincipal struct {
	TokenID     string
	UserID      string
	WorkspaceID string
	Role        Role
}

// APITokenVerifier resolves a plaintext API token to its principal. It must
// return an error for unknown, revoked or expired tokens.
type APITokenVerifier interface {
	VerifyAPIToken(ctx context.Context, secret string) (*APITokenPrincipal, error)
}

// SetAPITokenVerifier enables API-token authentication on every middleware
// built from this Maker. Must be called before the server starts serving.
func (m *Maker) SetAPITokenVerifier(v APITokenVerifier) { m.apiVerifier = v }

// IsAPIToken reports whether a bearer credential is a personal API token.
func IsAPIToken(tokenStr string) bool { return strings.HasPrefix(tokenStr, APITokenPrefix) }

// authenticate resolves a bearer credential (JWT or API token) to Claims.
func (m *Maker) authenticate(ctx context.Context, tokenStr string) (*Claims, error) {
	if !IsAPIToken(tokenStr) {
		return m.VerifyToken(tokenStr)
	}
	if m.apiVerifier == nil {
		return nil, errAPITokensDisabled
	}
	p, err := m.apiVerifier.VerifyAPIToken(ctx, tokenStr)
	if err != nil {
		return nil, err
	}
	return &Claims{
		UserID:      p.UserID,
		WorkspaceID: p.WorkspaceID,
		APITokenID:  p.TokenID,
		TokenRole:   p.Role,
	}, nil
}

// CapRole lowers role to the API token's role when the request was made with
// a token whose role is lower. Session (JWT) requests are returned unchanged.
func CapRole(claims *Claims, role Role) Role {
	if claims == nil || claims.TokenRole == "" {
		return role
	}
	if roleRank[claims.TokenRole] < roleRank[role] {
		return claims.TokenRole
	}
	return role
}

// RoleAtLeast reports whether role meets or exceeds minRole.
func RoleAtLeast(role, minRole Role) bool { return roleRank[role] >= roleRank[minRole] }

// TokenExpired reports whether an API token's expiry (nil = never) has passed.
func TokenExpired(expiresAt *time.Time, now time.Time) bool {
	return expiresAt != nil && !expiresAt.After(now)
}
