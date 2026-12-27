package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"damask/server/internal/apperr"
	"damask/server/internal/audit"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

// newShareRepo returns the production share repository over a fresh database
// holding the workspaces ws_1, ws_A and ws_B and the user user_1 that the share
// tests refer to by ID.
func newShareRepo(t *testing.T) *reposqlc.ShareRepo {
	t.Helper()
	_, repo := newShareEnv(t)
	return repo
}

func newShareEnv(t *testing.T) (*db.DB, *reposqlc.ShareRepo) {
	t.Helper()
	d, st := stores.New(t)
	for _, id := range []string{"ws_1", "ws_A", "ws_B"} {
		fx.Workspace(t, d, fx.WorkspaceOpts{ID: id})
	}
	// shares.created_by references users(id).
	fx.User(t, d, fx.UserOpts{ID: "user_1"})
	return d, st.Share
}

func newShareSvc(t *testing.T) service.ShareService {
	t.Helper()
	repo := newShareRepo(t)
	return service.NewShareService(repo, audit.NopWriter{}, service.WithShareBcryptCost(bcrypt.MinCost))
}

func newShareSvcSpy(t *testing.T) (service.ShareService, *spyWriter) {
	t.Helper()
	spy := newSpy()
	repo := newShareRepo(t)
	return service.NewShareService(repo, spy, service.WithShareBcryptCost(bcrypt.MinCost)), spy
}

func baseShareParams() service.CreateShareParams {
	return service.CreateShareParams{
		CreatedBy:  "user_1",
		Label:      "My Share",
		TargetType: "asset",
		TargetID:   "ast_1",
	}
}

// --- Create ---

func TestShareService_Create_OK(t *testing.T) {
	svc := newShareSvc(t)
	dto, err := svc.Create(context.Background(), "ws_1", baseShareParams())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.TargetType != "asset" || dto.WorkspaceID != "ws_1" {
		t.Errorf("unexpected dto: %+v", dto)
	}
	if dto.ID == "" {
		t.Error("expected non-empty ID")
	}
	if dto.PasswordHash != nil {
		t.Error("expected no password hash when no password given")
	}
}

func TestShareService_Create_InvalidTargetType(t *testing.T) {
	svc := newShareSvc(t)
	p := baseShareParams()
	p.TargetType = "invalid"
	_, err := svc.Create(context.Background(), "ws_1", p)
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestShareService_Create_WithPassword(t *testing.T) {
	svc := newShareSvc(t)
	p := baseShareParams()
	pass := "secret123"
	p.Password = &pass
	dto, err := svc.Create(context.Background(), "ws_1", p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.PasswordHash == nil {
		t.Fatal("expected password hash to be set")
	}
	if cmpErr := bcrypt.CompareHashAndPassword([]byte(*dto.PasswordHash), []byte(pass)); cmpErr != nil {
		t.Errorf("password hash does not match: %v", cmpErr)
	}
}

func TestShareService_Create_WithExpiry(t *testing.T) {
	svc := newShareSvc(t)
	p := baseShareParams()
	days := 7
	p.ExpiresInDays = &days
	dto, err := svc.Create(context.Background(), "ws_1", p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.ExpiresAt == nil {
		t.Error("expected ExpiresAt to be set")
	}
}

// --- List ---

func TestShareService_List_WorkspaceIsolation(t *testing.T) {
	svc := newShareSvc(t)
	svc.Create(context.Background(), "ws_A", baseShareParams())
	svc.Create(context.Background(), "ws_B", baseShareParams())

	shares, err := svc.List(context.Background(), "ws_A")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(shares) != 1 {
		t.Errorf("expected 1 share for ws_A, got %d", len(shares))
	}
	if shares[0].WorkspaceID != "ws_A" {
		t.Errorf("WorkspaceID: got %q, want ws_A", shares[0].WorkspaceID)
	}
}

// --- Get ---

func TestShareService_Get_WrongWorkspace(t *testing.T) {
	svc := newShareSvc(t)
	dto, err := svc.Create(context.Background(), "ws_A", baseShareParams())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = svc.Get(context.Background(), "ws_B", dto.ID)
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong workspace, got %v", err)
	}
}

func TestShareService_Get_NotFound(t *testing.T) {
	svc := newShareSvc(t)
	_, err := svc.Get(context.Background(), "ws_1", "nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- Update ---

func TestShareService_Update_Label(t *testing.T) {
	svc := newShareSvc(t)
	dto, _ := svc.Create(context.Background(), "ws_1", baseShareParams())
	newLabel := "Updated Label"
	updated, err := svc.Update(context.Background(), "ws_1", dto.ID, service.UpdateShareParams{Label: &newLabel})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Label != "Updated Label" {
		t.Errorf("Label: got %q, want %q", updated.Label, "Updated Label")
	}
}

func TestShareService_Update_ClearPassword(t *testing.T) {
	svc := newShareSvc(t)
	p := baseShareParams()
	pass := "secret"
	p.Password = &pass
	dto, _ := svc.Create(context.Background(), "ws_1", p)
	updated, err := svc.Update(context.Background(), "ws_1", dto.ID, service.UpdateShareParams{ClearPassword: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.PasswordHash != nil {
		t.Error("expected password hash to be cleared")
	}
}

func TestShareService_Update_NotFound(t *testing.T) {
	svc := newShareSvc(t)
	newLabel := "x"
	_, err := svc.Update(context.Background(), "ws_1", "nope", service.UpdateShareParams{Label: &newLabel})
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- Revoke ---

func TestShareService_Revoke_OK(t *testing.T) {
	svc := newShareSvc(t)
	dto, _ := svc.Create(context.Background(), "ws_1", baseShareParams())
	if err := svc.Revoke(context.Background(), "ws_1", dto.ID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	revoked, err := svc.Get(context.Background(), "ws_1", dto.ID)
	if err != nil {
		t.Fatalf("unexpected error after revoke: %v", err)
	}
	if revoked.RevokedAt == nil {
		t.Error("expected RevokedAt to be set after revoke")
	}
}

func TestShareService_Revoke_NotFound(t *testing.T) {
	svc := newShareSvc(t)
	err := svc.Revoke(context.Background(), "ws_1", "nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- Audit events ---

func TestShareService_Create_EmitsAuditEvent(t *testing.T) {
	svc, spy := newShareSvcSpy(t)
	if _, err := svc.Create(context.Background(), "ws_1", baseShareParams()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastAsset()
	if e.EventType != audit.EventAssetShared {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventAssetShared)
	}
	if e.WorkspaceID != "ws_1" {
		t.Errorf("WorkspaceID: got %q, want %q", e.WorkspaceID, "ws_1")
	}
}

func TestShareService_Create_NoAuditForNonAssetTarget(t *testing.T) {
	svc, spy := newShareSvcSpy(t)
	p := baseShareParams()
	p.TargetType = "collection"
	if _, err := svc.Create(context.Background(), "ws_1", p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spy.assetCount() != 0 {
		t.Errorf("expected no asset audit event for non-asset share, got %d", spy.assetCount())
	}
}

func TestShareService_Revoke_EmitsAuditEvent(t *testing.T) {
	svc, spy := newShareSvcSpy(t)
	dto, _ := svc.Create(context.Background(), "ws_1", baseShareParams())
	spy.asset = nil // reset after create
	if err := svc.Revoke(context.Background(), "ws_1", dto.ID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastAsset()
	if e.EventType != audit.EventAssetShareRevoked {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventAssetShareRevoked)
	}
}

// ListCommentsByShare and ListCommentsByShareAndAsset were stubbed to nil, nil
// in the in-memory fake.
func TestShareRepository_ListComments(t *testing.T) {
	ctx := context.Background()
	d, repo := newShareEnv(t)
	for _, id := range []string{"ast_1", "ast_2"} {
		fx.Asset(t, d, fx.AssetOpts{ID: id, WorkspaceID: "ws_1"})
	}
	for _, id := range []string{"shr_1", "shr_2"} {
		if _, err := d.WQ.CreateShare(ctx, dbgen.CreateShareParams{
			ID: id, WorkspaceID: "ws_1", CreatedBy: "user_1", Label: id, TargetType: "collection",
			TargetID: "col_1", AllowComments: 1,
		}); err != nil {
			t.Fatalf("create share %s: %v", id, err)
		}
	}
	for _, c := range []dbgen.CreateCommentParams{
		{ID: "c1", ShareID: "shr_1", AssetID: "ast_1", AuthorName: "Ann", Body: "one"},
		{ID: "c2", ShareID: "shr_1", AssetID: "ast_2", AuthorName: "Bob", Body: "two"},
		{ID: "c3", ShareID: "shr_2", AssetID: "ast_1", AuthorName: "Cy", Body: "three"},
	} {
		if _, err := d.WQ.CreateComment(ctx, c); err != nil {
			t.Fatalf("create comment %s: %v", c.ID, err)
		}
	}

	// Sorted: the comments are created within the same second, and created_at
	// has one-second resolution, so the order between them is not defined.
	ids := func(cs []repository.ShareComment) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.ID
		}
		slices.Sort(out)
		return out
	}
	byShare, err := repo.ListCommentsByShare(ctx, "shr_1")
	if err != nil {
		t.Fatalf("ListCommentsByShare: %v", err)
	}
	if got := ids(byShare); len(got) != 2 || got[0] != "c1" || got[1] != "c2" {
		t.Errorf("ListCommentsByShare(shr_1) = %v, want [c1 c2]", got)
	}
	byShareAsset, err := repo.ListCommentsByShareAndAsset(ctx, "shr_1", "ast_1")
	if err != nil {
		t.Fatalf("ListCommentsByShareAndAsset: %v", err)
	}
	if got := ids(byShareAsset); len(got) != 1 || got[0] != "c1" {
		t.Errorf("ListCommentsByShareAndAsset(shr_1, ast_1) = %v, want [c1]", got)
	}
	if none, noneErr := repo.ListCommentsByShare(ctx, "shr_none"); noneErr != nil || len(none) != 0 {
		t.Errorf("ListCommentsByShare(unknown) = %v, err=%v, want empty", none, noneErr)
	}
}
