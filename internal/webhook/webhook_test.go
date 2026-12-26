package webhook

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Test vector from the Standard Webhooks reference libraries.
func TestSign_StandardWebhooksVector(t *testing.T) {
	got, err := Sign(
		"whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw",
		"msg_p5jXN8AQM9LWM0D4loKWxJek",
		1614265330,
		[]byte(`{"test": 2432232314}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
}

func TestSign_RawSecretAndBadBase64(t *testing.T) {
	if _, err := Sign("plain-secret", "id", 1, nil); err != nil {
		t.Fatalf("raw secret: %v", err)
	}
	if _, err := Sign("whsec_!!!", "id", 1, nil); err == nil {
		t.Fatal("expected error for invalid base64 secret")
	}
}

func TestSend_SignsAndCaptures(t *testing.T) {
	var gotHeaders http.Header
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	now := time.Unix(1614265330, 0)
	c := NewClient(Options{AllowPrivate: true, Now: func() time.Time { return now }})
	body := []byte(`{"test": 2432232314}`)
	resp, err := c.Send(context.Background(), Request{
		Method:    http.MethodPost,
		URL:       srv.URL,
		Headers:   map[string]string{"X-Custom": "yes"},
		Body:      body,
		MessageID: "msg_p5jXN8AQM9LWM0D4loKWxJek",
		Secret:    "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || resp.Body != `{"ok":true}` || resp.Headers["content-type"] != "application/json" {
		t.Fatalf("unexpected response %+v", resp)
	}
	if gotBody != string(body) || gotHeaders.Get("X-Custom") != "yes" {
		t.Fatalf("request not forwarded as configured: %q %v", gotBody, gotHeaders)
	}
	if gotHeaders.Get(HeaderID) != "msg_p5jXN8AQM9LWM0D4loKWxJek" ||
		gotHeaders.Get(HeaderTimestamp) != "1614265330" ||
		gotHeaders.Get(HeaderSignature) != "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=" {
		t.Fatalf("missing/incorrect signature headers: %v", gotHeaders)
	}
}

func TestSend_UnsignedHasNoSignatureHeaders(t *testing.T) {
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
	}))
	defer srv.Close()
	c := NewClient(Options{AllowPrivate: true})
	_, err := c.Send(context.Background(), Request{Method: http.MethodPost, URL: srv.URL, MessageID: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if gotHeaders.Get(HeaderSignature) != "" {
		t.Fatal("unsigned request carried a signature header")
	}
}

func TestSend_StatusClassification(t *testing.T) {
	cases := map[int]bool{500: true, 503: true, 429: true, 408: true, 400: false, 404: false, 410: false}
	for status, retryable := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		c := NewClient(Options{AllowPrivate: true})
		resp, err := c.Send(context.Background(), Request{Method: http.MethodPost, URL: srv.URL})
		srv.Close()
		var se *StatusError
		if !errors.As(err, &se) || resp.Status != status {
			t.Fatalf("%d: expected StatusError, got %v", status, err)
		}
		if IsRetryable(err) != retryable {
			t.Fatalf("%d: IsRetryable = %v, want %v", status, !retryable, retryable)
		}
	}
}

func TestSend_NetworkErrorIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	c := NewClient(Options{AllowPrivate: true})
	_, err := c.Send(context.Background(), Request{Method: http.MethodPost, URL: url})
	if err == nil || !IsRetryable(err) {
		t.Fatalf("expected retryable network error, got %v", err)
	}
}

func TestSend_BlocksPrivateByDefault(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	c := NewClient(Options{})
	_, err := c.Send(context.Background(), Request{Method: http.MethodPost, URL: srv.URL})
	if !errors.Is(err, ErrBlockedDestination) {
		t.Fatalf("expected ErrBlockedDestination, got %v", err)
	}
	if IsRetryable(err) {
		t.Fatal("blocked destination must not be retryable")
	}
	if hit {
		t.Fatal("request reached a loopback server")
	}
}

func TestSend_DoesNotFollowRedirectForPost(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("redirect target must not be called for POST")
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	c := NewClient(Options{AllowPrivate: true})
	resp, err := c.Send(context.Background(), Request{Method: http.MethodPost, URL: srv.URL, Body: []byte("x")})
	if resp.Status != http.StatusFound || IsRetryable(err) {
		t.Fatalf("expected non-retryable 302, got %d %v", resp.Status, err)
	}
}

func TestValidateURL(t *testing.T) {
	for _, bad := range []string{"ftp://x", "https://", "https://user:pw@example.com", "://"} {
		if _, err := ValidateURL(bad); err == nil {
			t.Errorf("ValidateURL(%q) = nil, want error", bad)
		}
	}
	if _, err := ValidateURL("https://example.com/hook?x=1"); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRedirect_RefusesEveryHTTPSDowngrade(t *testing.T) {
	mk := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// http://a -> https://b -> http://c: via is [a, b], the next request is c.
	err := checkRedirect(mk("http://c.example/"), []*http.Request{mk("http://a.example/"), mk("https://b.example/")})
	if err == nil || !strings.Contains(err.Error(), "https to http") {
		t.Fatalf("expected https->http refusal on the second hop, got %v", err)
	}
	// Upgrades and plain http chains stay allowed.
	if err = checkRedirect(mk("https://b.example/"), []*http.Request{mk("http://a.example/")}); err != nil {
		t.Fatalf("http->https must be allowed: %v", err)
	}
	if err = checkRedirect(mk("http://c.example/"), []*http.Request{mk("http://a.example/")}); err != nil {
		t.Fatalf("http->http must be allowed: %v", err)
	}
}

func TestSend_CrossHostRedirectDropsConfiguredHeaders(t *testing.T) {
	var got http.Header
	target := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer target.Close()
	// Same server reached through a different hostname = a different host.
	targetURL := strings.Replace(target.URL, "127.0.0.1", "localhost", 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetURL, http.StatusFound)
	}))
	defer srv.Close()

	c := NewClient(Options{AllowPrivate: true})
	_, err := c.Send(context.Background(), Request{
		Method: http.MethodGet, URL: srv.URL, MessageID: "m", Secret: "s",
		Headers: map[string]string{"X-Api-Key": "k"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("redirect target was not reached")
	}
	for _, h := range []string{"X-Api-Key", HeaderID, HeaderTimestamp, HeaderSignature} {
		if got.Get(h) != "" {
			t.Errorf("header %s leaked to another host", h)
		}
	}
	if got.Get("User-Agent") == "" {
		t.Error("User-Agent should be kept")
	}
}

func TestSend_SameHostRedirectKeepsHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			got = r.Header.Clone()
			return
		}
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer srv.Close()
	c := NewClient(Options{AllowPrivate: true})
	_, err := c.Send(context.Background(), Request{
		Method: http.MethodGet, URL: srv.URL, Headers: map[string]string{"X-Api-Key": "k"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Api-Key") != "k" {
		t.Fatalf("same-host redirect lost the configured header: %v", got)
	}
}

func TestIsPublic(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":                 true,
		"2606:4700:4700::1111":    true,
		"127.0.0.1":               false,
		"10.1.2.3":                false,
		"169.254.169.254":         false,
		"100.64.0.1":              false,
		"::1":                     false,
		"fe80::1":                 false,
		"fd00::1":                 false,
		"::ffff:169.254.169.254":  false,
		"64:ff9b::a9fe:a9fe":      false, // NAT64 -> 169.254.169.254
		"64:ff9b::7f00:1":         false, // NAT64 -> 127.0.0.1
		"64:ff9b::808:808":        true,  // NAT64 -> 8.8.8.8
		"64:ff9b:1::a9fe:a9fe":    false, // local-use NAT64
		"2002:a9fe:a9fe::1":       false, // 6to4 -> 169.254.169.254
		"2002:0808:0808::1":       true,  // 6to4 -> 8.8.8.8
		"2001:0:4136:e378:8000::": false, // Teredo
		"::a9fe:a9fe":             false, // IPv4-compatible
		"fec0::1":                 false, // site-local
	}
	for raw, want := range cases {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("bad test address %q", raw)
		}
		if got := isPublic(ip); got != want {
			t.Errorf("isPublic(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestSend_ErrorsDoNotLeakPathOrQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := srv.URL
	srv.Close() // connection refused
	c := NewClient(Options{AllowPrivate: true})
	_, err := c.Send(context.Background(), Request{
		Method: http.MethodPost, URL: base + "/hooks/SECRETPATH?token=SECRETQUERY",
	})
	if err == nil || !IsRetryable(err) {
		t.Fatalf("expected retryable transport error, got %v", err)
	}
	for _, leak := range []string{"SECRETPATH", "SECRETQUERY"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error leaks %q: %v", leak, err)
		}
	}

	blocked := NewClient(Options{})
	_, err = blocked.Send(context.Background(), Request{Method: http.MethodPost, URL: base + "/SECRETPATH"})
	if !errors.Is(err, ErrBlockedDestination) || strings.Contains(err.Error(), "SECRETPATH") {
		t.Fatalf("blocked error should keep its identity without the path: %v", err)
	}
}

func TestValidateURL_ErrorDoesNotEchoInput(t *testing.T) {
	_, err := ValidateURL("http://exa mple.com/SECRETPATH?token=SECRETQUERY")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error echoes the url: %v", err)
	}
}

func TestSend_StalledBodyIsAFailureNotSuccess(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("part"))
		w.(http.Flusher).Flush()
		<-done
	}))
	defer srv.Close()
	defer close(done)

	c := NewClient(Options{AllowPrivate: true})
	_, err := c.Send(context.Background(), Request{
		Method: http.MethodPost, URL: srv.URL, Timeout: 200 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected an error for a response whose body never completed")
	}
	if !IsRetryable(err) {
		t.Fatalf("body read failures are transient and must be retryable: %v", err)
	}
}

func TestSend_OversizedBodyIsTruncatedNotAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", MaxResponseBody+10)))
	}))
	defer srv.Close()
	c := NewClient(Options{AllowPrivate: true})
	resp, err := c.Send(context.Background(), Request{Method: http.MethodGet, URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Truncated || len(resp.Body) != MaxResponseBody {
		t.Fatalf("expected truncation to %d bytes, got truncated=%v len=%d",
			MaxResponseBody, resp.Truncated, len(resp.Body))
	}
}
