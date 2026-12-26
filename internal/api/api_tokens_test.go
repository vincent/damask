//go:build integration

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"damask/server/internal/api"
	th "damask/server/internal/testhelpers"
)

func createAPIToken(t *testing.T, env *th.TestEnv, owner th.AuthResult, body string) api.CreatedPersonalTokenResponse {
	t.Helper()
	req := th.AuthRequest(http.MethodPost, "/api/v1/api-tokens", strings.NewReader(body), owner.Cookie)
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create token: status %d", resp.StatusCode)
	}
	var out api.CreatedPersonalTokenResponse
	if decErr := json.NewDecoder(resp.Body).Decode(&out); decErr != nil {
		t.Fatalf("decode: %v", decErr)
	}
	return out
}

func doStatus(t *testing.T, env *th.TestEnv, req *http.Request) int {
	t.Helper()
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	return resp.StatusCode
}

func TestAPITokens_AuthAndRoleCap(t *testing.T) {
	env := th.SetupTestApp(t, th.WithBcryptMinCost())
	owner := th.Register(t, env, "Owner", "owner@example.com", "password123")

	viewer := createAPIToken(t, env, owner, `{"name":"WordPress","role":"viewer"}`)
	if !strings.HasPrefix(viewer.Token, "dmk_") {
		t.Fatalf("token %q lacks dmk_ prefix", viewer.Token)
	}
	editor := createAPIToken(t, env, owner, `{"name":"CI","role":"editor"}`)

	tests := []struct {
		name   string
		req    *http.Request
		status int
	}{
		{
			"viewer token can read",
			th.BearerRequest(http.MethodGet, "/api/v1/projects", nil, viewer.Token),
			http.StatusOK,
		},
		{
			"viewer token cannot write",
			th.BearerRequest(
				http.MethodPost,
				"/api/v1/projects",
				strings.NewReader(`{"name":"P","color":"#ff0000"}`),
				viewer.Token,
			),
			http.StatusForbidden,
		},
		{
			"editor token can write",
			th.BearerRequest(
				http.MethodPost,
				"/api/v1/projects",
				strings.NewReader(`{"name":"P","color":"#ff0000"}`),
				editor.Token,
			),
			http.StatusCreated,
		},
		{
			"editor token cannot do owner-only",
			th.BearerRequest(http.MethodGet, "/api/v1/workspace/members", nil, editor.Token),
			http.StatusForbidden,
		},
		{
			"token cannot list tokens",
			th.BearerRequest(http.MethodGet, "/api/v1/api-tokens", nil, editor.Token),
			http.StatusForbidden,
		},
		{
			"token cannot mint tokens",
			th.BearerRequest(
				http.MethodPost,
				"/api/v1/api-tokens",
				strings.NewReader(`{"name":"x","role":"viewer"}`),
				editor.Token,
			),
			http.StatusForbidden,
		},
		{
			"token cannot refresh into a session",
			th.BearerRequest(http.MethodPost, "/auth/refresh", nil, editor.Token),
			http.StatusForbidden,
		},
		{
			"garbage token",
			th.BearerRequest(http.MethodGet, "/api/v1/projects", nil, "dmk_nope"),
			http.StatusUnauthorized,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := doStatus(t, env, tt.req); got != tt.status {
				t.Fatalf("status = %d, want %d", got, tt.status)
			}
		})
	}
}

func TestAPITokens_ListAndRevoke(t *testing.T) {
	env := th.SetupTestApp(t, th.WithBcryptMinCost())
	owner := th.Register(t, env, "Owner", "owner@example.com", "password123")
	other := th.Register(t, env, "Other", "other@example.com", "password456")

	tok := createAPIToken(t, env, owner, `{"name":"WordPress","role":"viewer"}`)

	resp, err := env.App.Test(th.AuthRequest(http.MethodGet, "/api/v1/api-tokens", nil, owner.Cookie))
	if err != nil {
		t.Fatal(err)
	}
	var list []api.PersonalTokenResponse
	if decErr := json.NewDecoder(resp.Body).Decode(&list); decErr != nil {
		t.Fatal(decErr)
	}
	if len(list) != 1 || list[0].ID != tok.ID || list[0].TokenPrefix == "" {
		t.Fatalf("unexpected list %+v", list)
	}

	// A different user cannot revoke someone else's token.
	if got := doStatus(
		t,
		env,
		th.AuthRequest(http.MethodDelete, "/api/v1/api-tokens/"+tok.ID, nil, other.Cookie),
	); got != http.StatusNotFound {
		t.Fatalf("cross-user revoke: status %d, want 404", got)
	}
	if got := doStatus(
		t,
		env,
		th.AuthRequest(http.MethodDelete, "/api/v1/api-tokens/"+tok.ID, nil, owner.Cookie),
	); got != http.StatusNoContent {
		t.Fatalf("revoke: status %d", got)
	}
	if got := doStatus(
		t,
		env,
		th.BearerRequest(http.MethodGet, "/api/v1/projects", nil, tok.Token),
	); got != http.StatusUnauthorized {
		t.Fatalf("revoked token: status %d, want 401", got)
	}
}

func TestAPITokens_CreateValidation(t *testing.T) {
	env := th.SetupTestApp(t, th.WithBcryptMinCost())
	owner := th.Register(t, env, "Owner", "owner@example.com", "password123")

	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"missing name", `{"role":"viewer"}`, http.StatusUnprocessableEntity},
		{"bad role", `{"name":"x","role":"root"}`, http.StatusUnprocessableEntity},
		{"bad expiry", `{"name":"x","role":"viewer","expires_at":"tomorrow"}`, http.StatusUnprocessableEntity},
		{
			"past expiry",
			`{"name":"x","role":"viewer","expires_at":"2000-01-01T00:00:00Z"}`,
			http.StatusUnprocessableEntity,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := th.AuthRequest(http.MethodPost, "/api/v1/api-tokens", strings.NewReader(tt.body), owner.Cookie)
			if got := doStatus(t, env, req); got != tt.status {
				t.Fatalf("status = %d, want %d", got, tt.status)
			}
		})
	}
}

func TestAPITokens_ScopeAndSessionOnlyRoutes(t *testing.T) {
	env := th.SetupTestApp(t, th.WithBcryptMinCost())
	owner := th.Register(t, env, "Owner", "owner@example.com", "password123")
	tok := createAPIToken(t, env, owner, `{"name":"admin","role":"owner"}`)

	// A second workspace for the same user.
	if got := doStatus(t, env, th.AuthRequest(http.MethodPost, "/api/v1/workspace",
		strings.NewReader(`{"name":"Second"}`), owner.Cookie)); got != http.StatusCreated {
		t.Fatalf("create workspace: %d", got)
	}

	listWorkspaces := func(req *http.Request) []api.WorkspaceWithRoleResponse {
		t.Helper()
		resp, err := env.App.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		var out []api.WorkspaceWithRoleResponse
		if decErr := json.NewDecoder(resp.Body).Decode(&out); decErr != nil {
			t.Fatal(decErr)
		}
		return out
	}
	if got := listWorkspaces(th.AuthRequest(http.MethodGet, "/api/v1/workspaces", nil, owner.Cookie)); len(got) != 2 {
		t.Fatalf("session sees %d workspaces, want 2", len(got))
	}
	scoped := listWorkspaces(th.BearerRequest(http.MethodGet, "/api/v1/workspaces", nil, tok.Token))
	if len(scoped) != 1 || scoped[0].ID != owner.WorkspaceID {
		t.Fatalf("token sees %+v, want only its own workspace", scoped)
	}

	for _, tt := range []struct {
		name string
		req  *http.Request
	}{
		{"unlink google", th.BearerRequest(http.MethodDelete, "/auth/google/link", nil, tok.Token)},
		{"cancel email change", th.BearerRequest(http.MethodDelete, "/api/v1/users/me/email/pending", nil, tok.Token)},
		{"set AI key", th.BearerRequest(http.MethodPut, "/api/v1/workspace/settings/aiproviders/openai",
			strings.NewReader(`{"key":"sk-x"}`), tok.Token)},
		{"clear AI key", th.BearerRequest(http.MethodDelete, "/api/v1/workspace/settings/aiproviders/openai",
			nil, tok.Token)},
		{"read webhook token", th.BearerRequest(http.MethodGet, "/api/v1/workflows/wf_1/webhook-token",
			nil, tok.Token)},
		{"regenerate webhook token", th.BearerRequest(http.MethodPost,
			"/api/v1/workflows/wf_1/webhook-token/regenerate", nil, tok.Token)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := doStatus(t, env, tt.req); got != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", got)
			}
		})
	}
}

// A viewer token is read-only even where any member may act (shares, export
// triggers) and even when its owner is a workspace owner.
func TestAPITokens_ViewerTokenIsReadOnly(t *testing.T) {
	env := th.SetupTestApp(t, th.WithBcryptMinCost())
	owner := th.Register(t, env, "Owner", "owner@example.com", "password123")
	viewer := createAPIToken(t, env, owner, `{"name":"ro","role":"viewer"}`)
	editor := createAPIToken(t, env, owner, `{"name":"rw","role":"editor"}`)

	if got := doStatus(
		t,
		env,
		th.BearerRequest(http.MethodGet, "/api/v1/shares", nil, viewer.Token),
	); got != http.StatusOK {
		t.Fatalf("viewer list shares: %d, want 200", got)
	}
	for _, tt := range []struct {
		name, method, path string
	}{
		{"create share", http.MethodPost, "/api/v1/shares"},
		{"update share", http.MethodPut, "/api/v1/shares/sh_1"},
		{"revoke share", http.MethodDelete, "/api/v1/shares/sh_1"},
		{"delete share comment", http.MethodDelete, "/api/v1/shares/sh_1/comments/c_1"},
		{"trigger export", http.MethodPost, "/api/v1/exports/ex_1/trigger"},
		{"edit profile", http.MethodPatch, "/api/v1/users/me"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := th.BearerRequest(tt.method, tt.path, strings.NewReader(`{}`), viewer.Token)
			if got := doStatus(t, env, req); got != http.StatusForbidden {
				t.Fatalf("viewer token: status = %d, want 403", got)
			}
			req = th.BearerRequest(tt.method, tt.path, strings.NewReader(`{}`), editor.Token)
			if got := doStatus(t, env, req); got == http.StatusForbidden {
				t.Fatalf("editor token: status = 403, want the route's own answer")
			}
		})
	}
}
