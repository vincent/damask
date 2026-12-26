package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/mcp"
	"damask/server/internal/service"
	"damask/server/internal/testutil"
)

func mcpEnabledEnv(t *testing.T) (*testutil.TestEnv, string) {
	t.Helper()
	env := testutil.NewTestEnv(t)
	env.Workspace.GetFn = func(_ context.Context, id string) (*service.WorkspaceDTO, error) {
		return &service.WorkspaceDTO{ID: id, MCPEnabled: true}, nil
	}
	return env, env.MintToken(t, "usr_1", "ws_1")
}

func mcpCall(t *testing.T, env *testutil.TestEnv, token, body string) (*http.Response, []byte) {
	t.Helper()
	req := testutil.BearerRequest(http.MethodPost, "/mcp", strings.NewReader(body), token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, b
}

const listToolsBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

func callToolBody(name, args string) string {
	return `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}

func TestMCP_RequiresBearerAuth(t *testing.T) {
	env, token := mcpEnabledEnv(t)

	resp, _ := mcpCall(t, env, "", listToolsBody)
	testutil.AssertStatus(t, resp, http.StatusUnauthorized)

	resp, _ = mcpCall(t, env, "not-a-token", listToolsBody)
	testutil.AssertStatus(t, resp, http.StatusUnauthorized)

	// The session cookie alone must not authenticate /mcp.
	req := testutil.AuthRequest(http.MethodPost, "/mcp", strings.NewReader(listToolsBody), env.MintCookie(t, "usr_1", "ws_1"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusUnauthorized)

	resp, _ = mcpCall(t, env, token, listToolsBody)
	testutil.AssertStatus(t, resp, http.StatusOK)
}

func TestMCP_RegistersExpectedTools(t *testing.T) {
	env, token := mcpEnabledEnv(t)
	_, body := mcpCall(t, env, token, listToolsBody)

	var rpc struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	var got []string
	for _, tl := range rpc.Result.Tools {
		got = append(got, tl.Name)
		if strings.Contains(tl.Name, "delete") {
			t.Errorf("destructive tool registered: %s", tl.Name)
		}
	}
	want := mcp.ToolNames()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}
	if len(got) != 16 {
		t.Fatalf("expected 16 tools, got %d", len(got))
	}
}

func TestMCP_DisabledWorkspaceRejected(t *testing.T) {
	env, token := mcpEnabledEnv(t)
	env.Workspace.GetFn = func(_ context.Context, id string) (*service.WorkspaceDTO, error) {
		return &service.WorkspaceDTO{ID: id, MCPEnabled: false}, nil
	}
	resp, body := mcpCall(t, env, token, listToolsBody)
	testutil.AssertStatus(t, resp, http.StatusForbidden)
	if !strings.Contains(string(body), "mcp_disabled") {
		t.Fatalf("expected mcp_disabled error, got %s", body)
	}
}

func TestMCP_RateLimit(t *testing.T) {
	env, token := mcpEnabledEnv(t)
	for i := range 120 {
		resp, _ := mcpCall(t, env, token, listToolsBody)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status %d", i+1, resp.StatusCode)
		}
	}
	resp, _ := mcpCall(t, env, token, listToolsBody)
	testutil.AssertStatus(t, resp, http.StatusTooManyRequests)
	ra, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err != nil || ra < 1 {
		t.Fatalf("Retry-After = %q", resp.Header.Get("Retry-After"))
	}

	// Another credential has its own budget.
	other := env.MintToken(t, "usr_2", "ws_1")
	resp, _ = mcpCall(t, env, other, listToolsBody)
	testutil.AssertStatus(t, resp, http.StatusOK)
}

func TestMCP_SearchAssetsReturnsCompactRecords(t *testing.T) {
	env, token := mcpEnabledEnv(t)
	thumb, version := "thumb.jpg", "ver_1"
	now := time.Now()
	env.Assets.ListFn = func(_ context.Context, p service.ListAssetsParams) ([]*service.AssetDTO, error) {
		if p.WorkspaceID != "ws_1" || p.SearchQuery != "logo" || len(p.TagNames) != 1 || p.TagNames[0] != "brand" {
			t.Errorf("unexpected params: %+v", p)
		}
		return []*service.AssetDTO{{
			ID: "ast_1", WorkspaceID: "ws_1", OriginalFilename: "logo.png", MimeType: "image/png", Size: 42,
			StorageKey: "secret/key", ThumbnailKey: &thumb, CurrentVersionID: &version,
			CreatedAt: now, UpdatedAt: now,
		}}, nil
	}
	env.Tags.BatchTagsForAssetsFn = func(_ context.Context, _ []string) (map[string][]string, error) {
		return map[string][]string{"ast_1": {"brand"}}, nil
	}

	resp, body := mcpCall(t, env, token, callToolBody("search_assets", `{"q":"logo","tags":["Brand"],"limit":1}`))
	testutil.AssertStatus(t, resp, http.StatusOK)

	var rpc struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				Assets     []map[string]any `json:"assets"`
				NextCursor *string          `json:"next_cursor"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if rpc.Result.IsError {
		t.Fatalf("tool error: %s", body)
	}
	assets := rpc.Result.StructuredContent.Assets
	if len(assets) != 1 {
		t.Fatalf("assets = %v", assets)
	}
	keys := make([]string, 0, len(assets[0]))
	for k := range assets[0] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	wantKeys := []string{"id", "mime_type", "original_filename", "size", "tags", "thumbnail_url"}
	if !slices.Equal(keys, wantKeys) {
		t.Fatalf("compact keys = %v, want %v", keys, wantKeys)
	}
	if u, _ := assets[0]["thumbnail_url"].(string); !strings.HasSuffix(u, "/api/v1/assets/ast_1/versions/ver_1/thumb") {
		t.Fatalf("thumbnail_url = %q", u)
	}
	if rpc.Result.StructuredContent.NextCursor == nil {
		t.Fatal("a full page must include next_cursor")
	}
}

func TestMCP_ViewerCannotWrite(t *testing.T) {
	env, token := mcpEnabledEnv(t)
	env.Workspace.GetMemberFn = func(_ context.Context, _, userID string) (*service.MemberDTO, error) {
		return &service.MemberDTO{UserID: userID, Role: string(auth.Viewer)}, nil
	}
	called := false
	env.Assets.BulkTagFn = func(context.Context, string, string, []string) error {
		called = true
		return nil
	}

	_, body := mcpCall(t, env, token, callToolBody("tag_assets", `{"asset_ids":["ast_1"],"tag":"x"}`))
	if !strings.Contains(string(body), `"isError":true`) || !strings.Contains(string(body), "forbidden") {
		t.Fatalf("expected forbidden tool error, got %s", body)
	}
	if called {
		t.Fatal("service must not be called for a viewer")
	}
}

func TestMCP_FieldFiltersCannotBeCombined(t *testing.T) {
	env, token := mcpEnabledEnv(t)
	_, body := mcpCall(t, env, token,
		callToolBody("search_assets", `{"q":"x","fields":[{"key":"status","value":"published"}]}`))
	if !strings.Contains(string(body), `"isError":true`) {
		t.Fatalf("expected tool error, got %s", body)
	}
}
