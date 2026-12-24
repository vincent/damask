package wordpress

import (
	"net/http"
	"testing"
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
