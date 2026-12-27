package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

// --- stubs ---

type spyCommentMailer struct {
	to string
}

func (m *spyCommentMailer) SendCommentPosted(_ context.Context, _, _, ownerEmail, _, _, _ string) error {
	m.to = ownerEmail
	return nil
}

// publicEnv is a SharePublicService over the production repositories on a
// fresh SQLite database that holds workspace ws_1, its owner user usr_owner
// (owner@example.com) and the asset ast_1 (photo.jpg).
type publicEnv struct {
	shares *reposqlc.ShareRepo
	mailer *spyCommentMailer
}

func newPublicSvc(t *testing.T) (service.SharePublicService, *publicEnv) {
	t.Helper()
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.User(t, d, fx.UserOpts{ID: "usr_owner", Email: "owner@example.com"})
	fx.Asset(t, d, fx.AssetOpts{ID: "ast_1", WorkspaceID: "ws_1", OriginalFilename: "photo.jpg"})

	mailer := &spyCommentMailer{}
	svc := service.NewSharePublicService(st.Share, st.User, st.Variant, mailer)
	return svc, &publicEnv{shares: st.Share, mailer: mailer}
}

// seedShare creates a share (default ID sh_1, workspace ws_1, owner usr_owner),
// revoking it when sh.RevokedAt is set.
func (e *publicEnv) seedShare(t *testing.T, sh repository.Share) {
	t.Helper()
	if sh.ID == "" {
		sh.ID = "sh_1"
	}
	if sh.WorkspaceID == "" {
		sh.WorkspaceID = "ws_1"
	}
	if sh.CreatedBy == "" {
		sh.CreatedBy = "usr_owner"
	}
	if sh.TargetType == "" {
		sh.TargetType, sh.TargetID = "asset", "ast_1"
	}
	if _, err := e.shares.Create(t.Context(), sh); err != nil {
		t.Fatalf("seed share: %v", err)
	}
	if sh.RevokedAt != nil {
		if err := e.shares.Revoke(t.Context(), sh.WorkspaceID, sh.ID); err != nil {
			t.Fatalf("revoke share: %v", err)
		}
	}
}

func TestIsShareExpiredDomain(t *testing.T) {
	t.Parallel()

	// nil ExpiresAt — never expires
	if service.IsShareExpiredDomain(repository.Share{}) {
		t.Error("nil ExpiresAt should not be expired")
	}

	// future RFC3339
	future := time.Now().Add(24 * time.Hour).UTC().Format("2006-01-02T15:04:05Z")
	if service.IsShareExpiredDomain(repository.Share{ExpiresAt: &future}) {
		t.Error("future date should not be expired")
	}

	// past RFC3339
	past := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02T15:04:05Z")
	if !service.IsShareExpiredDomain(repository.Share{ExpiresAt: &past}) {
		t.Error("past RFC3339 date should be expired")
	}

	// past space-delimited format
	pastSpace := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
	if !service.IsShareExpiredDomain(repository.Share{ExpiresAt: &pastSpace}) {
		t.Error("past space-delimited date should be expired")
	}

	// malformed date
	bad := "not-a-date"
	if service.IsShareExpiredDomain(repository.Share{ExpiresAt: &bad}) {
		t.Error("malformed date should not be expired")
	}
}

func TestToPublicAssetDTO(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	w := int64(1920)
	h := int64(1080)
	thumb := "thumb/key"
	meta := `{"foo":"bar"}`
	proj := "proj_1"
	folder := "folder_1"

	in := repository.PublicAsset{
		ID:               "ast_1",
		WorkspaceID:      "ws_1",
		ProjectID:        &proj,
		FolderID:         &folder,
		OriginalFilename: "photo.jpg",
		StorageKey:       "files/photo.jpg",
		MimeType:         "image/jpeg",
		Size:             1024,
		Width:            &w,
		Height:           &h,
		ThumbnailKey:     &thumb,
		Metadata:         &meta,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	got := service.ToPublicAssetDTO(in)
	if got.ID != in.ID || got.WorkspaceID != in.WorkspaceID || got.ProjectID != in.ProjectID {
		t.Errorf("ID/WorkspaceID/ProjectID mismatch: %+v", got)
	}
	if got.FolderID != in.FolderID || got.OriginalFilename != in.OriginalFilename {
		t.Errorf("FolderID/OriginalFilename mismatch: %+v", got)
	}
	if got.StorageKey != in.StorageKey || got.MimeType != in.MimeType || got.Size != in.Size {
		t.Errorf("StorageKey/MimeType/Size mismatch: %+v", got)
	}
	if got.Width != in.Width || got.Height != in.Height || got.ThumbnailKey != in.ThumbnailKey {
		t.Errorf("Width/Height/ThumbnailKey mismatch: %+v", got)
	}
	if got.Metadata != in.Metadata {
		t.Errorf("Metadata mismatch: %+v", got)
	}
}

func TestToCommentDTO(t *testing.T) {
	t.Parallel()

	email := "user@example.com"
	in := repository.ShareComment{
		ID:          "cmt_1",
		ShareID:     "share_1",
		AssetID:     "ast_1",
		AuthorName:  "Alice",
		AuthorEmail: &email,
		Body:        "Nice photo!",
		CreatedAt:   "2024-01-01T00:00:00Z",
	}

	got := service.ToCommentDTO(in)
	if got.ID != in.ID || got.ShareID != in.ShareID || got.AssetID != in.AssetID {
		t.Errorf("ID/ShareID/AssetID mismatch: %+v", got)
	}
	if got.AuthorName != in.AuthorName || got.AuthorEmail != in.AuthorEmail {
		t.Errorf("AuthorName/AuthorEmail mismatch: %+v", got)
	}
	if got.Body != in.Body || got.CreatedAt != in.CreatedAt {
		t.Errorf("Body/CreatedAt mismatch: %+v", got)
	}
}

// --- SharePublicService integration tests ---

func TestSharePublicSvc_GetActive_OK(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	dto, err := svc.GetActive(context.Background(), "sh_1")
	if err != nil {
		t.Fatalf("GetActive: %v", err)
	}
	if dto.ID != "sh_1" {
		t.Errorf("expected ID sh_1, got %q", dto.ID)
	}
}

func TestSharePublicSvc_GetActive_Revoked(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	env.seedShare(t, repository.Share{RevokedAt: &now})

	_, err := svc.GetActive(context.Background(), "sh_1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for revoked share, got %v", err)
	}
}

func TestSharePublicSvc_GetActive_Expired(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	past := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02T15:04:05Z")
	env.seedShare(t, repository.Share{ExpiresAt: &past})

	_, err := svc.GetActive(context.Background(), "sh_1")
	if !errors.Is(err, service.ErrGone) {
		t.Fatalf("expected ErrGone for expired share, got %v", err)
	}
}

func TestSharePublicSvc_GetActive_NotFound(t *testing.T) {
	t.Parallel()
	svc, _ := newPublicSvc(t)

	_, err := svc.GetActive(context.Background(), "sh_unknown")
	if err == nil {
		t.Fatal("expected error for unknown share")
	}
}

func TestSharePublicSvc_IncrementViewCount(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	if err := svc.IncrementViewCount(context.Background(), "sh_1"); err != nil {
		t.Fatalf("IncrementViewCount: %v", err)
	}
	sh, err := env.shares.GetPublic(context.Background(), "sh_1")
	if err != nil {
		t.Fatalf("GetPublic: %v", err)
	}
	if sh.ViewCount != 1 {
		t.Errorf("ViewCount = %d, want 1", sh.ViewCount)
	}
}

func TestSharePublicSvc_GetOwnerShare_OK(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	dto, err := svc.GetOwnerShare(context.Background(), "ws_1", "sh_1")
	if err != nil {
		t.Fatalf("GetOwnerShare: %v", err)
	}
	if dto.ID != "sh_1" || dto.WorkspaceID != "ws_1" {
		t.Errorf("unexpected dto: %+v", dto)
	}
}

func TestSharePublicSvc_GetOwnerShare_WrongWorkspace(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	_, err := svc.GetOwnerShare(context.Background(), "ws_other", "sh_1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong workspace, got %v", err)
	}
}

func TestSharePublicSvc_CreateComment_OK(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	dto, err := svc.CreateComment(context.Background(), service.CreateShareCommentParams{
		ShareID:    "sh_1",
		AssetID:    "ast_1",
		AuthorName: "Bob",
		Body:       "Great photo!",
	})
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	if dto.ID == "" {
		t.Error("expected non-empty comment ID")
	}
	if dto.AuthorName != "Bob" || dto.Body != "Great photo!" {
		t.Errorf("unexpected dto: %+v", dto)
	}
	if env.mailer.to != "owner@example.com" {
		t.Errorf("notification sent to %q, want owner@example.com", env.mailer.to)
	}
}

func TestSharePublicSvc_CreateComment_UnknownAsset(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	_, err := svc.CreateComment(context.Background(), service.CreateShareCommentParams{
		ShareID: "sh_1", AssetID: "ast_missing", AuthorName: "Bob", Body: "hi",
	})
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown asset, got %v", err)
	}
	if env.mailer.to != "" {
		t.Errorf("no notification expected, sent to %q", env.mailer.to)
	}
}

func TestSharePublicSvc_ListCommentsByShare(t *testing.T) {
	t.Parallel()
	svc, env := newPublicSvc(t)
	env.seedShare(t, repository.Share{})

	empty, err := svc.ListCommentsByShare(context.Background(), "sh_1")
	if err != nil {
		t.Fatalf("ListCommentsByShare: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected no comments yet, got %d", len(empty))
	}

	if _, err = svc.CreateComment(context.Background(), service.CreateShareCommentParams{
		ShareID: "sh_1", AssetID: "ast_1", AuthorName: "Bob", Body: "Nice",
	}); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	comments, err := svc.ListCommentsByShare(context.Background(), "sh_1")
	if err != nil {
		t.Fatalf("ListCommentsByShare: %v", err)
	}
	if len(comments) != 1 || comments[0].Body != "Nice" {
		t.Fatalf("unexpected comments: %+v", comments)
	}
}
