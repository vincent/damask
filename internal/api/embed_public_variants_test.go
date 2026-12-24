//go:build integration

package api_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"damask/server/internal/apperr"
	"damask/server/internal/service"
	"damask/server/internal/testutil"
)

func TestPublicEmbedVariant(t *testing.T) {
	const (
		variantKey = "image_resize-1a2b3c4d"
		token      = "AbCdEfGhIjKlMnOp" // real tokens are 16 chars; the slug strip relies on that
	)

	tests := []struct {
		name        string
		path        string
		ifNoneMatch string
		resolveErr  error
		wantStatus  int
		wantBody    string
	}{
		{"streams variant", "/e/" + token + "/variants/" + variantKey, "", nil, http.StatusOK, "webp-bytes"},
		{
			"slug prefix is ignored",
			"/e/photo-" + token + "/variants/" + variantKey,
			"",
			nil,
			http.StatusOK,
			"webp-bytes",
		},
		{"etag match", "/e/" + token + "/variants/" + variantKey, `"hash_web"`, nil, http.StatusNotModified, ""},
		{"unknown key", "/e/" + token + "/variants/other", "", apperr.ErrNotFound, http.StatusNotFound, ""},
		{"revoked", "/e/" + token + "/variants/" + variantKey, "", service.ErrGone, http.StatusGone, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testutil.NewTestEnv(t)
			if err := env.Server.StorageForTest().
				Put(t.Context(), "k/web.webp", bytes.NewReader([]byte("webp-bytes"))); err != nil {
				t.Fatalf("seed storage: %v", err)
			}
			env.EmbedTokens.ResolveVariantFn = func(_ context.Context, tokenID, key string) (*service.ResolvedEmbed, error) {
				if tt.resolveErr != nil {
					return nil, tt.resolveErr
				}
				if tokenID != token || key != variantKey {
					return nil, fmt.Errorf("not found: %w", apperr.ErrNotFound)
				}
				return &service.ResolvedEmbed{
					StorageKey: "k/web.webp", MimeType: "image/webp",
					Filename: "photo-image_resize.webp", ContentHash: "hash_web",
				}, nil
			}

			req := testutil.AuthRequest(http.MethodGet, tt.path, nil, nil)
			if tt.ifNoneMatch != "" {
				req.Header.Set("If-None-Match", tt.ifNoneMatch)
			}
			resp, err := env.App.Test(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			testutil.AssertStatus(t, resp, tt.wantStatus)
			if tt.wantStatus != http.StatusOK {
				return
			}
			if ct := resp.Header.Get("Content-Type"); ct != "image/webp" {
				t.Errorf("Content-Type = %q", ct)
			}
			if cc := resp.Header.Get("Cache-Control"); cc != "public, no-cache" {
				t.Errorf("Cache-Control = %q", cc)
			}
			body, _ := io.ReadAll(resp.Body)
			if string(body) != tt.wantBody {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
		})
	}
}
