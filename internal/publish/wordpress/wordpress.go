// Package wordpress publishes media to a WordPress site through the core
// REST API (/wp-json/wp/v2/media), authenticated with an Application
// Password. No WordPress plugin is required.
package wordpress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"damask/server/internal/publish"
)

const (
	// TargetType is the publish target type handled by this package.
	TargetType = "wordpress"

	defaultTimeout   = 10 * time.Minute // large uploads over slow links
	schemeHTTPS      = "https"
	maxErrorBodySize = 64 << 10
)

// Config is the decrypted target config.
type Config struct {
	// SiteURL is the WordPress site root, e.g. https://example.com or
	// https://example.com/blog. The REST API is expected at {SiteURL}/wp-json/.
	SiteURL string `json:"site_url"`
	// Username is the WordPress user owning the Application Password.
	Username string `json:"username"`
	// ApplicationPassword is generated in WordPress under Users → Profile.
	ApplicationPassword string `json:"application_password"`
}

func parseConfig(raw []byte) (Config, *url.URL, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, nil, fmt.Errorf("%w: %w", publish.ErrInvalidConfig, err)
	}
	c.SiteURL = strings.TrimRight(strings.TrimSpace(c.SiteURL), "/")
	c.Username = strings.TrimSpace(c.Username)
	// WordPress displays application passwords in groups of four separated
	// by spaces; it accepts them with or without the spaces.
	c.ApplicationPassword = strings.TrimSpace(c.ApplicationPassword)
	u, err := url.Parse(c.SiteURL)
	if err != nil || (u.Scheme != schemeHTTPS && u.Scheme != "http") || u.Host == "" {
		return c, nil, fmt.Errorf("%w: site_url must be an absolute http(s) URL", publish.ErrInvalidConfig)
	}
	// The Application Password travels in a Basic Auth header, so plain HTTP
	// is only accepted where it cannot leave the machine (local development).
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return c, nil, fmt.Errorf("%w: site_url must use https", publish.ErrInvalidConfig)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, nil, fmt.Errorf(
			"%w: site_url must not contain credentials, a query or a fragment",
			publish.ErrInvalidConfig,
		)
	}
	if c.Username == "" || c.ApplicationPassword == "" {
		return c, nil, fmt.Errorf("%w: username and application_password are required", publish.ErrInvalidConfig)
	}
	return c, u, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// checkRedirect is the redirect policy of every connector client.
//
// Mutations (POST, DELETE) are never followed: net/http re-issues them as a
// GET on 301/302/303, and a 2xx answer to that read would be taken as
// confirmation of a change WordPress never applied. Returning
// ErrUseLastResponse hands the 3xx back to do(), which rejects it.
//
// Reads may follow redirects, but never from https to http, which would
// resend the Basic Auth credentials in clear text. (net/http already drops
// the Authorization header on redirects to another host.)
func checkRedirect(req *http.Request, via []*http.Request) error {
	const maxRedirects = 10
	if m := via[0].Method; m != http.MethodGet && m != http.MethodHead {
		return http.ErrUseLastResponse
	}
	if len(via) >= maxRedirects {
		return errors.New("wordpress: too many redirects")
	}
	if via[0].URL.Scheme == schemeHTTPS && req.URL.Scheme != schemeHTTPS {
		return fmt.Errorf("wordpress: refusing redirect from https to %s", req.URL.Scheme)
	}
	return nil
}

// Factory builds WordPress connectors. The zero value uses a default HTTP client.
type Factory struct {
	// Client overrides the HTTP client (tests). Nil uses a client with a
	// generous timeout suitable for media uploads.
	Client *http.Client
}

// New implements publish.Factory.
func (f Factory) New(configJSON []byte) (publish.Connector, error) {
	cfg, u, err := parseConfig(configJSON)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: defaultTimeout}
	if f.Client != nil {
		client = new(http.Client)
		*client = *f.Client // copy: never mutate the caller's client
	}
	// The redirect policy guards credentials and mutation confirmation, so it
	// applies to injected clients too.
	client.CheckRedirect = checkRedirect
	return &connector{cfg: cfg, base: u, client: client}, nil
}

// Describe implements publish.Factory. It never returns the password.
func (Factory) Describe(configJSON []byte) (map[string]string, error) {
	cfg, _, err := parseConfig(configJSON)
	if err != nil {
		return nil, err
	}
	return map[string]string{"site_url": cfg.SiteURL, "username": cfg.Username}, nil
}

// Destination implements publish.Factory: the normalised site URL.
func (Factory) Destination(configJSON []byte) (string, error) {
	_, u, err := parseConfig(configJSON)
	if err != nil {
		return "", err
	}
	return strings.ToLower(u.Scheme+"://"+u.Host) + strings.TrimRight(u.Path, "/"), nil
}

type connector struct {
	cfg    Config
	base   *url.URL
	client *http.Client
}

// mediaResponse is the subset of the WP media object we use.
type mediaResponse struct {
	ID        int64  `json:"id"`
	SourceURL string `json:"source_url"`
}

// wpError is the WP REST error envelope.
type wpError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (c *connector) endpoint(path string, query url.Values) string {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + "/wp-json/wp/v2/" + strings.TrimLeft(path, "/")
	if query != nil {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

func (c *connector) do(req *http.Request, out any) error {
	req.SetBasicAuth(c.cfg.Username, c.cfg.ApplicationPassword)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("wordpress: %s %s: %w", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()

	// Only 2xx confirms the change. A terminal 3xx (e.g. 302 without
	// Location, which net/http returns as-is) must not count as success, or
	// callers would record metadata or deletions WordPress never applied.
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return responseError(req, resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body) // drain for connection reuse
		return nil
	}
	if callErr := json.NewDecoder(resp.Body).Decode(out); callErr != nil {
		return fmt.Errorf("wordpress: decode %s response: %w", req.URL.Path, callErr)
	}
	return nil
}

// StatusError is a non-2xx WordPress response. Message and Code come from
// WordPress's error envelope and are usually actionable, e.g. "Sorry, you are
// not allowed to upload this file type." (rest_upload_sideload_error).
type StatusError struct {
	Method string
	Path   string
	Status int
	Code   string
	Msg    string
}

func (e *StatusError) Error() string {
	s := fmt.Sprintf("wordpress: %s %s: %d %s", e.Method, e.Path, e.Status, e.Msg)
	if e.Code != "" {
		s += " (" + e.Code + ")"
	}
	return s
}

func responseError(req *http.Request, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
	var e wpError
	_ = json.Unmarshal(body, &e) // a non-JSON error page just yields empty fields
	se := &StatusError{
		Method: req.Method,
		Path:   req.URL.Path,
		Status: resp.StatusCode,
		Code:   e.Code,
		Msg:    strings.TrimSpace(e.Message),
	}
	if se.Msg == "" {
		se.Msg = http.StatusText(resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized ||
		(resp.StatusCode == http.StatusForbidden && strings.HasPrefix(e.Code, "rest_cannot")) {
		return fmt.Errorf("%w: %w", publish.ErrUnauthorized, se)
	}
	return se
}

// Validate checks that the credentials authenticate and can upload files.
func (c *connector) Validate(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.endpoint("users/me", url.Values{"context": {"edit"}}), nil)
	if err != nil {
		return fmt.Errorf("wordpress: build request: %w", err)
	}
	var me struct {
		Capabilities map[string]bool `json:"capabilities"`
	}
	if callErr := c.do(req, &me); callErr != nil {
		return callErr
	}
	if !me.Capabilities["upload_files"] {
		return fmt.Errorf("%w: wordpress user %q cannot upload files", publish.ErrUnauthorized, c.cfg.Username)
	}
	return nil
}

// Create uploads the file as a new attachment, then sets its metadata.
func (c *connector) Create(ctx context.Context, m publish.Media, meta publish.Meta) (publish.Remote, error) {
	rc, err := m.Open(ctx)
	if err != nil {
		return publish.Remote{}, fmt.Errorf("wordpress: open media: %w", err)
	}
	defer rc.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("media", nil), rc)
	if err != nil {
		return publish.Remote{}, fmt.Errorf("wordpress: build request: %w", err)
	}
	if m.Size > 0 {
		req.ContentLength = m.Size
	}
	contentType := m.MimeType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": m.Filename}))

	var created mediaResponse
	if callErr := c.do(req, &created); callErr != nil {
		return publish.Remote{}, callErr
	}
	remote := publish.Remote{ID: strconv.FormatInt(created.ID, 10), URL: created.SourceURL}
	if callErr := c.UpdateMeta(ctx, remote.ID, meta); callErr != nil {
		// The file is uploaded; report the remote so the caller can record it
		// and retry the metadata on the next run.
		return remote, fmt.Errorf("wordpress: set metadata on media %s: %w", remote.ID, callErr)
	}
	return remote, nil
}

// UpdateMeta sets title, alt text, caption and description on an attachment.
func (c *connector) UpdateMeta(ctx context.Context, remoteID string, meta publish.Meta) error {
	if _, err := strconv.ParseInt(remoteID, 10, 64); err != nil {
		return fmt.Errorf("wordpress: invalid media id %q", remoteID)
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("wordpress: encode metadata: %w", err)
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.endpoint("media/"+remoteID, nil),
		bytes.NewReader(body),
	)
	if err != nil {
		return fmt.Errorf("wordpress: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, nil)
}

// Delete permanently deletes an attachment (media does not support trash).
// A 404 means it is already gone, which is success.
func (c *connector) Delete(ctx context.Context, remoteID string) error {
	if _, err := strconv.ParseInt(remoteID, 10, 64); err != nil {
		return fmt.Errorf("wordpress: invalid media id %q", remoteID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		c.endpoint("media/"+remoteID, url.Values{"force": {"true"}}), nil)
	if err != nil {
		return fmt.Errorf("wordpress: build request: %w", err)
	}
	err = c.do(req, nil)
	var se *StatusError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return nil
	}
	return err
}
