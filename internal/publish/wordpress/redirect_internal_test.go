package wordpress

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"damask/server/internal/publish"
)

func TestCheckRedirect(t *testing.T) {
	req := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	tests := []struct {
		name    string
		method  string
		from    string
		to      string
		wantErr bool
	}{
		{"read https to https", http.MethodGet, "https://a.test/wp-json/", "https://b.test/wp-json/", false},
		{"read http to https", http.MethodGet, "http://localhost/wp-json/", "https://localhost/wp-json/", false},
		{"read https to http", http.MethodGet, "https://a.test/wp-json/", "http://a.test/wp-json/", true},
		{"post same origin", http.MethodPost, "https://a.test/wp-json/", "https://a.test/other", true},
		{"delete same origin", http.MethodDelete, "https://a.test/wp-json/", "https://a.test/other", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from := req(tt.from)
			from.Method = tt.method
			err := checkRedirect(req(tt.to), []*http.Request{from})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestDestinationNormalises(t *testing.T) {
	a, err := Factory{}.Destination(
		[]byte(`{"site_url":"https://Example.com/blog/","username":"u","application_password":"p"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Factory{}.Destination(
		[]byte(`{"site_url":"https://example.com/blog","username":"v","application_password":"q"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a != "https://example.com/blog" {
		t.Fatalf("destinations %q and %q should both be https://example.com/blog", a, b)
	}
}

func TestNon2xxIsNotSuccess(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{"200", http.StatusOK, false},
		{"201", http.StatusCreated, false},
		{"204", http.StatusNoContent, false},
		{"302 without Location", http.StatusFound, true},
		{"304", http.StatusNotModified, true},
		{"500", http.StatusInternalServerError, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			t.Cleanup(srv.Close)
			c, err := Factory{Client: srv.Client()}.New(
				[]byte(`{"site_url":"` + srv.URL + `","username":"u","application_password":"p"}`))
			if err != nil {
				t.Fatal(err)
			}
			for name, call := range map[string]func() error{
				"UpdateMeta": func() error { return c.UpdateMeta(context.Background(), "1", publish.Meta{}) },
				"Delete":     func() error { return c.Delete(context.Background(), "1") },
			} {
				if callErr := call(); (callErr != nil) != tt.wantErr {
					t.Errorf("%s: err = %v, wantErr %v", name, callErr, tt.wantErr)
				}
			}
		})
	}
}

// A same-origin redirect turned into a GET must not confirm a mutation.
func TestRedirectedMutationIsNotSuccess(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var reads int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					reads++
					_, _ = w.Write([]byte(`{"id":1,"source_url":"https://x/1"}`))
					return
				}
				http.Redirect(w, r, "/wp-json/wp/v2/media/1/view", status)
			}))
			t.Cleanup(srv.Close)
			c, err := Factory{Client: srv.Client()}.New(
				[]byte(`{"site_url":"` + srv.URL + `","username":"u","application_password":"p"}`))
			if err != nil {
				t.Fatal(err)
			}
			if callErr := c.UpdateMeta(context.Background(), "1", publish.Meta{}); callErr == nil {
				t.Error("UpdateMeta succeeded on a redirected write")
			}
			if callErr := c.Delete(context.Background(), "1"); callErr == nil {
				t.Error("Delete succeeded on a redirected write")
			}
			if reads != 0 {
				t.Errorf("redirect was followed with %d GET(s)", reads)
			}
		})
	}
}
