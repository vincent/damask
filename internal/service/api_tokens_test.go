package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/auth"
	"damask/server/internal/db"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

const (
	apiTokTestWS     = "ws_tok"
	apiTokTestEditor = "user_editor"
	apiTokTestOther  = "user_other"
)

// newAPITokenEnv returns the production repositories over a fresh database
// holding workspace apiTokTestWS and the users apiTokTestEditor (an editor
// member) and apiTokTestOther (an owner member).
func newAPITokenEnv(t *testing.T) (*db.DB, app.Stores) {
	t.Helper()
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: apiTokTestWS})
	for id, role := range map[string]auth.Role{apiTokTestEditor: auth.Editor, apiTokTestOther: auth.Owner} {
		fx.User(t, d, fx.UserOpts{ID: id})
		fx.Member(t, d, fx.MemberOpts{WorkspaceID: apiTokTestWS, UserID: id, Role: string(role)})
	}
	return d, st
}

func newAPITokenSvc(t *testing.T) (service.APITokenService, *reposqlc.APITokenRepo) {
	t.Helper()
	_, st := newAPITokenEnv(t)
	return service.NewAPITokenService(st.APIToken, st.Workspace), st.APIToken
}

func TestAPITokenCreate_Validation(t *testing.T) {
	svc, _ := newAPITokenSvc(t)
	past := time.Now().Add(-time.Hour)
	tooFar := time.Now().Add(2 * 365 * 24 * time.Hour)

	tests := []struct {
		name    string
		params  service.CreateAPITokenParams
		wantErr error
	}{
		{"empty name", service.CreateAPITokenParams{Name: "  ", Role: "viewer"}, apperr.ErrInvalidInput},
		{"bad role", service.CreateAPITokenParams{Name: "wp", Role: "admin"}, apperr.ErrInvalidInput},
		{
			"expiry in past",
			service.CreateAPITokenParams{Name: "wp", Role: "viewer", ExpiresAt: &past},
			apperr.ErrInvalidInput,
		},
		{
			"expiry too far",
			service.CreateAPITokenParams{Name: "wp", Role: "viewer", ExpiresAt: &tooFar},
			apperr.ErrInvalidInput,
		},
		{"role above membership", service.CreateAPITokenParams{Name: "wp", Role: "owner"}, apperr.ErrForbidden},
		{"ok", service.CreateAPITokenParams{Name: "wp", Role: "editor"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.Create(context.Background(), apiTokTestWS, apiTokTestEditor, tt.params)
			if tt.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestAPITokenCreate_NonMemberRejected(t *testing.T) {
	svc, _ := newAPITokenSvc(t)
	_, err := svc.Create(context.Background(), apiTokTestWS, "stranger", service.CreateAPITokenParams{
		Name: "x", Role: "viewer",
	})
	if err == nil {
		t.Fatal("expected error for non-member")
	}
}

func TestAPITokenLifecycle(t *testing.T) {
	ctx := context.Background()
	svc, _ := newAPITokenSvc(t)

	created, err := svc.Create(ctx, apiTokTestWS, apiTokTestEditor, service.CreateAPITokenParams{
		Name: "WordPress", Role: "viewer",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(created.Secret, auth.APITokenPrefix) {
		t.Fatalf("secret %q lacks prefix", created.Secret)
	}
	if !strings.HasPrefix(created.Secret, created.TokenPrefix) {
		t.Fatalf("display prefix %q is not a prefix of the secret", created.TokenPrefix)
	}

	p, err := svc.VerifyAPIToken(ctx, created.Secret)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if p.UserID != apiTokTestEditor || p.WorkspaceID != apiTokTestWS || p.Role != auth.Viewer {
		t.Fatalf("unexpected principal %+v", p)
	}

	list, err := svc.List(ctx, apiTokTestWS, apiTokTestEditor)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v (%d items)", err, len(list))
	}
	if list[0].LastUsedAt == nil {
		t.Error("expected last_used_at to be recorded after verify")
	}

	// Another user cannot revoke it.
	if revErr := svc.Revoke(ctx, apiTokTestWS, apiTokTestOther, created.ID); !errors.Is(revErr, apperr.ErrNotFound) {
		t.Fatalf("revoke by other user: got %v, want ErrNotFound", revErr)
	}
	if revErr := svc.Revoke(ctx, apiTokTestWS, apiTokTestEditor, created.ID); revErr != nil {
		t.Fatalf("revoke: %v", revErr)
	}
	if _, verErr := svc.VerifyAPIToken(ctx, created.Secret); verErr == nil {
		t.Fatal("revoked token must not verify")
	}
}

func TestAPITokenVerify_Rejects(t *testing.T) {
	ctx := context.Background()
	svc, repo := newAPITokenSvc(t)

	expired := time.Now().Add(-time.Minute)
	expiredSecret := auth.APITokenPrefix + "expiredsecret"
	sum := sha256.Sum256([]byte(expiredSecret))
	// Seed an already-expired token directly; Create would reject the expiry.
	if _, err := repo.Create(ctx, repository.CreateAPITokenParams{
		ID: "t1", WorkspaceID: apiTokTestWS, UserID: apiTokTestEditor, Name: "old",
		TokenPrefix: "dmk_x", TokenHash: hex.EncodeToString(sum[:]), Role: "viewer", ExpiresAt: &expired,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	tests := []struct {
		name   string
		secret string
	}{
		{"no prefix", "abc"},
		{"unknown", auth.APITokenPrefix + "doesnotexist"},
		{"jwt-looking", "eyJhbGciOi.x.y"},
		{"expired", expiredSecret},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := svc.VerifyAPIToken(ctx, tt.secret); err == nil {
				t.Fatal("expected verification failure")
			}
		})
	}
}

func TestAPITokenVerify_RejectsRemovedMember(t *testing.T) {
	ctx := context.Background()
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: apiTokTestWS})
	fx.User(t, d, fx.UserOpts{ID: apiTokTestEditor})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: apiTokTestWS, UserID: apiTokTestEditor, Role: string(auth.Editor)})
	ws := st.Workspace
	svc := service.NewAPITokenService(st.APIToken, ws)
	created, err := svc.Create(ctx, apiTokTestWS, apiTokTestEditor, service.CreateAPITokenParams{
		Name: "ci", Role: string(auth.Viewer),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, verifyErr := svc.VerifyAPIToken(ctx, created.Secret); verifyErr != nil {
		t.Fatalf("verify while member: %v", verifyErr)
	}
	if delErr := ws.DeleteMember(ctx, apiTokTestWS, apiTokTestEditor); delErr != nil {
		t.Fatalf("remove member: %v", delErr)
	}
	if _, verifyErr := svc.VerifyAPIToken(ctx, created.Secret); verifyErr == nil {
		t.Fatal("token still accepted after its owner left the workspace")
	}
}
