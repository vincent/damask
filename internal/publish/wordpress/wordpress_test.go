package wordpress_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"damask/server/internal/publish"
	"damask/server/internal/publish/wordpress"
)

const (
	wpUser = "editor"
	wpPass = "abcd efgh ijkl mnop"
)

// fakeWP mimics the subset of /wp-json/wp/v2 used by the connector.
type fakeWP struct {
	mu        sync.Mutex
	nextID    int
	media     map[string]map[string]any // id -> fields
	uploadCap bool
	reject    string // if set, uploads fail with this WP error code
}

func newFakeWP(t *testing.T) (*fakeWP, *httptest.Server) {
	t.Helper()
	f := &fakeWP{nextID: 100, media: map[string]map[string]any{}, uploadCap: true}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func wpErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": msg})
}

func (f *fakeWP) serve(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != wpUser || pass != wpPass {
		wpErr(
			w,
			http.StatusUnauthorized,
			"incorrect_password",
			"The provided password is an invalid application password.",
		)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	path := strings.TrimPrefix(r.URL.Path, "/blog/wp-json/wp/v2/")
	switch {
	case path == "users/me" && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]any{"capabilities": map[string]bool{"upload_files": f.uploadCap}})
	case path == "media" && r.Method == http.MethodPost:
		if f.reject != "" {
			wpErr(w, http.StatusInternalServerError, f.reject, "Sorry, you are not allowed to upload this file type.")
			return
		}
		body, _ := io.ReadAll(r.Body)
		id := strconv.Itoa(f.nextID)
		f.nextID++
		f.media[id] = map[string]any{
			"content_type": r.Header.Get("Content-Type"),
			"disposition":  r.Header.Get("Content-Disposition"),
			"body":         string(body),
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": f.nextID - 1, "source_url": "https://wp.test/uploads/" + id})
	case strings.HasPrefix(path, "media/"):
		id := strings.TrimPrefix(path, "media/")
		m, exists := f.media[id]
		if !exists {
			wpErr(w, http.StatusNotFound, "rest_post_invalid_id", "Invalid post ID.")
			return
		}
		switch r.Method {
		case http.MethodPost:
			var meta map[string]string
			_ = json.NewDecoder(r.Body).Decode(&meta)
			for k, v := range meta {
				m[k] = v
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id})
		case http.MethodDelete:
			if r.URL.Query().Get("force") != "true" {
				wpErr(w, http.StatusNotImplemented, "rest_trash_not_supported", "Media does not support trashing.")
				return
			}
			delete(f.media, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": true})
		}
	default:
		wpErr(w, http.StatusNotFound, "rest_no_route", "No route was found.")
	}
}

func newConnector(t *testing.T, srv *httptest.Server, pass string) publish.Connector {
	t.Helper()
	cfg, _ := json.Marshal(wordpress.Config{SiteURL: srv.URL + "/blog/", Username: wpUser, ApplicationPassword: pass})
	c, err := wordpress.Factory{Client: srv.Client()}.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func media(body string) publish.Media {
	return publish.Media{
		Filename: "hero photo.webp",
		MimeType: "image/webp",
		Size:     int64(len(body)),
		Open: func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(body)), nil
		},
	}
}

func TestConfigValidation(t *testing.T) {
	tests := []struct {
		name string
		cfg  string
		ok   bool
	}{
		{"valid", `{"site_url":"https://example.com/","username":"u","application_password":"p"}`, true},
		{"subdirectory", `{"site_url":"https://example.com/blog","username":"u","application_password":"p"}`, true},
		{"no scheme", `{"site_url":"example.com","username":"u","application_password":"p"}`, false},
		{"ftp", `{"site_url":"ftp://example.com","username":"u","application_password":"p"}`, false},
		{"plain http", `{"site_url":"http://example.com","username":"u","application_password":"p"}`, false},
		{"http on loopback", `{"site_url":"http://127.0.0.1:8080","username":"u","application_password":"p"}`, true},
		{"http on localhost", `{"site_url":"http://localhost:8080","username":"u","application_password":"p"}`, true},
		{"userinfo", `{"site_url":"https://a:b@example.com","username":"u","application_password":"p"}`, false},
		{"missing password", `{"site_url":"https://example.com","username":"u"}`, false},
		{"not json", `nope`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := wordpress.Factory{}.New([]byte(tt.cfg))
			if tt.ok != (err == nil) {
				t.Fatalf("err = %v, want ok=%v", err, tt.ok)
			}
			if err != nil && !errors.Is(err, publish.ErrInvalidConfig) {
				t.Fatalf("err %v should wrap ErrInvalidConfig", err)
			}
		})
	}
}

func TestDescribeHidesPassword(t *testing.T) {
	d, err := wordpress.Factory{}.Describe(
		[]byte(`{"site_url":"https://example.com/","username":"u","application_password":"secret"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range d {
		if strings.Contains(v, "secret") {
			t.Fatalf("Describe leaked the password in %q", k)
		}
	}
	if d["site_url"] != "https://example.com" || d["username"] != "u" {
		t.Fatalf("unexpected description %v", d)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name      string
		pass      string
		uploadCap bool
		wantErr   error
	}{
		{"ok", wpPass, true, nil},
		{"bad password", "wrong", true, publish.ErrUnauthorized},
		{"cannot upload", wpPass, false, publish.ErrUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, srv := newFakeWP(t)
			fake.uploadCap = tt.uploadCap
			err := newConnector(t, srv, tt.pass).Validate(context.Background())
			if tt.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	fake, srv := newFakeWP(t)
	c := newConnector(t, srv, wpPass)

	alt, empty, hero := "A hero", "", "Hero"
	remote, err := c.Create(ctx, media("webp-bytes"), publish.Meta{Title: &hero, AltText: &alt})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if remote.ID != "100" || remote.URL != "https://wp.test/uploads/100" {
		t.Fatalf("unexpected remote %+v", remote)
	}
	got := fake.media[remote.ID]
	if got["body"] != "webp-bytes" || got["content_type"] != "image/webp" {
		t.Errorf("upload not forwarded correctly: %v", got)
	}
	if d, _ := got["disposition"].(string); !strings.Contains(d, `filename="hero photo.webp"`) {
		t.Errorf("Content-Disposition = %q", d)
	}
	if got["alt_text"] != "A hero" || got["title"] != "Hero" {
		t.Errorf("metadata not applied: %v", got)
	}

	fake.media[remote.ID]["caption"] = "set in WordPress"
	if chkErr := c.UpdateMeta(ctx, remote.ID, publish.Meta{Title: &hero, AltText: &empty}); chkErr != nil {
		t.Fatalf("UpdateMeta: %v", chkErr)
	}
	if fake.media[remote.ID]["alt_text"] != "" {
		t.Error("clearing a mapped field in Damask must clear it remotely")
	}
	if fake.media[remote.ID]["caption"] != "set in WordPress" {
		t.Error("unmapped fields must not be overwritten")
	}

	if chkErr := c.Delete(ctx, remote.ID); chkErr != nil {
		t.Fatalf("Delete: %v", chkErr)
	}
	if _, still := fake.media[remote.ID]; still {
		t.Fatal("media not deleted")
	}
	if chkErr := c.Delete(ctx, remote.ID); chkErr != nil {
		t.Fatalf("deleting an already-deleted item must succeed, got %v", chkErr)
	}
	if chkErr := c.UpdateMeta(ctx, "../users/1", publish.Meta{}); chkErr == nil {
		t.Fatal("non-numeric ids must be rejected before any request")
	}
}

func TestCreateSurfacesWordPressError(t *testing.T) {
	fake, srv := newFakeWP(t)
	fake.reject = "rest_upload_sideload_error"
	_, err := newConnector(t, srv, wpPass).Create(context.Background(), media("x"), publish.Meta{})
	var se *wordpress.StatusError
	if !errors.As(err, &se) || se.Code != "rest_upload_sideload_error" || !strings.Contains(se.Msg, "file type") {
		t.Fatalf("expected a StatusError carrying the WordPress code and message, got %v", err)
	}
	if strings.Contains(err.Error(), wpPass) {
		t.Fatal("error must never contain the password")
	}
}
