package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"damask/server/internal/api"
	"damask/server/internal/apperr"
	"damask/server/internal/auth"
	"damask/server/internal/service"
	"damask/server/internal/testutil"
	"damask/server/internal/transform"
)

// codeError mimics the service's coded errors: the message is the code the
// client sees, and it unwraps to the apperr sentinel that picks the status.
type codeError struct {
	code string
	kind error
}

func (e codeError) Error() string { return e.code }
func (e codeError) Unwrap() error { return e.kind }

func postGenerate(t *testing.T, env *testutil.TestEnv, body map[string]any) *http.Response {
	t.Helper()
	req := testutil.BearerRequest(http.MethodPost, "/api/v1/recipes/generate",
		testutil.JSONBody(body), env.MintToken(t, "usr_1", "ws_1"))
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestGenerateRecipe(t *testing.T) {
	env := testutil.NewTestEnv(t)
	env.Recipes.GenerateFn = func(_ context.Context, p service.GenerateRecipeParams) (*service.GeneratedRecipeDTO, error) {
		var cur transform.Recipe
		if err := json.Unmarshal(p.Current, &cur); err != nil {
			t.Fatalf("current recipe: %v", err)
		}
		if p.WorkspaceID != "ws_1" || p.SourceKind != "video" || p.Prompt != "vertical for tiktok" ||
			len(cur.Steps) != 1 || cur.Steps[0].Format != "webm" {
			t.Fatalf("unexpected params: %+v (current %s)", p, p.Current)
		}
		return &service.GeneratedRecipeDTO{
			Recipe: transform.Recipe{Version: 1, Steps: []transform.RecipeStep{{Op: "encode", Format: "mp4"}}},
			Notes:  "Used MP4.",
		}, nil
	}
	resp := postGenerate(t, env, map[string]any{
		"prompt": "vertical for tiktok", "source_kind": "video",
		"recipe": map[string]any{"version": 1, "steps": []any{map[string]any{"op": "encode", "format": "webm"}}},
	})
	testutil.AssertStatus(t, resp, http.StatusOK)
	var out api.GeneratedRecipeResponse
	testutil.DecodeJSON(t, resp, &out)
	if out.Notes != "Used MP4." || len(out.Recipe.Steps) != 1 || out.Recipe.Steps[0].Format != "mp4" {
		t.Fatalf("response = %+v", out)
	}
}

func TestGenerateRecipe_RequestValidation(t *testing.T) {
	env := testutil.NewTestEnv(t)
	resp := postGenerate(t, env, map[string]any{"prompt": " "})
	testutil.AssertStatus(t, resp, http.StatusUnprocessableEntity)
	var body struct {
		Fields map[string]string `json:"fields"`
	}
	testutil.DecodeJSON(t, resp, &body)
	if body.Fields["prompt"] == "" || body.Fields["source_kind"] == "" {
		t.Fatalf("fields = %v", body.Fields)
	}
}

func TestGenerateRecipe_NullBody(t *testing.T) {
	env := testutil.NewTestEnv(t)
	req := testutil.BearerRequest(http.MethodPost, "/api/v1/recipes/generate",
		strings.NewReader("null"), env.MintToken(t, "usr_1", "ws_1"))
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusBadRequest)
}

func TestGenerateRecipe_ErrorStatuses(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{
			"not configured",
			codeError{"ai_not_configured", apperr.ErrConflict},
			http.StatusConflict,
			"ai_not_configured",
		},
		{
			"invalid output", codeError{"ai_recipe_invalid", apperr.ErrInvalidInput},
			http.StatusUnprocessableEntity, "ai_recipe_invalid",
		},
		{
			"provider down", fmt.Errorf("%w: upstream 503", service.ErrRecipeAIUnavailable),
			http.StatusBadGateway, "ai_unavailable",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testutil.NewTestEnv(t)
			env.Recipes.GenerateFn = func(context.Context, service.GenerateRecipeParams) (*service.GeneratedRecipeDTO, error) {
				return nil, tc.err
			}
			resp := postGenerate(t, env, map[string]any{"prompt": "x", "source_kind": "image"})
			testutil.AssertStatus(t, resp, tc.status)
			var body struct {
				Error string `json:"error"`
			}
			testutil.DecodeJSON(t, resp, &body)
			if body.Error != tc.message {
				t.Errorf("error = %q, want %q (upstream details must not leak)", body.Error, tc.message)
			}
		})
	}
}

func TestGenerateRecipe_ViewerForbidden(t *testing.T) {
	env := testutil.NewTestEnv(t)
	env.Workspace.GetMemberFn = func(_ context.Context, _, userID string) (*service.MemberDTO, error) {
		return &service.MemberDTO{UserID: userID, Role: string(auth.Viewer)}, nil
	}
	env.Recipes.GenerateFn = func(context.Context, service.GenerateRecipeParams) (*service.GeneratedRecipeDTO, error) {
		return nil, errors.New("must not be called")
	}
	resp := postGenerate(t, env, map[string]any{"prompt": "x", "source_kind": "image"})
	testutil.AssertStatus(t, resp, http.StatusForbidden)
}
