//go:build integration

package api_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"damask/server/internal/apperr"
	"damask/server/internal/service"
	"damask/server/internal/testutil"
)

func assertEmbedSecurityHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox") {
		t.Errorf("Content-Security-Policy = %q, want a sandbox", csp)
	}
}

// Every public embed response is sandboxed, and a 304 carries the current
// disposition so caches holding a pre-fix inline response are corrected.
func TestPublicEmbed_SecurityHeadersOnEveryResponse(t *testing.T) {
	const token = "AbCdEfGhIjKlMnOp"
	thumbKey := "thumbs/v1"
	html := &service.ResolvedEmbed{
		StorageKey: "k/page.html", MimeType: "text/html", Filename: "page.html",
		ContentHash: "h_html", ThumbnailKey: &thumbKey, ThumbnailContentType: "image/jpeg",
	}
	noThumb := &service.ResolvedEmbed{
		StorageKey: "k/page.html", MimeType: "text/html", Filename: "page.html", ContentHash: "h_html",
	}

	tests := []struct {
		name            string
		path            string
		ifNoneMatch     string
		file            *service.ResolvedEmbed
		resolveErr      error
		wantStatus      int
		wantDisposition string // prefix; "" = not checked
	}{
		{"file 200", "/e/" + token, "", html, nil, http.StatusOK, "attachment"},
		{"file 304", "/e/" + token, `"h_html"`, html, nil, http.StatusNotModified, "attachment"},
		{"variant 304", "/e/" + token + "/variants/var_1", `"h_html"`, html, nil, http.StatusNotModified, "attachment"},
		{"thumb 200", "/e/" + token + "/thumb", "", html, nil, http.StatusOK, "inline"},
		{"thumb 304", "/e/" + token + "/thumb", `"h_html"`, html, nil, http.StatusNotModified, "inline"},
		{"thumb pending", "/e/" + token + "/thumb", "", noThumb, nil, http.StatusAccepted, ""},
		{"unknown token", "/e/" + token, "", nil, apperr.ErrNotFound, http.StatusNotFound, ""},
		{"revoked token", "/e/" + token, "", nil, service.ErrGone, http.StatusGone, ""},
		{"unknown variant", "/e/" + token + "/variants/nope", "", nil, apperr.ErrNotFound, http.StatusNotFound, ""},
		{"revoked thumb", "/e/" + token + "/thumb", "", nil, service.ErrGone, http.StatusGone, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testutil.NewTestEnv(t)
			for key, body := range map[string]string{"k/page.html": "<script>x</script>", thumbKey: "jpg"} {
				if err := env.Server.StorageForTest().Put(t.Context(), key, bytes.NewReader([]byte(body))); err != nil {
					t.Fatalf("seed storage: %v", err)
				}
			}
			resolve := func() (*service.ResolvedEmbed, error) {
				if tt.resolveErr != nil {
					return nil, tt.resolveErr
				}
				return tt.file, nil
			}
			env.EmbedTokens.ResolveFn = func(context.Context, string) (*service.ResolvedEmbed, error) { return resolve() }
			env.EmbedTokens.ResolveVariantFn = func(context.Context, string, string) (*service.ResolvedEmbed, error) {
				return resolve()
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
			assertEmbedSecurityHeaders(t, resp)
			if tt.wantDisposition != "" {
				if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, tt.wantDisposition) {
					t.Errorf("Content-Disposition = %q, want %s", cd, tt.wantDisposition)
				}
			}
			if tt.wantStatus == http.StatusNotModified {
				if body, _ := io.ReadAll(resp.Body); len(body) != 0 {
					t.Errorf("304 body = %q, want empty", body)
				}
			}
		})
	}
}
