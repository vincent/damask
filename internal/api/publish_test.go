//go:build integration

package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"damask/server/internal/api"
	th "damask/server/internal/testhelpers"
)

// fakeWordPressAuth answers /wp-json/wp/v2/users/me for one user.
func fakeWordPressAuth(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "wp" || pass != "app pass" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"incorrect_password","message":"Invalid application password."}`)
			return
		}
		if r.URL.Path == "/wp-json/wp/v2/users/me" {
			_, _ = io.WriteString(w, `{"capabilities":{"upload_files":true}}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPublishTargets_API(t *testing.T) {
	env := th.SetupTestApp(t)
	owner := th.Register(t, env, "Owner", "owner@example.com", "password123")
	project := createProject(t, env, owner.Cookie, "Site", "#ff0000")
	wp := fakeWordPressAuth(t)

	cfg := func(pass string) string {
		return fmt.Sprintf(`{"site_url":%q,"username":"wp","application_password":%q}`, wp.URL, pass)
	}

	// Validate unsaved settings.
	for _, tt := range []struct {
		name   string
		pass   string
		status int
	}{
		{"good credentials", "app pass", http.StatusOK},
		{"bad credentials", "nope", http.StatusUnprocessableEntity},
	} {
		t.Run("validate "+tt.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"target_type":"wordpress","target_config":%s}`, cfg(tt.pass))
			req := th.AuthRequest(
				http.MethodPost,
				"/api/v1/publish-targets/validate",
				strings.NewReader(body),
				owner.Cookie,
			)
			if got := doStatus(t, env, req); got != tt.status {
				t.Fatalf("status = %d, want %d", got, tt.status)
			}
		})
	}

	// Create.
	body := fmt.Sprintf(`{"project_id":%q,"label":"Blog","target_type":"wordpress","target_config":%s,
		"selection_type":"project","rendition":"original","field_map":{"alt_text":"alt"},"enabled":true}`,
		project.ID, cfg("app pass"))
	resp, err := env.App.Test(
		th.AuthRequest(http.MethodPost, "/api/v1/publish-targets", strings.NewReader(body), owner.Cookie),
	)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "app pass") {
		t.Fatal("response leaked the application password")
	}
	var target api.PublishTargetResponse
	if chkErr := json.Unmarshal(raw, &target); chkErr != nil {
		t.Fatal(chkErr)
	}
	if target.Target["site_url"] != wp.URL || target.FieldMap["alt_text"] != "alt" {
		t.Fatalf("unexpected target %+v", target)
	}

	// Saved target validates; renditions list includes "original".
	if got := doStatus(t, env, th.AuthRequest(http.MethodPost,
		"/api/v1/publish-targets/"+target.ID+"/validate", nil, owner.Cookie)); got != http.StatusOK {
		t.Fatalf("validate saved: %d", got)
	}
	resp, err = env.App.Test(th.AuthRequest(http.MethodGet,
		"/api/v1/publish-targets/renditions?project_id="+project.ID, nil, owner.Cookie))
	if err != nil {
		t.Fatal(err)
	}
	var renditions []api.PublishRenditionResponse
	if chkErr := json.NewDecoder(resp.Body).Decode(&renditions); chkErr != nil || len(renditions) == 0 ||
		renditions[0].Key != "original" {
		t.Fatalf("renditions: %v %+v", err, renditions)
	}

	// Workspace isolation, checked while the target exists: the owner sees
	// it, another workspace sees nothing and cannot fetch it.
	listTargets := func(cookie *http.Cookie) []api.PublishTargetResponse {
		t.Helper()
		listResp, listErr := env.App.Test(th.AuthRequest(http.MethodGet, "/api/v1/publish-targets", nil, cookie))
		if listErr != nil {
			t.Fatal(listErr)
		}
		var list []api.PublishTargetResponse
		if decErr := json.NewDecoder(listResp.Body).Decode(&list); decErr != nil {
			t.Fatal(decErr)
		}
		return list
	}
	if list := listTargets(owner.Cookie); len(list) != 1 || list[0].ID != target.ID {
		t.Fatalf("owner list: %+v", list)
	}
	other := th.Register(t, env, "Other", "other@example.com", "password456")
	if list := listTargets(other.Cookie); len(list) != 0 {
		t.Fatalf("cross-workspace list: %+v", list)
	}
	if got := doStatus(t, env, th.AuthRequest(http.MethodGet,
		"/api/v1/publish-targets/"+target.ID, nil, other.Cookie)); got != http.StatusNotFound {
		t.Fatalf("cross-workspace get: %d", got)
	}

	// Role caps via API tokens: editors may run but not reconfigure.
	editor := createAPIToken(t, env, owner, `{"name":"ci","role":"editor"}`)
	ownerTok := createAPIToken(t, env, owner, `{"name":"admin","role":"owner"}`)
	tests := []struct {
		name   string
		req    *http.Request
		status int
	}{
		{
			"editor cannot create",
			th.BearerRequest(http.MethodPost, "/api/v1/publish-targets", strings.NewReader(body), editor.Token),
			http.StatusForbidden,
		},
		{
			"owner token cannot reconfigure",
			th.BearerRequest(
				http.MethodPut,
				"/api/v1/publish-targets/"+target.ID,
				strings.NewReader(body),
				ownerTok.Token,
			),
			http.StatusForbidden,
		},
		{
			"editor cannot delete",
			th.BearerRequest(http.MethodDelete, "/api/v1/publish-targets/"+target.ID, nil, editor.Token),
			http.StatusForbidden,
		},
		{
			"editor can run",
			th.BearerRequest(http.MethodPost, "/api/v1/publish-targets/"+target.ID+"/run", nil, editor.Token),
			http.StatusAccepted,
		},
		{
			"second run conflicts",
			th.BearerRequest(http.MethodPost, "/api/v1/publish-targets/"+target.ID+"/run", nil, editor.Token),
			http.StatusConflict,
		},
		{
			"editor can list runs",
			th.BearerRequest(http.MethodGet, "/api/v1/publish-targets/"+target.ID+"/runs", nil, editor.Token),
			http.StatusOK,
		},
		{
			"unknown target",
			th.AuthRequest(http.MethodGet, "/api/v1/publish-targets/nope", nil, owner.Cookie),
			http.StatusNotFound,
		},
		{"bad selection", th.AuthRequest(http.MethodPost, "/api/v1/publish-targets", strings.NewReader(
			strings.Replace(
				body,
				`"selection_type":"project"`,
				`"selection_type":"everything"`,
				1,
			),
		), owner.Cookie), http.StatusUnprocessableEntity},
		{
			"owner deletes",
			th.AuthRequest(http.MethodDelete, "/api/v1/publish-targets/"+target.ID, nil, owner.Cookie),
			http.StatusNoContent,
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
