package api

import (
	"context"
	"strings"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/service"

	"github.com/gofiber/fiber/v3"
)

// PersonalTokenResponse describes a personal API token without its secret.
type PersonalTokenResponse struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	TokenPrefix string  `json:"token_prefix"`
	Role        string  `json:"role"`
	ExpiresAt   *string `json:"expires_at,omitempty"`
	LastUsedAt  *string `json:"last_used_at,omitempty"`
	RevokedAt   *string `json:"revoked_at,omitempty"`
	CreatedAt   string  `json:"created_at"`
}

// CreatedPersonalTokenResponse is returned once at creation and includes the secret.
type CreatedPersonalTokenResponse struct {
	PersonalTokenResponse

	// Token is the plaintext secret. It is never retrievable again.
	Token string `json:"token"`
}

// CreatePersonalTokenRequest is the body of POST /api/v1/api-tokens.
type CreatePersonalTokenRequest struct {
	Name string `json:"name"`
	// Role caps what the token can do; it may not exceed your own role.
	Role string `enums:"viewer,editor,owner" json:"role"`
	// ExpiresAt is an optional RFC3339 timestamp; omit for a non-expiring token.
	ExpiresAt *string `json:"expires_at,omitempty"`

	parsedExpiry *time.Time
}

func (r *CreatePersonalTokenRequest) Valid(_ context.Context) map[string]string {
	p := map[string]string{}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		p["name"] = validationRequired
	}
	switch auth.Role(r.Role) {
	case auth.Viewer, auth.Editor, auth.Owner:
	default:
		p["role"] = "must be viewer, editor, or owner"
	}
	if r.ExpiresAt != nil && *r.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, *r.ExpiresAt)
		if err != nil {
			p["expires_at"] = "must be an RFC3339 timestamp"
		} else {
			r.parsedExpiry = &t
		}
	}
	return p
}

func formatOptTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func apiTokenDTOToResponse(d *service.APITokenDTO) PersonalTokenResponse {
	return PersonalTokenResponse{
		ID:          d.ID,
		Name:        d.Name,
		TokenPrefix: d.TokenPrefix,
		Role:        d.Role,
		ExpiresAt:   formatOptTime(d.ExpiresAt),
		LastUsedAt:  formatOptTime(d.LastUsedAt),
		RevokedAt:   formatOptTime(d.RevokedAt),
		CreatedAt:   d.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// handleListAPITokens lists the caller's personal API tokens in the current workspace.
//
// @Summary List my API tokens
// @Description Returns the caller's tokens (including revoked ones) for the current workspace, newest first. Secrets are never returned. Not callable with an API token.
// @Tags API Tokens
// @Produce json
// @Security BearerAuth
// @Success 200 {array} PersonalTokenResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Called with an API token"
// @Router /api/v1/api-tokens [get].
func (s *Server) handleListAPITokens(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	tokens, err := s.apiTokens.List(c.Context(), claims.WorkspaceID, claims.UserID)
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	out := make([]PersonalTokenResponse, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, apiTokenDTOToResponse(t))
	}
	return c.JSON(out)
}

// handleCreateAPIToken issues a personal API token.
//
// @Summary Create an API token
// @Description Issues a long-lived bearer token (prefixed "dmk_") for integrations such as CMS plugins and scripts. Send it as "Authorization: Bearer <token>". The token's role caps your workspace role. The plaintext token is only returned in this response. Not callable with an API token.
// @Tags API Tokens
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body CreatePersonalTokenRequest true "Token settings"
// @Success 201 {object} CreatedPersonalTokenResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Role exceeds yours, or called with an API token"
// @Failure 422 {object} ValidationErrorResponse "Validation failed"
// @Router /api/v1/api-tokens [post].
func (s *Server) handleCreateAPIToken(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	req, ok := decodeAndValidate(c, &CreatePersonalTokenRequest{})
	if !ok {
		return nil
	}
	created, err := s.apiTokens.Create(c.Context(), claims.WorkspaceID, claims.UserID, service.CreateAPITokenParams{
		Name:      req.Name,
		Role:      req.Role,
		ExpiresAt: req.parsedExpiry,
	})
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(CreatedPersonalTokenResponse{
		PersonalTokenResponse: apiTokenDTOToResponse(&created.APITokenDTO),
		Token:                 created.Secret,
	})
}

// handleRevokeAPIToken revokes one of the caller's API tokens.
//
// @Summary Revoke an API token
// @Description Immediately invalidates the token. Not callable with an API token.
// @Tags API Tokens
// @Security BearerAuth
// @Param id path string true "Token ID"
// @Success 204
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Called with an API token"
// @Failure 404 {object} ErrorResponse "Token not found or already revoked"
// @Router /api/v1/api-tokens/{id} [delete].
func (s *Server) handleRevokeAPIToken(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	if err := s.apiTokens.Revoke(c.Context(), claims.WorkspaceID, claims.UserID, c.Params("id")); err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
