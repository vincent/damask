package mcp

import (
	"context"
	"errors"
	"fmt"

	"damask/server/internal/auth"
)

var errUnauthenticated = errors.New("not authenticated")

// principal returns the authenticated claims attached by the HTTP bridge.
func principal(ctx context.Context) (*auth.Claims, error) {
	c, _ := ctx.Value(principalKey{}).(*auth.Claims)
	if c == nil {
		return nil, errUnauthenticated
	}
	return c, nil
}

// requireRole mirrors the REST middleware stack for write tools: viewer API
// tokens are read-only, and the caller's effective role (member role capped by
// the token role) must be at least minRole.
func (s *Server) requireRole(ctx context.Context, minRole auth.Role) (*auth.Claims, error) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if claims.APITokenID != "" && claims.TokenRole == auth.Viewer {
		return nil, errors.New("forbidden: viewer API tokens are read-only")
	}
	member, err := s.d.Workspace.GetMember(ctx, claims.WorkspaceID, claims.UserID)
	if err != nil {
		return nil, toolErr(err)
	}
	role := auth.CapRole(claims, auth.Role(member.Role))
	if !auth.RoleAtLeast(role, minRole) {
		return nil, fmt.Errorf("forbidden: this action requires the %s role", minRole)
	}
	return claims, nil
}

// requireWrite is requireRole for actions the REST API leaves open to every
// workspace member (e.g. creating shares): only viewer tokens are refused.
func (s *Server) requireWrite(ctx context.Context) (*auth.Claims, error) {
	return s.requireRole(ctx, auth.Viewer)
}
