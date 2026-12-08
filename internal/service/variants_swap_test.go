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
	"damask/server/internal/repository"
	"damask/server/internal/repository/memory"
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
	variant repository.Variant,
	actions *swapActionsStub,
) (VariantService, *variantAuditSpy) {
	t.Helper()
	currentVersionID := "ver_cur"
	assetRepo := memory.NewAssetRepo()
	assetRepo.Seed(repository.Asset{
		ID:               "ast_1",
		WorkspaceID:      "ws_1",
		OriginalFilename: "source.jpg",
		CurrentVersionID: &currentVersionID,
	})
	varRepo := memory.NewRealVariantRepo()
	variant.ID = "var_1"
	variant.WorkspaceID = "ws_1"
	varRepo.Seed(variant)

	spy := &variantAuditSpy{}
	svc := NewVariantServiceWithDeps(varRepo, assetRepo, nil, spy, VariantServiceDeps{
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
	svc, spy := newSwapService(t, repository.Variant{
		AssetVersionID:       "ver_cur",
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
	if got.AssetID != "ast_1" || !strings.HasPrefix(got.StorageKey, "ws_1/ast_1/swapped/") || got.StorageKey == "variants/derived.jpg" || got.Size != 42 {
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
		variant     repository.Variant
		currentHash string
	}{
		{
			name:        "variant from a previous version",
			variant:     repository.Variant{AssetVersionID: "ver_old", StorageKey: "variants/a.jpg"},
			currentHash: "different-hash",
		},
		{
			name:        "variant output not ready",
			variant:     repository.Variant{AssetVersionID: "ver_cur", StorageKey: ""},
			currentHash: "different-hash",
		},
		{
			name:        "identical to current file",
			variant:     repository.Variant{AssetVersionID: "ver_cur", StorageKey: "variants/same.jpg"},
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
