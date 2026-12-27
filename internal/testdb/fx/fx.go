// Package fx inserts test fixture rows through the sqlc Queries (db.WQ), never
// through the repositories under test.
//
// Rules: every function returns the inserted row; options default every NOT
// NULL column; parents are created on demand (fx.Asset without WorkspaceID
// creates a workspace); IDs are generated unless given. Failures call t.Fatalf.
//
// The API is capped at the entities tests actually need; add a function when a
// port needs one, not before.
package fx

import (
	"fmt"
	"testing"

	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"

	"github.com/google/uuid"
)

func id(given, prefix string) string {
	if given != "" {
		return given
	}
	return prefix + "_" + uuid.NewString()
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// WorkspaceOpts configures [Workspace].
type WorkspaceOpts struct {
	ID   string
	Name string // default "Test Workspace"
}

// Workspace inserts a workspace.
func Workspace(t testing.TB, d *db.DB, o WorkspaceOpts) dbgen.Workspace {
	t.Helper()
	row, err := d.WQ.CreateWorkspace(t.Context(), dbgen.CreateWorkspaceParams{
		ID:   id(o.ID, "ws"),
		Name: orDefault(o.Name, "Test Workspace"),
	})
	if err != nil {
		t.Fatalf("fx.Workspace: %v", err)
	}
	return row
}

// UserOpts configures [User].
type UserOpts struct {
	ID           string
	Email        string // default "<id>@example.com"
	PasswordHash string // default "x" (not a valid hash; do not log in with it)
	Name         string // default "Test User"
}

// User inserts a user.
func User(t testing.TB, d *db.DB, o UserOpts) dbgen.User {
	t.Helper()
	uid := id(o.ID, "usr")
	row, err := d.WQ.CreateUser(t.Context(), dbgen.CreateUserParams{
		ID:           uid,
		Email:        orDefault(o.Email, uid+"@example.com"),
		PasswordHash: orDefault(o.PasswordHash, "x"),
		Name:         orDefault(o.Name, "Test User"),
	})
	if err != nil {
		t.Fatalf("fx.User: %v", err)
	}
	return row
}

// ProjectOpts configures [Project].
type ProjectOpts struct {
	ID          string
	WorkspaceID string // created when empty
	Name        string // default "Test Project"
	Description *string
	Color       *string
}

// Project inserts a project.
func Project(t testing.TB, d *db.DB, o ProjectOpts) dbgen.Project {
	t.Helper()
	if o.WorkspaceID == "" {
		o.WorkspaceID = Workspace(t, d, WorkspaceOpts{}).ID
	}
	row, err := d.WQ.CreateProject(t.Context(), dbgen.CreateProjectParams{
		ID:          id(o.ID, "prj"),
		WorkspaceID: o.WorkspaceID,
		Name:        orDefault(o.Name, "Test Project"),
		Description: o.Description,
		Color:       o.Color,
	})
	if err != nil {
		t.Fatalf("fx.Project: %v", err)
	}
	return row
}

// FolderOpts configures [Folder].
type FolderOpts struct {
	ID          string
	WorkspaceID string // created (with the project) when empty
	ProjectID   string // created in WorkspaceID when empty; required if WorkspaceID is set
	ParentID    *string
	Name        string // default "Test Folder"
	Slug        *string
	Position    int64
}

// Folder inserts a folder.
func Folder(t testing.TB, d *db.DB, o FolderOpts) dbgen.Folder {
	t.Helper()
	switch {
	case o.ProjectID == "":
		p := Project(t, d, ProjectOpts{WorkspaceID: o.WorkspaceID})
		o.ProjectID, o.WorkspaceID = p.ID, p.WorkspaceID
	case o.WorkspaceID == "":
		t.Fatalf("fx.Folder: WorkspaceID is required when ProjectID is given")
	}
	row, err := d.WQ.CreateFolder(t.Context(), dbgen.CreateFolderParams{
		ID:          id(o.ID, "fld"),
		WorkspaceID: o.WorkspaceID,
		ProjectID:   o.ProjectID,
		ParentID:    o.ParentID,
		Name:        orDefault(o.Name, "Test Folder"),
		Slug:        o.Slug,
		Position:    o.Position,
	})
	if err != nil {
		t.Fatalf("fx.Folder: %v", err)
	}
	return row
}

// AssetOpts configures [Asset].
type AssetOpts struct {
	ID               string
	WorkspaceID      string // created when empty
	ProjectID        *string
	FolderID         *string
	OriginalFilename string // default "photo.jpg"
	StorageKey       string // default "<workspace>/<id>/original/<filename>"
	MimeType         string // default "image/jpeg"
	Size             int64
	Width, Height    *int64
	Metadata         *string
	// ThumbnailContentType defaults to "image/jpeg", the column default: a
	// thumbnail is an image whatever the asset's own MimeType is.
	ThumbnailContentType string
}

// Asset inserts an asset row (no version; see [Version]).
func Asset(t testing.TB, d *db.DB, o AssetOpts) dbgen.Asset {
	t.Helper()
	if o.WorkspaceID == "" {
		o.WorkspaceID = Workspace(t, d, WorkspaceOpts{}).ID
	}
	aid := id(o.ID, "ast")
	filename := orDefault(o.OriginalFilename, "photo.jpg")
	row, err := d.WQ.CreateAsset(t.Context(), dbgen.CreateAssetParams{
		ID:                   aid,
		WorkspaceID:          o.WorkspaceID,
		ProjectID:            o.ProjectID,
		FolderID:             o.FolderID,
		OriginalFilename:     filename,
		StorageKey:           orDefault(o.StorageKey, o.WorkspaceID+"/"+aid+"/original/"+filename),
		MimeType:             orDefault(o.MimeType, "image/jpeg"),
		Size:                 o.Size,
		Width:                o.Width,
		Height:               o.Height,
		ThumbnailContentType: orDefault(o.ThumbnailContentType, "image/jpeg"),
		Metadata:             o.Metadata,
	})
	if err != nil {
		t.Fatalf("fx.Asset: %v", err)
	}
	return row
}

// VersionOpts configures [Version].
type VersionOpts struct {
	ID          string
	AssetID     string // created when empty
	WorkspaceID string // taken from the asset; required when AssetID is given
	VersionNum  int64  // default 1
	StorageKey  string // default "<workspace>/<asset>/v<num>/file"
	ContentHash string // default: the version ID
	MimeType    string // default "image/jpeg"
	Size        int64
	NotCurrent  bool // versions are current by default
	CreatedBy   *string
}

// Version inserts an asset version.
func Version(t testing.TB, d *db.DB, o VersionOpts) dbgen.AssetVersion {
	t.Helper()
	switch {
	case o.AssetID == "":
		a := Asset(t, d, AssetOpts{WorkspaceID: o.WorkspaceID})
		o.AssetID, o.WorkspaceID = a.ID, a.WorkspaceID
	case o.WorkspaceID == "":
		t.Fatalf("fx.Version: WorkspaceID is required when AssetID is given")
	}
	vid := id(o.ID, "ver")
	num := o.VersionNum
	if num == 0 {
		num = 1
	}
	var current int64 = 1
	if o.NotCurrent {
		current = 0
	}
	row, err := d.WQ.CreateAssetVersion(t.Context(), dbgen.CreateAssetVersionParams{
		ID:          vid,
		AssetID:     o.AssetID,
		WorkspaceID: o.WorkspaceID,
		VersionNum:  num,
		StorageKey:  orDefault(o.StorageKey, fmt.Sprintf("%s/%s/v%d/file", o.WorkspaceID, o.AssetID, num)),
		ContentHash: orDefault(o.ContentHash, vid),
		MimeType:    orDefault(o.MimeType, "image/jpeg"),
		Size:        o.Size,
		CreatedBy:   o.CreatedBy,
		IsCurrent:   current,
	})
	if err != nil {
		t.Fatalf("fx.Version: %v", err)
	}
	return row
}

// VariantOpts configures [Variant].
type VariantOpts struct {
	ID              string
	VersionID       string // created (with its asset) when empty
	WorkspaceID     string // taken from the version; required when VersionID is given
	Type            string // default "image_resize"
	StorageKey      string // default "<workspace>/variants/<id>"
	TransformParams *string
	Status          string // default "ready"
	ContentHash     string // default: the variant ID
}

// Variant inserts a variant of an asset version.
func Variant(t testing.TB, d *db.DB, o VariantOpts) dbgen.Variant {
	t.Helper()
	switch {
	case o.VersionID == "":
		v := Version(t, d, VersionOpts{WorkspaceID: o.WorkspaceID})
		o.VersionID, o.WorkspaceID = v.ID, v.WorkspaceID
	case o.WorkspaceID == "":
		t.Fatalf("fx.Variant: WorkspaceID is required when VersionID is given")
	}
	vid := id(o.ID, "var")
	row, err := d.WQ.CreateVariant(t.Context(), dbgen.CreateVariantParams{
		ID:              vid,
		WorkspaceID:     o.WorkspaceID,
		AssetVersionID:  o.VersionID,
		Type:            orDefault(o.Type, "image_resize"),
		StorageKey:      orDefault(o.StorageKey, o.WorkspaceID+"/variants/"+vid),
		TransformParams: o.TransformParams,
		Status:          orDefault(o.Status, "ready"),
		ContentHash:     orDefault(o.ContentHash, vid),
	})
	if err != nil {
		t.Fatalf("fx.Variant: %v", err)
	}
	return row
}
