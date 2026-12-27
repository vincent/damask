package service_test

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/db"
	"damask/server/internal/service"
	"damask/server/internal/storage"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"

	"golang.org/x/crypto/bcrypt"
)

// newUserSvc builds a UserService over the production repositories on a fresh
// SQLite database. The returned db is for fx fixtures; the stores are for
// asserting on persisted state.
func newUserSvc(t *testing.T) (service.UserService, *db.DB, app.Stores, storage.Storage) {
	t.Helper()
	d, st := stores.New(t)
	stor, err := storage.NewAferoMemoryStorage()
	if err != nil {
		t.Fatal(err)
	}
	return service.NewUserService(st.User, st.Workspace, stor), d, st, stor
}

func hashPassword(t *testing.T, plain string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

// --- Register ---

func TestUserService_Register_OK(t *testing.T) {
	svc, _, st, _ := newUserSvc(t)

	result, err := svc.Register(context.Background(), service.RegisterUserParams{
		UserID:        "u_1",
		Name:          "Alice",
		Email:         "alice@example.com",
		PasswordHash:  hashPassword(t, "secret"),
		WorkspaceName: "Alice's Workspace",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.User.Email != "alice@example.com" {
		t.Errorf("email = %q, want alice@example.com", result.User.Email)
	}
	if result.WorkspaceID == "" {
		t.Error("expected non-empty WorkspaceID")
	}

	// workspace should exist
	ws, err := st.Workspace.GetByID(context.Background(), result.WorkspaceID)
	if err != nil {
		t.Fatalf("workspace not found after register: %v", err)
	}
	if ws.Name != "Alice's Workspace" {
		t.Errorf("workspace name = %q, want %q", ws.Name, "Alice's Workspace")
	}
}

func TestUserService_Register_DuplicateEmail(t *testing.T) {
	svc, _, _, _ := newUserSvc(t)

	params := service.RegisterUserParams{
		UserID:        "u_1",
		Name:          "Alice",
		Email:         "alice@example.com",
		PasswordHash:  hashPassword(t, "secret"),
		WorkspaceName: "Alice's Workspace",
	}
	if _, err := svc.Register(context.Background(), params); err != nil {
		t.Fatalf("first register failed: %v", err)
	}

	params.UserID = "u_2"
	_, err := svc.Register(context.Background(), params)
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate email, got %v", err)
	}
}

// --- Login ---

func TestUserService_Login_OK(t *testing.T) {
	svc, _, _, _ := newUserSvc(t)

	plain := "s3cret!"
	_, err := svc.Register(context.Background(), service.RegisterUserParams{
		UserID:        "u_1",
		Name:          "Bob",
		Email:         "bob@example.com",
		PasswordHash:  hashPassword(t, plain),
		WorkspaceName: "Bob's Workspace",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	result, err := svc.Login(context.Background(), service.LoginUserParams{
		Email:         "bob@example.com",
		PlainPassword: plain,
	})
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if result.User.Email != "bob@example.com" {
		t.Errorf("email = %q", result.User.Email)
	}
	if result.WorkspaceID == "" {
		t.Error("expected non-empty WorkspaceID")
	}
}

func TestUserService_Login_WrongPassword(t *testing.T) {
	svc, _, _, _ := newUserSvc(t)

	_, err := svc.Register(context.Background(), service.RegisterUserParams{
		UserID:        "u_1",
		Name:          "Carol",
		Email:         "carol@example.com",
		PasswordHash:  hashPassword(t, "correct"),
		WorkspaceName: "Carol's Workspace",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	_, err = svc.Login(context.Background(), service.LoginUserParams{
		Email:         "carol@example.com",
		PlainPassword: "wrong",
	})
	if !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for wrong password, got %v", err)
	}
}

func TestUserService_Login_UnknownEmail(t *testing.T) {
	svc, _, _, _ := newUserSvc(t)

	_, err := svc.Login(context.Background(), service.LoginUserParams{
		Email:         "nobody@example.com",
		PlainPassword: "x",
	})
	if !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for unknown email, got %v", err)
	}
}

// --- GetByID ---

func TestUserService_GetByID_OK(t *testing.T) {
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "x@x.com", Name: "X"})

	dto, err := svc.GetByID(context.Background(), "u_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Email != "x@x.com" {
		t.Errorf("email = %q", dto.Email)
	}
}

func TestUserService_GetByID_NotFound(t *testing.T) {
	svc, _, _, _ := newUserSvc(t)
	_, err := svc.GetByID(context.Background(), "nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- GetProfile ---

func TestUserService_GetProfile_OK(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "alice@example.com", Name: "Alice"})

	dto, err := svc.GetProfile(context.Background(), "u_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Email != "alice@example.com" {
		t.Errorf("Email: got %q, want alice@example.com", dto.Email)
	}
}

func TestUserService_GetProfile_NotFound(t *testing.T) {
	t.Parallel()
	svc, _, _, _ := newUserSvc(t)
	_, err := svc.GetProfile(context.Background(), "u_nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- GetProfileByEmail ---

func TestUserService_GetProfileByEmail_OK(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "bob@example.com", Name: "Bob"})

	dto, err := svc.GetProfileByEmail(context.Background(), "bob@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.ID != "u_1" {
		t.Errorf("ID: got %q, want u_1", dto.ID)
	}
}

func TestUserService_GetProfileByEmail_NotFound(t *testing.T) {
	t.Parallel()
	svc, _, _, _ := newUserSvc(t)
	_, err := svc.GetProfileByEmail(context.Background(), "nobody@example.com")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- UpdateProfile ---

func TestUserService_UpdateProfile_OK(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "carol@example.com", Name: "Carol"})

	dto, err := svc.UpdateProfile(context.Background(), "u_1", "Caz")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.DisplayName != "Caz" {
		t.Errorf("DisplayName: got %q, want Caz", dto.DisplayName)
	}
}

// --- ResetPassword ---

func TestUserService_ResetPassword_AddsPasswordMethod(t *testing.T) {
	t.Parallel()
	svc, d, st, _ := newUserSvc(t)
	// User with no auth methods
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "x@x.com", Name: "X", AuthMethods: "[]"})

	err := svc.ResetPassword(context.Background(), "u_1", hashPassword(t, "newpass"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	u, _ := st.User.GetByID(context.Background(), "u_1")
	if u.AuthMethods != `["password"]` {
		t.Errorf("AuthMethods: got %q, want [\"password\"]", u.AuthMethods)
	}
}

func TestUserService_ResetPassword_AlreadyHasPasswordMethod(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "x@x.com", Name: "X", AuthMethods: `["password"]`})

	err := svc.ResetPassword(context.Background(), "u_1", hashPassword(t, "newpass"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- ChangePassword ---

func TestUserService_ChangePassword_OK(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	plain := "oldpass"
	fx.User(t, d, fx.UserOpts{
		ID:           "u_1",
		Email:        "x@x.com",
		Name:         "X",
		AuthMethods:  `["password"]`,
		PasswordHash: hashPassword(t, plain),
	})

	err := svc.ChangePassword(context.Background(), "u_1", plain, hashPassword(t, "newpass"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUserService_ChangePassword_WrongCurrentPassword(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{
		ID:           "u_1",
		Email:        "x@x.com",
		Name:         "X",
		AuthMethods:  `["password"]`,
		PasswordHash: hashPassword(t, "correct"),
	})

	err := svc.ChangePassword(context.Background(), "u_1", "wrong", hashPassword(t, "new"))
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for wrong password, got %v", err)
	}
}

// --- RequestEmailChange ---

func TestUserService_RequestEmailChange_OK(t *testing.T) {
	t.Parallel()
	svc, d, st, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "old@example.com", Name: "X"})

	err := svc.RequestEmailChange(context.Background(), "u_1", "new@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	u, _ := st.User.GetByID(context.Background(), "u_1")
	if u.PendingEmail == nil || *u.PendingEmail != "new@example.com" {
		t.Error("expected PendingEmail to be set")
	}
}

func TestUserService_RequestEmailChange_SameEmail(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "same@example.com", Name: "X"})

	err := svc.RequestEmailChange(context.Background(), "u_1", "same@example.com")
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for same email, got %v", err)
	}
}

func TestUserService_RequestEmailChange_EmailTaken(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "alice@example.com", Name: "Alice"})
	fx.User(t, d, fx.UserOpts{ID: "u_2", Email: "bob@example.com", Name: "Bob"})

	err := svc.RequestEmailChange(context.Background(), "u_1", "bob@example.com")
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("expected ErrConflict for taken email, got %v", err)
	}
}

// --- CancelEmailChange ---

func TestUserService_CancelEmailChange_OK(t *testing.T) {
	t.Parallel()
	svc, d, st, _ := newUserSvc(t)
	pending := "new@example.com"
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "old@example.com", Name: "X", PendingEmail: &pending})

	err := svc.CancelEmailChange(context.Background(), "u_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	u, _ := st.User.GetByID(context.Background(), "u_1")
	if u.PendingEmail != nil {
		t.Errorf("expected PendingEmail to be nil after cancel, got %q", *u.PendingEmail)
	}
}

// --- ConfirmEmailChange ---

func TestUserService_ConfirmEmailChange_OK(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	pending := "new@example.com"
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "old@example.com", Name: "X", PendingEmail: &pending})

	dto, err := svc.ConfirmEmailChange(context.Background(), "u_1", "new@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Email != "new@example.com" {
		t.Errorf("Email: got %q, want new@example.com", dto.Email)
	}
}

func TestUserService_ConfirmEmailChange_StalePendingEmail(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	pending := "actual@example.com"
	fx.User(t, d, fx.UserOpts{ID: "u_1", Email: "old@example.com", Name: "X", PendingEmail: &pending})

	_, err := svc.ConfirmEmailChange(context.Background(), "u_1", "wrong@example.com")
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for stale token, got %v", err)
	}
}

// --- CreateWorkspace ---

// --- UpdateAvatarKey / ClearAvatar ---

func seedUserForAvatar(t *testing.T, d *db.DB) string {
	t.Helper()
	u := fx.User(t, d, fx.UserOpts{ID: "u_avatar_1", Email: "avatar@example.com", Name: "Avatar User"})
	ws := fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_avatar_1", Name: "WS"})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: ws.ID, UserID: u.ID, Role: "owner"})
	return u.ID
}

func TestUserService_UpdateAvatarKey(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	uid := seedUserForAvatar(t, d)

	dto, err := svc.UpdateAvatarKey(context.Background(), uid, "storage/avatar.png")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.AvatarStorageKey == nil || *dto.AvatarStorageKey != "storage/avatar.png" {
		t.Errorf("AvatarStorageKey: got %v, want %q", dto.AvatarStorageKey, "storage/avatar.png")
	}
}

func TestUserService_ClearAvatar(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	uid := seedUserForAvatar(t, d)

	if _, err := svc.UpdateAvatarKey(context.Background(), uid, "storage/avatar.png"); err != nil {
		t.Fatalf("setup UpdateAvatarKey: %v", err)
	}

	dto, err := svc.ClearAvatar(context.Background(), uid)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.AvatarStorageKey != nil {
		t.Errorf("AvatarStorageKey should be nil after ClearAvatar, got %v", dto.AvatarStorageKey)
	}
}

// --- DeleteAccount ---

// seedUserForDelete adds a user with password "secret" as a member of an
// existing workspace.
func seedUserForDelete(t *testing.T, d *db.DB, userID, wsID, role string) {
	t.Helper()
	fx.User(t, d, fx.UserOpts{
		ID:           userID,
		Email:        userID + "@example.com",
		PasswordHash: hashPassword(t, "secret"),
		AuthMethods:  `["password"]`,
		Name:         userID,
	})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: wsID, UserID: userID, Role: role})
}

func TestUserService_DeleteAccount_SoleOwner(t *testing.T) {
	t.Parallel()
	svc, d, _, _ := newUserSvc(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_sole"})
	seedUserForDelete(t, d, "u_sole", "ws_sole", "owner")

	err := svc.DeleteAccount(context.Background(), "u_sole", "secret", false)
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for sole owner, got %v", err)
	}
}

func TestUserService_DeleteAccount_WithSecondOwner(t *testing.T) {
	t.Parallel()
	svc, d, st, _ := newUserSvc(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_multi"})
	seedUserForDelete(t, d, "u_del", "ws_multi", "owner")
	seedUserForDelete(t, d, "u_other", "ws_multi", "owner")

	err := svc.DeleteAccount(context.Background(), "u_del", "secret", false)
	if err != nil {
		t.Fatalf("unexpected error when second owner exists: %v", err)
	}

	// Soft delete: the user is hidden from lookups and leaves the workspace;
	// the other owner is untouched.
	if _, getErr := st.User.GetByID(context.Background(), "u_del"); !errors.Is(getErr, apperr.ErrNotFound) {
		t.Errorf("GetByID after soft delete: got %v, want ErrNotFound", getErr)
	}
	if _, memErr := st.Workspace.GetMember(context.Background(), "ws_multi", "u_del"); memErr == nil {
		t.Error("deleted user is still a workspace member")
	}
	if _, memErr := st.Workspace.GetMember(context.Background(), "ws_multi", "u_other"); memErr != nil {
		t.Errorf("other owner lost membership: %v", memErr)
	}
}

func TestUserService_DeleteAccount_HardDelete(t *testing.T) {
	t.Parallel()
	svc, d, st, _ := newUserSvc(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_multi"})
	seedUserForDelete(t, d, "u_del", "ws_multi", "owner")
	seedUserForDelete(t, d, "u_other", "ws_multi", "owner")

	if err := svc.DeleteAccount(context.Background(), "u_del", "secret", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := st.User.GetByID(context.Background(), "u_del"); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("GetByID after hard delete: got %v, want ErrNotFound", err)
	}
	if _, err := st.Workspace.GetMember(context.Background(), "ws_multi", "u_del"); err == nil {
		t.Error("deleted user is still a workspace member")
	}
}

func TestUserService_CreateWorkspace_OK(t *testing.T) {
	t.Parallel()
	svc, d, st, _ := newUserSvc(t)
	fx.User(t, d, fx.UserOpts{ID: "u_1"})

	dto, err := svc.CreateWorkspace(context.Background(), "u_1", "My New Workspace")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Name != "My New Workspace" {
		t.Errorf("Name: got %q, want My New Workspace", dto.Name)
	}
	// member should exist in the repo
	m, err := st.Workspace.GetMember(context.Background(), dto.ID, "u_1")
	if err != nil {
		t.Fatalf("expected member to be created: %v", err)
	}
	if m.Role != "owner" {
		t.Errorf("Role: got %q, want owner", m.Role)
	}
}
