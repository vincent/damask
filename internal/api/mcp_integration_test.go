//go:build integration

package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	th "damask/server/internal/testhelpers"
)

func mcpDo(t *testing.T, env *th.TestEnv, token, body string) (int, string) {
	t.Helper()
	req := th.BearerRequest(http.MethodPost, "/mcp", strings.NewReader(body), token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestMCP_Integration_APITokens(t *testing.T) {
	env := th.SetupTestApp(t, th.WithBcryptMinCost())
	owner := th.Register(t, env, "Owner", "mcp-owner@example.com", "password123")
	viewer := createAPIToken(t, env, owner, `{"name":"agent-ro","role":"viewer"}`)
	editor := createAPIToken(t, env, owner, `{"name":"agent-rw","role":"editor"}`)
	asset := th.UploadAsset(t, env, owner.Cookie)

	// Both tokens can read.
	for name, tok := range map[string]string{"viewer": viewer.Token, "editor": editor.Token} {
		status, body := mcpDo(t, env, tok, callToolBody("search_assets", `{}`))
		if status != http.StatusOK || strings.Contains(body, `"isError":true`) || !strings.Contains(body, asset.ID) {
			t.Fatalf("%s search: status=%d body=%s", name, status, body)
		}
	}

	// Only the editor token can write.
	args := `{"asset_ids":["` + asset.ID + `"],"tag":"from-agent"}`
	_, body := mcpDo(t, env, viewer.Token, callToolBody("tag_assets", args))
	if !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "read-only") {
		t.Fatalf("viewer token wrote: %s", body)
	}
	_, body = mcpDo(t, env, editor.Token, callToolBody("tag_assets", args))
	if strings.Contains(body, `"isError":true`) {
		t.Fatalf("editor tag failed: %s", body)
	}
	_, body = mcpDo(t, env, editor.Token, callToolBody("get_asset", `{"asset_id":"`+asset.ID+`"}`))
	if !strings.Contains(body, "from-agent") {
		t.Fatalf("tag not visible: %s", body)
	}

	// Resources and the activity feed work too; unknown tokens do not.
	status, body := mcpDo(
		t,
		env,
		editor.Token,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"damask://variant-capabilities"}}`,
	)
	if status != http.StatusOK || !strings.Contains(body, "video_resolutions") {
		t.Fatalf("resource: %d %s", status, body)
	}
	if status, _ = mcpDo(t, env, "dmk_nope", listToolsBody); status != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d", status)
	}
}
