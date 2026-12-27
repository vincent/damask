package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"damask/server/internal/apperr"
	"damask/server/internal/audit"
	"damask/server/internal/auth"
	"damask/server/internal/queue"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb"
	"damask/server/internal/testdb/fx"
)

type swapActionsStub struct {
	promoteActionsStub

	currentHash string
	swapped     []swapVariantDBParams
}

func (s *swapActionsStub) GetVersion(context.Context, string) (variantSourceVersion, error) {
	return variantSourceVersion{StorageKey: "orig/source.jpg", ContentHash: s.currentHash}, nil
}

func (s *swapActionsStub) SwapAsVersion(_ context.Context, p swapVariantDBParams) error {
	s.swapped = append(s.swapped, p)
	return nil
}

var variantBytesHash = func() string {
	sum := sha256.Sum256([]byte("variant-bytes"))
	return hex.EncodeToString(sum[:])
}()

func newSwapService(
	t *testing.T,
	variant fx.VariantOpts,
	actions *swapActionsStub,
) (VariantService, *variantAuditSpy) {
	t.Helper()
	d := testdb.New(t)
	ws := fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.Asset(t, d, fx.AssetOpts{ID: "ast_1", WorkspaceID: ws.ID, OriginalFilename: "source.jpg"})
	fx.Version(t, d, fx.VersionOpts{ID: "ver_cur", AssetID: "ast_1", WorkspaceID: ws.ID, VersionNum: 2})
	fx.Version(t, d, fx.VersionOpts{
		ID: "ver_old", AssetID: "ast_1", WorkspaceID: ws.ID, VersionNum: 1, NotCurrent: true,
	})
	variant.ID = "var_1"
	variant.WorkspaceID = ws.ID
	fx.Variant(t, d, variant)

	spy := &variantAuditSpy{}
	svc := NewVariantServiceWithDeps(reposqlc.NewVariantRepo(d), reposqlc.NewAssetRepo(d), nil, spy, VariantServiceDeps{
		Actions: actions,
		Queue:   promoteQueueStub{},
		Storage: promoteStorageStub{content: []byte("variant-bytes")},
	})
	return svc, spy
}

func swapCtx() context.Context {
	userID := "usr_1"
	return auth.WithActor(context.Background(), auth.Actor{Type: audit.ActorTypeUser, UserID: &userID})
}

func TestVariantService_SwapAsVersion_Success(t *testing.T) {
	thumbKey := "variants/thumb.jpg"
	actions := &swapActionsStub{currentHash: "different-hash"}
	svc, spy := newSwapService(t, fx.VariantOpts{
		VersionID:            "ver_cur",
		Type:                 queue.JobTypeImageResize,
		StorageKey:           "variants/derived.jpg",
		Size:                 ptrInt64(42),
		ThumbnailKey:         &thumbKey,
		ThumbnailContentType: "image/jpeg",
	}, actions)

	err := svc.SwapAsVersion(swapCtx(), SwapVariantParams{WorkspaceID: "ws_1", AssetID: "ast_1", VariantID: "var_1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(actions.swapped) != 1 {
		t.Fatalf("expected 1 swap, got %d", len(actions.swapped))
	}
	got := actions.swapped[0]
	if got.AssetID != "ast_1" || got.Size != 42 || !strings.HasPrefix(got.StorageKey, "ws_1/ast_1/swapped/") {
		t.Fatalf("unexpected swap params: %+v", got)
	}
	if got.ThumbnailKey == nil || *got.ThumbnailKey == thumbKey {
		t.Fatalf("expected a copied thumbnail key, got %v", got.ThumbnailKey)
	}
	if got.ContentHash != variantBytesHash || got.NewVersionID == "" {
		t.Fatalf("expected content hash and version id, got %+v", got)
	}
	if len(spy.asset) != 1 || spy.asset[0].EventType != audit.EventAssetVariantSwapped {
		t.Fatalf("expected one asset_variant_swapped event, got %+v", spy.asset)
	}
}

func TestVariantService_SwapAsVersion_Rejections(t *testing.T) {
	tests := []struct {
		name        string
		variant     fx.VariantOpts
		currentHash string
	}{
		{
			name:        "variant from a previous version",
			variant:     fx.VariantOpts{VersionID: "ver_old", StorageKey: "variants/a.jpg"},
			currentHash: "different-hash",
		},
		{
			name:        "variant output not ready",
			variant:     fx.VariantOpts{VersionID: "ver_cur", Status: "pending"},
			currentHash: "different-hash",
		},
		{
			name:        "identical to current file",
			variant:     fx.VariantOpts{VersionID: "ver_cur", StorageKey: "variants/same.jpg"},
			currentHash: variantBytesHash,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actions := &swapActionsStub{currentHash: tc.currentHash}
			svc, spy := newSwapService(t, tc.variant, actions)

			err := svc.SwapAsVersion(
				swapCtx(),
				SwapVariantParams{WorkspaceID: "ws_1", AssetID: "ast_1", VariantID: "var_1"},
			)
			if !errors.Is(err, apperr.ErrConflict) {
				t.Fatalf("expected ErrConflict, got %v", err)
			}
			if len(actions.swapped) != 0 || len(spy.asset) != 0 {
				t.Fatalf("expected no swap or audit, got %d swaps, %d events", len(actions.swapped), len(spy.asset))
			}
		})
	}
}
