// Package publish pushes Damask assets into external CMS media libraries.
//
// Exports (internal/export) write file archives to storage destinations.
// Publishing is object-oriented instead: each asset becomes one remote media
// item, the remote id is remembered, and later runs only create, update or
// delete what changed (see Plan).
package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
)

// ErrUnauthorized is returned (wrapped) by connectors when the remote rejects
// the credentials. Runs abort on it instead of failing item by item.
var ErrUnauthorized = errors.New("publish: remote rejected credentials")

// ErrInvalidConfig is returned (wrapped) when a target config cannot be parsed
// or fails validation before any network call.
var ErrInvalidConfig = errors.New("publish: invalid target config")

// Media is the file to upload.
type Media struct {
	Filename string
	MimeType string
	Size     int64
	Open     func(ctx context.Context) (io.ReadCloser, error)
}

// Meta is the descriptive metadata pushed alongside a media item. Fields are
// only sent when the target maps them to a Damask field (non-nil); a mapped
// field whose value is empty is sent as "" so clearing it in Damask clears it
// remotely, while unmapped fields are left alone so edits made directly in
// the CMS survive syncs.
type Meta struct {
	Title       *string `json:"title,omitempty"`
	AltText     *string `json:"alt_text,omitempty"`
	Caption     *string `json:"caption,omitempty"`
	Description *string `json:"description,omitempty"`
}

// MetaFields lists the keys accepted in a target's field map.
var MetaFields = []string{"title", "alt_text", "caption", "description"}

// Remote identifies a media item in the target system.
type Remote struct {
	ID  string
	URL string
}

// Connector talks to one configured remote system.
type Connector interface {
	// Validate checks connectivity and that the credentials may upload media.
	// It must not leave side effects.
	Validate(ctx context.Context) error
	// Create uploads a new media item and applies meta.
	Create(ctx context.Context, m Media, meta Meta) (Remote, error)
	// UpdateMeta replaces the metadata of an existing media item.
	UpdateMeta(ctx context.Context, remoteID string, meta Meta) error
	// Delete removes a media item. Deleting an item that no longer exists
	// must succeed.
	Delete(ctx context.Context, remoteID string) error
}

// Factory builds Connectors for one target type.
type Factory interface {
	// New builds a connector from the decrypted config JSON.
	New(configJSON []byte) (Connector, error)
	// Describe returns the non-secret parts of a config (e.g. site URL and
	// username) for display. It must never return credentials.
	Describe(configJSON []byte) (map[string]string, error)
	// Destination returns a normalised identifier of the remote system the
	// config points at (e.g. the site URL). Stored credentials are never
	// reused for a different destination, and published-item mappings are
	// only meaningful for the destination they were created on.
	Destination(configJSON []byte) (string, error)
}

// Registry maps a target type (e.g. "wordpress") to its Factory.
type Registry map[string]Factory

// Lookup returns the factory for targetType or an ErrInvalidConfig error.
func (r Registry) Lookup(targetType string) (Factory, error) {
	f, ok := r[targetType]
	if !ok {
		return nil, fmt.Errorf("%w: unknown target type %q", ErrInvalidConfig, targetType)
	}
	return f, nil
}

// Types returns the registered target types, sorted.
func (r Registry) Types() []string {
	out := make([]string, 0, len(r))
	for t := range r {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// MetaHash returns a stable fingerprint of meta, used to detect changes.
func MetaHash(meta Meta) string {
	b, _ := json.Marshal(meta) //nolint:errchkjson // struct of strings always marshals
	return hashHex(b)
}
