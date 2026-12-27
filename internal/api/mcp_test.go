package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"damask/server/internal/ai"
	"damask/server/internal/api"
	"damask/server/internal/auth"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/mcp"
	"damask/server/internal/queue"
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

type recordingQueue struct {
	mu       sync.Mutex
	payloads map[string]string // job ID -> payload
}

func (q *recordingQueue) Register(string, queue.HandlerFunc) {}
func (q *recordingQueue) Start(context.Context)              {}
func (q *recordingQueue) Stop()                              {}

func (q *recordingQueue) Enqueue(_ context.Context, ws, typ, payload string) (dbgen.Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	id := "job_" + strconv.Itoa(len(q.payloads)+1)
	q.payloads[id] = payload
	return dbgen.Job{ID: id, WorkspaceID: ws, Type: typ, Payload: payload}, nil
}

// Two concurrent create_variant calls of the same type on one asset must each
// get back the variant their own job was assigned, never the other call's.
func TestMCP_CreateVariantAttributesResultByVariantID(t *testing.T) {
	q := &recordingQueue{payloads: map[string]string{}}
	env := testutil.NewTestEnv(t, func(c *api.TestServerConfig) { c.Queue = q })
	env.Workspace.GetFn = func(_ context.Context, id string) (*service.WorkspaceDTO, error) {
		return &service.WorkspaceDTO{ID: id, MCPEnabled: true}, nil
	}
	token := env.MintToken(t, "usr_1", "ws_1")
	ver := "ver_1"
	env.Assets.GetFn = func(_ context.Context, _, _ string) (*service.AssetDTO, error) {
		return &service.AssetDTO{ID: "ast_1", WorkspaceID: "ws_1", MimeType: "image/png", CurrentVersionID: &ver}, nil
	}
	env.Versions.GetCurrentByAssetFn = func(context.Context, string) (*service.VersionDTO, error) {
		return &service.VersionDTO{ID: ver, AssetID: "ast_1", VersionNum: 1}, nil
	}
	env.Workspace.GetAIProviderKeyStatusFn = func(context.Context, string, string) (*ai.KeyStatus, error) {
		return &ai.KeyStatus{}, nil
	}
	// Every variant "exists" as soon as it is asked for, and is ready.
	env.Variants.GetFn = func(_ context.Context, _, id string) (*service.VariantDTO, error) {
		return &service.VariantDTO{ID: id, Type: "image_resize", Status: "ready"}, nil
	}

	const calls = 2
	var wg sync.WaitGroup
	results := make([]string, calls)
	for i := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, body := mcpCall(t, env, token,
				callToolBody("create_variant", `{"asset_id":"ast_1","type":"image_resize","params":{"width":100}}`))
			var rpc struct {
				Result struct {
					StructuredContent struct {
						JobID   string `json:"job_id"`
						Variant struct {
							ID string `json:"id"`
						} `json:"variant"`
					} `json:"structuredContent"`
				} `json:"result"`
			}
			if err := json.Unmarshal(body, &rpc); err != nil {
				t.Errorf("decode %s: %v", body, err)
				return
			}
			sc := rpc.Result.StructuredContent
			var payload struct {
				VariantID string `json:"variant_id"`
			}
			q.mu.Lock()
			_ = json.Unmarshal([]byte(q.payloads[sc.JobID]), &payload)
			q.mu.Unlock()
			if payload.VariantID == "" || sc.Variant.ID != payload.VariantID {
				t.Errorf("call %d got variant %q, its job was assigned %q", i, sc.Variant.ID, payload.VariantID)
			}
			results[i] = sc.Variant.ID
		}()
	}
	wg.Wait()
	if results[0] == results[1] {
		t.Fatalf("both calls returned the same variant %q", results[0])
	}
}

func moveEnv(t *testing.T) (*testutil.TestEnv, string) {
	t.Helper()
	env, token := mcpEnabledEnv(t)
	env.Folders.GetFn = func(_ context.Context, _, id string) (*service.FolderDTO, error) {
		return &service.FolderDTO{ID: id, ProjectID: "prj_1"}, nil
	}
	env.Assets.CountByIDsFn = func(_ context.Context, _ string, ids []string) (int64, error) {
		return int64(len(ids)), nil
	}
	return env, token
}

func TestMCP_MoveAssets_ReportsPerAssetResultsOnPartialFailure(t *testing.T) {
	env, token := moveEnv(t)
	prj := "prj_1"
	env.Assets.GetFn = func(_ context.Context, _, id string) (*service.AssetDTO, error) {
		return &service.AssetDTO{ID: id, ProjectID: &prj}, nil
	}
	var moved []string
	env.Assets.MoveFn = func(_ context.Context, _, id string, _ service.MoveAssetParams) (*service.AssetDTO, error) {
		if id == "a2" {
			return nil, errors.New("disk on fire")
		}
		moved = append(moved, id)
		return &service.AssetDTO{ID: id}, nil
	}

	_, body := mcpCall(t, env, token, callToolBody("move_assets", `{"asset_ids":["a1","a2","a3"],"folder_id":"fld_1"}`))
	var rpc struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				Moved  int `json:"moved"`
				Failed []struct {
					AssetID string `json:"asset_id"`
					Error   string `json:"error"`
				} `json:"failed"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	sc := rpc.Result.StructuredContent
	if !rpc.Result.IsError || sc.Moved != 2 || len(sc.Failed) != 1 || sc.Failed[0].AssetID != "a2" {
		t.Fatalf("unexpected result: %s", body)
	}
	if !slices.Equal(moved, []string{"a1", "a3"}) {
		t.Fatalf("moved = %v; the loop must continue past a failure", moved)
	}
}

func TestMCP_MoveAssets_ValidatesBeforeMovingAnything(t *testing.T) {
	env, token := moveEnv(t)
	other := "prj_other"
	env.Assets.GetFn = func(_ context.Context, _, id string) (*service.AssetDTO, error) {
		p := "prj_1"
		if id == "a2" {
			p = other
		}
		return &service.AssetDTO{ID: id, ProjectID: &p}, nil
	}
	touched := false
	env.Assets.MoveFn = func(context.Context, string, string, service.MoveAssetParams) (*service.AssetDTO, error) {
		touched = true
		return &service.AssetDTO{}, nil
	}
	env.Assets.BulkMoveProjectFn = func(context.Context, string, []string, *string) error {
		touched = true
		return nil
	}

	_, body := mcpCall(t, env, token, callToolBody("move_assets", `{"asset_ids":["a1","a2"],"folder_id":"fld_1"}`))
	if !strings.Contains(string(body), `"isError":true`) || !strings.Contains(string(body), "Nothing was moved") {
		t.Fatalf("expected validation error, got %s", body)
	}
	if touched {
		t.Fatal("no asset may be modified when validation fails")
	}
}
