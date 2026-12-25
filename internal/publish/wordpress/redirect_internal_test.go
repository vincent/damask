package wordpress

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"damask/server/internal/publish"
)

func TestNoDowngradeRedirects(t *testing.T) {
	req := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	tests := []struct {
		name    string
		from    string
		to      string
		wantErr bool
	}{
		{"https to https", "https://a.test/wp-json/", "https://b.test/wp-json/", false},
		{"http to https", "http://localhost/wp-json/", "https://localhost/wp-json/", false},
		{"https to http", "https://a.test/wp-json/", "http://a.test/wp-json/", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := noDowngradeRedirects(req(tt.to), []*http.Request{req(tt.from)})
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
