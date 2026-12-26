// Package webhook sends outbound HTTP requests on behalf of workflows, with
// optional Standard Webhooks (https://www.standardwebhooks.com) HMAC signing
// and a dialer that refuses private, loopback and link-local destinations.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// HeaderID is the Standard Webhooks message id header (canonical form;
	// HTTP header names are case-insensitive).
	HeaderID = "Webhook-Id"
	// HeaderTimestamp is the Standard Webhooks unix-seconds timestamp header.
	HeaderTimestamp = "Webhook-Timestamp"
	// HeaderSignature is the Standard Webhooks signature header.
	HeaderSignature = "Webhook-Signature"

	// secretPrefix marks a base64-encoded secret, as issued by Standard
	// Webhooks tooling. Secrets without it are used as raw bytes.
	secretPrefix = "whsec_"

	// MaxResponseBody bounds how much of the response body is read and kept.
	MaxResponseBody = 64 << 10
	// MaxRequestBody bounds the outbound body size.
	MaxRequestBody = 1 << 20

	DefaultTimeout = 30 * time.Second
	MaxTimeout     = 2 * time.Minute

	maxRedirects = 5
	userAgent    = "Damask-Webhooks/1.0"

	schemeHTTP  = "http"
	schemeHTTPS = "https"

	dialTimeout         = 10 * time.Second
	keepAlive           = 30 * time.Second
	tlsHandshakeTimeout = 10 * time.Second
	idleConnTimeout     = 90 * time.Second
	maxIdleConns        = 20
)

// ErrBlockedDestination is returned when the target resolves to an address
// outbound requests are not allowed to reach.
var ErrBlockedDestination = errors.New("webhook: destination address is not allowed")

// Request is a fully rendered outbound request.
type Request struct {
	Method    string
	URL       string
	Headers   map[string]string
	Body      []byte
	MessageID string // stable across retries; sent as webhook-id when signing
	Secret    string // empty = unsigned
	Timeout   time.Duration
}

// Response is the captured result of a request.
type Response struct {
	Status     int
	Headers    map[string]string
	Body       string
	Truncated  bool
	DurationMS int64
}

// StatusError reports a non-2xx response. Retryable is true for 408, 429
// and 5xx; other statuses will not succeed on a re-send.
type StatusError struct {
	Response  Response
	Retryable bool
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("webhook: endpoint responded with HTTP %d", e.Response.Status)
}

// Sign returns the Standard Webhooks signature header value
// ("v1,<base64 HMAC-SHA256>") for id.timestamp.body.
func Sign(secret, msgID string, ts int64, body []byte) (string, error) {
	key, err := secretKey(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msgID))
	mac.Write([]byte{'.'})
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

func secretKey(secret string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(secret, secretPrefix); ok {
		key, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return nil, fmt.Errorf("webhook: secret has %q prefix but is not valid base64: %w", secretPrefix, err)
		}
		return key, nil
	}
	return []byte(secret), nil
}

// ValidateURL checks the URL shape (scheme, host, no credentials). It does not
// resolve the host; address filtering happens at dial time.
func ValidateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// url.Error quotes the whole input, which may hold a token.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("webhook: invalid url: %w", err)
	}
	if u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS {
		return nil, errors.New("webhook: url scheme must be http or https")
	}
	if u.Hostname() == "" {
		return nil, errors.New("webhook: url must include a host")
	}
	if u.User != nil {
		return nil, errors.New("webhook: url must not contain credentials; use an Authorization header")
	}
	return u, nil
}

// Client sends webhook requests.
type Client struct {
	http *http.Client
	now  func() time.Time
}

// Options configures a Client.
type Options struct {
	// AllowPrivate permits loopback, private, link-local and other
	// non-public destinations. Off by default to prevent SSRF.
	AllowPrivate bool
	// Transport overrides the HTTP transport (tests). When set, address
	// filtering is the caller's responsibility.
	Transport http.RoundTripper
	Now       func() time.Time
}

// NewClient returns a Client. Per-request timeouts come from Request.Timeout.
func NewClient(opts Options) *Client {
	transport := opts.Transport
	if transport == nil {
		dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: keepAlive}
		if !opts.AllowPrivate {
			dialer.Control = denyNonPublic
		}
		transport = &http.Transport{
			Proxy:                 nil, // a proxy would bypass the dial-time address check
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          maxIdleConns,
			IdleConnTimeout:       idleConnTimeout,
			TLSHandshakeTimeout:   tlsHandshakeTimeout,
			ResponseHeaderTimeout: MaxTimeout,
		}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Client{
		http: &http.Client{Transport: transport, CheckRedirect: checkRedirect},
		now:  now,
	}
}

// checkRedirect follows GET/HEAD redirects only: net/http rewrites other
// methods to GET on 301-303, which would silently drop the payload. Redirects
// to another host are followed without the configured request headers.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if m := via[0].Method; m != http.MethodGet && m != http.MethodHead {
		return http.ErrUseLastResponse
	}
	if len(via) >= maxRedirects {
		return errors.New("webhook: too many redirects")
	}
	// Compare with the previous hop, not the original request: an
	// http -> https -> http chain must not end up in plaintext.
	if prev := via[len(via)-1]; prev.URL.Scheme == schemeHTTPS && req.URL.Scheme != schemeHTTPS {
		return errors.New("webhook: refusing redirect from https to http")
	}
	// net/http only drops Authorization/Cookie/WWW-Authenticate on a
	// cross-host redirect; configured headers such as X-API-Key and the
	// signature headers would otherwise reach whoever the endpoint points to.
	if !strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname()) {
		for name := range req.Header {
			if !strings.EqualFold(name, "User-Agent") {
				req.Header.Del(name)
			}
		}
	}
	return nil
}

// denyNonPublic runs after DNS resolution with the concrete IP being dialed,
// so it also covers DNS-rebinding and redirect targets.
func denyNonPublic(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !isPublic(ip) {
		return fmt.Errorf("%w: %s", ErrBlockedDestination, host)
	}
	return nil
}

// cgnat is the RFC 6598 shared address space (100.64.0.0/10).
var cgnat = mustCIDR("100.64.0.0/10")

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// Address ranges that embed or tunnel an IPv4 destination. Which IPv4 address
// is reached depends on host translator routing, so each one is decoded or
// refused rather than treated as a plain public IPv6 address.
var (
	nat64WellKnown = mustCIDR("64:ff9b::/96")   // RFC 6052: IPv4 in the last 32 bits
	nat64LocalUse  = mustCIDR("64:ff9b:1::/48") // RFC 8215: layout depends on prefix length
	sixToFour      = mustCIDR("2002::/16")      // RFC 3056: IPv4 in bits 16-47
	teredo         = mustCIDR("2001::/32")      // RFC 4380: tunnelled, server-mediated
	ipv4Compatible = mustCIDR("::/96")          // RFC 4291, deprecated
	siteLocal      = mustCIDR("fec0::/10")      // RFC 3879, deprecated
)

func isPublic(ip net.IP) bool {
	if ip.To4() == nil {
		switch {
		case nat64WellKnown.Contains(ip):
			return isPublic(net.IP(ip.To16()[12:16]))
		case sixToFour.Contains(ip):
			return isPublic(net.IP(ip.To16()[2:6]))
		case nat64LocalUse.Contains(ip), teredo.Contains(ip), ipv4Compatible.Contains(ip), siteLocal.Contains(ip):
			return false
		}
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && (cgnat.Contains(v4) || v4[0] == 0 || v4.Equal(net.IPv4bcast)) {
		return false
	}
	return true
}

// Send performs the request once. Transport errors and retryable statuses are
// returned as-is so the caller (the job queue) can retry; a non-retryable
// status yields a *StatusError with Retryable=false.
func (c *Client) Send(ctx context.Context, r Request) (Response, error) {
	if _, err := ValidateURL(r.URL); err != nil {
		return Response{}, err
	}
	if len(r.Body) > MaxRequestBody {
		return Response{}, fmt.Errorf("webhook: request body exceeds %d bytes", MaxRequestBody)
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	timeout = min(timeout, MaxTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body io.Reader
	if len(r.Body) > 0 {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, body)
	if err != nil {
		return Response{}, fmt.Errorf("webhook: build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	if r.Secret != "" {
		ts := c.now().Unix()
		sig, signErr := Sign(r.Secret, r.MessageID, ts, r.Body)
		if signErr != nil {
			return Response{}, signErr
		}
		req.Header.Set(HeaderID, r.MessageID)
		req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
		req.Header.Set(HeaderSignature, sig)
	}

	start := c.now()
	resp, err := c.http.Do(req)
	if err != nil {
		return Response{}, newTransportError(r.Method, req.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	// Hitting the size cap is not an error (the body is truncated below); a
	// failed read is: headers can arrive and the body then stall or be cut
	// off, and a partial response must not be reported as success.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBody+1))
	if readErr != nil {
		return Response{}, newTransportError(r.Method, req.URL, fmt.Errorf("reading response body: %w", readErr))
	}
	out := Response{
		Status:     resp.StatusCode,
		Headers:    make(map[string]string, len(resp.Header)),
		DurationMS: c.now().Sub(start).Milliseconds(),
	}
	if len(raw) > MaxResponseBody {
		raw = raw[:MaxResponseBody]
		out.Truncated = true
	}
	out.Body = string(raw)
	for k := range resp.Header {
		out.Headers[strings.ToLower(k)] = resp.Header.Get(k)
	}

	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return out, nil
	}
	retryable := resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode >= http.StatusInternalServerError
	return out, &StatusError{Response: out, Retryable: retryable}
}

// IsRetryable reports whether a Send error may succeed on a later attempt.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrBlockedDestination) {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Retryable
	}
	var te *transportError
	if errors.As(err, &te) {
		return true // network / timeout
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// transportError is a failure to complete the HTTP exchange (dial, TLS,
// timeout, redirect policy). Its text names only scheme and host: both
// url.Error and URL.Redacted() quote the full path and query, which
// commonly carry endpoint tokens and would otherwise end up in logs, job
// errors and the persisted workflow run context.
type transportError struct {
	msg string
	err error
}

func (e *transportError) Error() string { return e.msg }
func (e *transportError) Unwrap() error { return e.err }

func newTransportError(method string, u *url.URL, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return &transportError{
		msg: fmt.Sprintf("webhook: %s %s://%s: %v", method, u.Scheme, u.Host, err),
		err: err,
	}
}
