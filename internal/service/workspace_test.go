package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"damask/server/internal/ai"
	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/auth"
	"damask/server/internal/db"
	"damask/server/internal/repository"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

var stubResolver ai.KeyResolver = func(_ context.Context, _, _ string) (string, ai.KeySource, error) {
	return "", "", nil
}

// newWorkspaceSvc builds a WorkspaceService over the production repositories
// on a fresh SQLite database. The *db.DB is for fx fixtures.
func newWorkspaceSvc(t *testing.T) (service.WorkspaceService, *db.DB) {
	t.Helper()
	d, st := stores.New(t)
	return service.NewWorkspaceService(st.Workspace, st.User, "test-app-secret", stubResolver), d
}

// newWorkspaceSvcWithUsers is newWorkspaceSvc plus the stores, for assertions
// on persisted state.
func newWorkspaceSvcWithUsers(t *testing.T) (service.WorkspaceService, *db.DB, app.Stores) {
	t.Helper()
	d, st := stores.New(t)
	return service.NewWorkspaceService(st.Workspace, st.User, "test-app-secret", stubResolver), d, st
}

// seedMember creates a user (email derived from userID) and adds it to workspace ws_1.
func seedMember(t *testing.T, d *db.DB, userID string, role auth.Role) {
	t.Helper()
	fx.User(t, d, fx.UserOpts{ID: userID, Email: userID + "@example.com"})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: "ws_1", UserID: userID, Role: string(role)})
}

// --- Get ---

func TestWorkspaceService_Get_NotFound(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	_, err := svc.Get(context.Background(), "ws_nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestWorkspaceService_Get_OK(t *testing.T) {
	svc, d := newWorkspaceSvc(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Acme", VersionRetentionCount: 5})
	dto, err := svc.Get(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Name != "Acme" {
		t.Errorf("Name: got %q, want %q", dto.Name, "Acme")
	}
	if dto.VersionRetentionCount != 5 {
		t.Errorf("VersionRetentionCount: got %d, want 5", dto.VersionRetentionCount)
	}
}

// --- Update ---

func TestWorkspaceService_Update_VersionRetention(t *testing.T) {
	svc, d := newWorkspaceSvc(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test", VersionRetentionCount: 3})
	newCount := int64(10)
	dto, err := svc.Update(
		context.Background(),
		"ws_1",
		service.UpdateWorkspaceParams{VersionRetentionCount: &newCount},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.VersionRetentionCount != 10 {
		t.Errorf("VersionRetentionCount: got %d, want 10", dto.VersionRetentionCount)
	}
	// The change is persisted, not just echoed.
	got, err := svc.Get(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.VersionRetentionCount != 10 {
		t.Errorf("persisted VersionRetentionCount: got %d, want 10", got.VersionRetentionCount)
	}
}

func TestWorkspaceService_Update_ExifSettings(t *testing.T) {
	svc, d := newWorkspaceSvc(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	keepTrue := true
	dto, err := svc.Update(context.Background(), "ws_1", service.UpdateWorkspaceParams{ExifKeep: &keepTrue})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !dto.ExifKeep {
		t.Error("ExifKeep should be true after update")
	}
	if dto.ExifKeepGps {
		t.Error("ExifKeepGps should be unchanged (false)")
	}
}

func TestWorkspaceService_Update_NotFound(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	count := int64(5)
	_, err := svc.Update(context.Background(), "ws_nope", service.UpdateWorkspaceParams{VersionRetentionCount: &count})
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- Me ---

func TestWorkspaceService_Me_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Acme"})
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "alice@example.com", Name: "Alice"})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: "ws_1", UserID: "u_1", Role: string(auth.Owner)})

	dto, err := svc.Me(context.Background(), "ws_1", "u_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.UserEmail != "alice@example.com" {
		t.Errorf("UserEmail: got %q, want alice@example.com", dto.UserEmail)
	}
	if dto.Role != string(auth.Owner) {
		t.Errorf("Role: got %q, want owner", dto.Role)
	}
	if dto.Workspace.Name != "Acme" {
		t.Errorf("Workspace.Name: got %q, want Acme", dto.Workspace.Name)
	}
}

func TestWorkspaceService_Me_NotMember(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Acme"})
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "alice@example.com", Name: "Alice"})

	_, err := svc.Me(context.Background(), "ws_1", "u_1")
	if !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-member, got %v", err)
	}
}

// --- ListForUser ---

func TestWorkspaceService_ListForUser_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Alpha"})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_2", Name: "Beta"})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_3", Name: "Not mine"})
	fx.User(t, d, fx.UserOpts{ID: "u_1"})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: "ws_1", UserID: "u_1", Role: string(auth.Owner)})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: "ws_2", UserID: "u_1", Role: string(auth.Editor)})

	list, err := svc.ListForUser(context.Background(), "u_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 workspaces, got %d", len(list))
	}
	roles := map[string]string{}
	for _, ws := range list {
		roles[ws.ID] = ws.Role
	}
	if roles["ws_1"] != string(auth.Owner) || roles["ws_2"] != string(auth.Editor) {
		t.Errorf("unexpected roles: %v", roles)
	}
}

func TestWorkspaceService_ListForUser_Empty(t *testing.T) {
	t.Parallel()
	svc, _, _ := newWorkspaceSvcWithUsers(t)
	list, err := svc.ListForUser(context.Background(), "u_nobody")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("expected empty list, got %d", len(list))
	}
}

// --- CountAssets ---

func TestWorkspaceService_CountAssets(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_2", Name: "Other"})

	n, err := svc.CountAssets(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 0 {
		t.Errorf("empty workspace: got %d assets, want 0", n)
	}

	fx.Asset(t, d, fx.AssetOpts{WorkspaceID: "ws_1"})
	fx.Asset(t, d, fx.AssetOpts{WorkspaceID: "ws_1"})
	fx.Asset(t, d, fx.AssetOpts{WorkspaceID: "ws_2"})
	n, err = svc.CountAssets(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 2 {
		t.Errorf("got %d assets, want 2 (other workspace excluded)", n)
	}
}

// --- GetMember ---

func TestWorkspaceService_GetMember_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "bob@example.com", Name: "Bob"})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: "ws_1", UserID: "u_1", Role: string(auth.Editor)})

	m, err := svc.GetMember(context.Background(), "ws_1", "u_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Email != "bob@example.com" {
		t.Errorf("Email: got %q, want bob@example.com", m.Email)
	}
	if m.Name != "Bob" {
		t.Errorf("Name: got %q, want Bob", m.Name)
	}
	if m.Role != string(auth.Editor) {
		t.Errorf("Role: got %q, want editor", m.Role)
	}
}

func TestWorkspaceService_GetMember_NotFound(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	_, err := svc.GetMember(context.Background(), "ws_1", "u_nobody")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- ListMembers ---

func TestWorkspaceService_ListMembers_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_1", auth.Owner)
	seedMember(t, d, "u_2", auth.Editor)

	members, err := svc.ListMembers(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(members) != 2 {
		t.Errorf("expected 2 members, got %d", len(members))
	}
}

// --- RemoveMember ---

func TestWorkspaceService_RemoveMember_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)
	seedMember(t, d, "u_editor", auth.Editor)

	err := svc.RemoveMember(context.Background(), "ws_1", "u_owner", "u_editor")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	members, _ := svc.ListMembers(context.Background(), "ws_1")
	if len(members) != 1 {
		t.Errorf("expected 1 member remaining, got %d", len(members))
	}
}

func TestWorkspaceService_RemoveMember_CannotRemoveSelf(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_1", auth.Owner)

	err := svc.RemoveMember(context.Background(), "ws_1", "u_1", "u_1")
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput removing self, got %v", err)
	}
}

func TestWorkspaceService_RemoveMember_CannotRemoveLastOwner(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)
	seedMember(t, d, "u_caller", auth.Editor)

	err := svc.RemoveMember(context.Background(), "ws_1", "u_caller", "u_owner")
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput removing last owner, got %v", err)
	}
}

// --- UpdateMemberRole ---

func TestWorkspaceService_UpdateMemberRole_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)
	seedMember(t, d, "u_editor", auth.Editor)

	err := svc.UpdateMemberRole(context.Background(), "ws_1", "u_owner", "u_editor", string(auth.Owner))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m, _ := svc.GetMember(context.Background(), "ws_1", "u_editor")
	if m.Role != string(auth.Owner) {
		t.Errorf("Role: got %q, want owner", m.Role)
	}
}

func TestWorkspaceService_UpdateMemberRole_CannotDemoteLastOwner(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)

	err := svc.UpdateMemberRole(context.Background(), "ws_1", "u_owner", "u_owner", string(auth.Editor))
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput demoting last owner, got %v", err)
	}
}

// --- CreateInvite / ListInvites / DeleteInvite ---

func TestWorkspaceService_CreateInvite_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)

	inv, err := svc.CreateInvite(context.Background(), "ws_1", "u_owner", service.CreateInviteParams{
		Email: "newbie@example.com",
		Role:  auth.Editor,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inv.Email != "newbie@example.com" {
		t.Errorf("Email: got %q, want newbie@example.com", inv.Email)
	}
	if inv.InviteToken == "" {
		t.Error("expected non-empty InviteToken")
	}
}

func TestWorkspaceService_ListInvites_TokenOmitted(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)
	if _, err := svc.CreateInvite(context.Background(), "ws_1", "u_owner", service.CreateInviteParams{
		Email: "x@example.com",
		Role:  auth.Editor,
	}); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	list, err := svc.ListInvites(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 invite, got %d", len(list))
	}
	if list[0].InviteToken != "" {
		t.Error("InviteToken should be empty in list response")
	}
}

func TestWorkspaceService_DeleteInvite_OK(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	seedMember(t, d, "u_owner", auth.Owner)
	inv, err := svc.CreateInvite(context.Background(), "ws_1", "u_owner", service.CreateInviteParams{
		Email: "x@example.com",
		Role:  auth.Editor,
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	err = svc.DeleteInvite(context.Background(), "ws_1", inv.ID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	list, _ := svc.ListInvites(context.Background(), "ws_1")
	if len(list) != 0 {
		t.Errorf("expected 0 invites after delete, got %d", len(list))
	}
}

// --- AcceptInvite ---

func TestWorkspaceService_AcceptInvite_OK(t *testing.T) {
	t.Parallel()
	svc, d, st := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})
	fx.User(t, d, fx.UserOpts{ID: "u_owner"})

	// create invite directly in the repo so we have the token
	rawInv, err := st.Workspace.CreateInvite(context.Background(), repository.Invite{
		WorkspaceID: "ws_1",
		Email:       "newbie@example.com",
		Role:        string(auth.Editor),
		InvitedBy:   "u_owner",
		ExpiresAt:   time.Now().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	result, err := svc.AcceptInvite(context.Background(), service.AcceptInviteParams{
		Token:        rawInv.Token,
		Name:         "Newbie",
		PasswordHash: "hashed",
		UserID:       "u_new",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.UserEmail != "newbie@example.com" {
		t.Errorf("UserEmail: got %q, want newbie@example.com", result.UserEmail)
	}
	if result.InviterID != "u_owner" {
		t.Errorf("InviterID: got %q, want u_owner", result.InviterID)
	}
	if result.InviteRole != string(auth.Editor) {
		t.Errorf("InviteRole: got %q, want editor", result.InviteRole)
	}
	// invite should now be marked accepted (no longer in pending list)
	list, _ := svc.ListInvites(context.Background(), "ws_1")
	if len(list) != 0 {
		t.Errorf("expected invite to be consumed, got %d pending", len(list))
	}
	// the new user exists and is a member with the invited role
	if _, err = st.User.GetByID(context.Background(), "u_new"); err != nil {
		t.Errorf("accepted user not created: %v", err)
	}
	m, err := st.Workspace.GetMember(context.Background(), "ws_1", "u_new")
	if err != nil {
		t.Fatalf("accepted user is not a member: %v", err)
	}
	if m.Role != string(auth.Editor) {
		t.Errorf("member Role: got %q, want editor", m.Role)
	}
}

func TestWorkspaceService_AcceptInvite_InvalidToken(t *testing.T) {
	t.Parallel()
	svc, d, _ := newWorkspaceSvcWithUsers(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1", Name: "Test"})

	_, err := svc.AcceptInvite(context.Background(), service.AcceptInviteParams{
		Token:        "bad-token",
		Name:         "Newbie",
		PasswordHash: "hashed",
		UserID:       "u_new",
	})
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for invalid token, got %v", err)
	}
}
