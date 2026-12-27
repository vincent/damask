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
	"time"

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
	// DuplicateDetectionMode is "off", "warn" or "block"; default is the
	// column default, "warn".
	DuplicateDetectionMode string
	// VersionRetentionCount is the version_retention_count column; zero keeps
	// the column default (0, keep all).
	VersionRetentionCount int64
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
	if o.DuplicateDetectionMode != "" {
		err = d.WQ.UpdateWorkspaceDuplicateDetectionMode(t.Context(), dbgen.UpdateWorkspaceDuplicateDetectionModeParams{
			DuplicateDetectionMode: o.DuplicateDetectionMode,
			ID:                     row.ID,
		})
		if err != nil {
			t.Fatalf("fx.Workspace: set duplicate detection mode: %v", err)
		}
		row.DuplicateDetectionMode = o.DuplicateDetectionMode
	}
	if o.VersionRetentionCount != 0 {
		_, err = d.Writer.ExecContext(t.Context(),
			`UPDATE workspaces SET version_retention_count = ? WHERE id = ?`, o.VersionRetentionCount, row.ID)
		if err != nil {
			t.Fatalf("fx.Workspace: set version retention count: %v", err)
		}
		row.VersionRetentionCount = o.VersionRetentionCount
	}
	return row
}

// UserOpts configures [User].
type UserOpts struct {
	ID           string
	Email        string // default "<id>@example.com"
	PasswordHash string // default "x" (not a valid hash; do not log in with it)
	Name         string // default "Test User"

	// AuthMethods is the JSON auth_methods column; the schema default
	// (`["password"]`) applies when empty.
	AuthMethods      string
	PendingEmail     *string
	AvatarStorageKey *string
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
	if o.AuthMethods == "" && o.PendingEmail == nil && o.AvatarStorageKey == nil {
		return row
	}
	// CreateUser only sets the core columns; apply the optional ones directly.
	_, err = d.Writer.ExecContext(t.Context(),
		`UPDATE users SET auth_methods = COALESCE(NULLIF(?, ''), auth_methods), pending_email = ?, `+
			`avatar_storage_key = ? WHERE id = ?`,
		o.AuthMethods, o.PendingEmail, o.AvatarStorageKey, uid)
	if err != nil {
		t.Fatalf("fx.User options: %v", err)
	}
	row, err = d.WQ.GetUserByID(t.Context(), uid)
	if err != nil {
		t.Fatalf("fx.User reload: %v", err)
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
	Deleted     bool // soft-deleted (deleted_at set)
	NotCurrent  bool // versions are current by default: the asset's current_version_id points at them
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
	if o.Deleted {
		if err = d.WQ.SoftDeleteVersion(t.Context(), vid); err != nil {
			t.Fatalf("fx.Version: soft delete: %v", err)
		}
	}
	if !o.NotCurrent {
		err = d.WQ.UpdateAssetCurrentVersion(t.Context(), dbgen.UpdateAssetCurrentVersionParams{
			CurrentVersionID: &vid,
			ID:               o.AssetID,
		})
		if err != nil {
			t.Fatalf("fx.Version: point asset at current version: %v", err)
		}
	}
	return row
}

// VariantOpts configures [Variant].
type VariantOpts struct {
	ID              string
	VersionID       string // created (with its asset) when empty
	WorkspaceID     string // taken from the version; required when VersionID is given
	Type            string // default "image_resize"
	StorageKey      string // default "<workspace>/variants/<id>", empty for status "pending"
	TransformParams *string
	Status          string // default "ready"
	ContentHash     string // default: the variant ID
	Size            *int64
	Title           *string
	IsShared        bool
	// ThumbnailKey, when set, also sets the thumbnail (content type
	// ThumbnailContentType, default "image/jpeg").
	ThumbnailKey         *string
	ThumbnailContentType string
	// CreatedAt overrides created_at for tests that depend on listing order;
	// the default is the insert time. The column has one-second resolution,
	// like every value production writes (datetime('now')), so sub-second
	// differences are truncated: space rows at least one second apart.
	CreatedAt time.Time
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
	status := orDefault(o.Status, "ready")
	storageKey := o.StorageKey
	if storageKey == "" && status != "pending" {
		storageKey = o.WorkspaceID + "/variants/" + vid
	}
	var shared int64
	if o.IsShared {
		shared = 1
	}
	row, err := d.WQ.CreateVariantFull(t.Context(), dbgen.CreateVariantFullParams{
		ID:              vid,
		WorkspaceID:     o.WorkspaceID,
		AssetVersionID:  o.VersionID,
		Type:            orDefault(o.Type, "image_resize"),
		StorageKey:      storageKey,
		TransformParams: o.TransformParams,
		Size:            o.Size,
		Status:          status,
		Title:           o.Title,
		IsShared:        shared,
		ContentHash:     orDefault(o.ContentHash, vid),
	})
	if err != nil {
		t.Fatalf("fx.Variant: %v", err)
	}
	if o.ThumbnailKey != nil {
		err = d.WQ.SetVariantThumbnail(t.Context(), dbgen.SetVariantThumbnailParams{
			ThumbnailKey:         o.ThumbnailKey,
			ThumbnailContentType: orDefault(o.ThumbnailContentType, "image/jpeg"),
			ID:                   vid,
		})
		if err != nil {
			t.Fatalf("fx.Variant: set thumbnail: %v", err)
		}
		row.ThumbnailKey, row.ThumbnailContentType = o.ThumbnailKey, orDefault(o.ThumbnailContentType, "image/jpeg")
	}
	if !o.CreatedAt.IsZero() {
		_, err = d.Writer.ExecContext(t.Context(),
			`UPDATE variants SET created_at = ? WHERE id = ?`, o.CreatedAt.UTC().Format("2006-01-02 15:04:05"), vid)
		if err != nil {
			t.Fatalf("fx.Variant: set created_at: %v", err)
		}
		row.CreatedAt = o.CreatedAt
	}
	return row
}

// WorkflowOpts configures [Workflow].
type WorkflowOpts struct {
	ID                   string
	WorkspaceID          string // created when empty
	Name                 string // default "Test Workflow"
	Disabled             bool   // workflows are enabled by default
	TriggerType          string // default "trigger.manual"
	TriggerConfig        string // default "{}"
	Graph                string // default: a lone manual trigger
	NotifyOnFailureEmail string
	CreatedBy            string // a user is created when empty
}

// Workflow inserts a workflow. The workflow repository writes raw SQL rather
// than sqlc queries, so this does too.
func Workflow(t testing.TB, d *db.DB, o WorkflowOpts) WorkflowRow {
	t.Helper()
	if o.WorkspaceID == "" {
		o.WorkspaceID = Workspace(t, d, WorkspaceOpts{}).ID
	}
	if o.CreatedBy == "" {
		o.CreatedBy = User(t, d, UserOpts{}).ID
	}
	wid := id(o.ID, "wf")
	enabled := 1
	if o.Disabled {
		enabled = 0
	}
	row := WorkflowRow{
		ID:          wid,
		WorkspaceID: o.WorkspaceID,
		Name:        orDefault(o.Name, "Test Workflow"),
		TriggerType: orDefault(o.TriggerType, "trigger.manual"),
		Graph: orDefault(o.Graph,
			`{"nodes":[{"id":"trigger","type":"trigger.manual","config":{}}],"edges":[]}`),
	}
	_, err := d.Writer.ExecContext(t.Context(),
		`INSERT INTO workflows (id, workspace_id, name, enabled, trigger_type, trigger_config, graph, `+
			`notify_on_failure_email, created_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.ID, row.WorkspaceID, row.Name, enabled, row.TriggerType, orDefault(o.TriggerConfig, "{}"),
		row.Graph, o.NotifyOnFailureEmail, o.CreatedBy)
	if err != nil {
		t.Fatalf("fx.Workflow: %v", err)
	}
	return row
}

// WorkflowRow is the subset of a workflow row [Workflow] returns.
type WorkflowRow struct {
	ID, WorkspaceID, Name, TriggerType, Graph string
}

// WorkflowRunOpts configures [WorkflowRun].
type WorkflowRunOpts struct {
	ID          string
	WorkflowID  string // created when empty
	WorkspaceID string // required when WorkflowID is given
	Status      string // default "pending"
	TriggerData string // default "{}"
	Context     string // default "{}"
}

// WorkflowRun inserts a workflow run and returns its ID.
func WorkflowRun(t testing.TB, d *db.DB, o WorkflowRunOpts) string {
	t.Helper()
	switch {
	case o.WorkflowID == "":
		w := Workflow(t, d, WorkflowOpts{WorkspaceID: o.WorkspaceID})
		o.WorkflowID, o.WorkspaceID = w.ID, w.WorkspaceID
	case o.WorkspaceID == "":
		t.Fatalf("fx.WorkflowRun: WorkspaceID is required when WorkflowID is given")
	}
	rid := id(o.ID, "run")
	_, err := d.Writer.ExecContext(t.Context(),
		`INSERT INTO workflow_runs (id, workflow_id, workspace_id, status, trigger_data, context) `+
			`VALUES (?, ?, ?, ?, ?, ?)`,
		rid, o.WorkflowID, o.WorkspaceID, orDefault(o.Status, "pending"),
		orDefault(o.TriggerData, "{}"), orDefault(o.Context, "{}"))
	if err != nil {
		t.Fatalf("fx.WorkflowRun: %v", err)
	}
	return rid
}

// MemberOpts configures [Member].
type MemberOpts struct {
	WorkspaceID string // created when empty
	UserID      string // created when empty
	Role        string // default "editor"
	InvitedBy   *string
}

// Member adds a user to a workspace. A WorkspaceID or UserID that is given
// must already exist.
func Member(t testing.TB, d *db.DB, o MemberOpts) {
	t.Helper()
	if o.WorkspaceID == "" {
		o.WorkspaceID = Workspace(t, d, WorkspaceOpts{}).ID
	}
	if o.UserID == "" {
		o.UserID = User(t, d, UserOpts{}).ID
	}
	err := d.WQ.CreateMember(t.Context(), dbgen.CreateMemberParams{
		WorkspaceID: o.WorkspaceID,
		UserID:      o.UserID,
		Role:        orDefault(o.Role, "editor"),
		InvitedBy:   o.InvitedBy,
	})
	if err != nil {
		t.Fatalf("fx.Member: %v", err)
	}
}

// EventOpts configures [AssetEvent], [ProjectEvent] and [WorkspaceEvent].
type EventOpts struct {
	ID          string
	WorkspaceID string  // created when empty
	EntityID    string  // asset, project or free-form entity ID; must exist for assets and projects
	EntityType  string  // workspace events only, e.g. "recipe"
	UserID      *string // must exist when set
	ActorType   string  // default "user"
	EventType   string  // default "test_event"
	Payload     string  // default "{}"
	// CreatedAt is a "2006-01-02 15:04:05" UTC string; the default is now.
	CreatedAt string
}

// The three event tables differ only in their entity column; the statements
// are spelled out so no SQL is built by concatenation. An empty created_at
// falls back to the column default.
const (
	insertAssetEventSQL = `INSERT INTO asset_events
		(id, workspace_id, asset_id, user_id, actor_type, event_type, payload, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), datetime('now')))`
	insertProjectEventSQL = `INSERT INTO project_events
		(id, workspace_id, project_id, user_id, actor_type, event_type, payload, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), datetime('now')))`
	insertWorkspaceEventSQL = `INSERT INTO workspace_events
		(id, workspace_id, entity_id, user_id, actor_type, event_type, payload, created_at, entity_type)
		VALUES (?, ?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), datetime('now')), ?)`
)

func insertEvent(t testing.TB, d *db.DB, query string, o EventOpts, withType bool) {
	t.Helper()
	if o.WorkspaceID == "" {
		o.WorkspaceID = Workspace(t, d, WorkspaceOpts{}).ID
	}
	args := []any{id(o.ID, "evt"), o.WorkspaceID, o.EntityID, o.UserID, orDefault(o.ActorType, "user"),
		orDefault(o.EventType, "test_event"), orDefault(o.Payload, "{}"), o.CreatedAt}
	if withType {
		args = append(args, o.EntityType)
	}
	if _, err := d.Writer.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("fx event insert: %v", err)
	}
}

// AssetEvent inserts an asset_events row (EntityID is the asset).
func AssetEvent(t testing.TB, d *db.DB, o EventOpts) {
	t.Helper()
	insertEvent(t, d, insertAssetEventSQL, o, false)
}

// ProjectEvent inserts a project_events row (EntityID is the project).
func ProjectEvent(t testing.TB, d *db.DB, o EventOpts) {
	t.Helper()
	insertEvent(t, d, insertProjectEventSQL, o, false)
}

// WorkspaceEvent inserts a workspace_events row.
func WorkspaceEvent(t testing.TB, d *db.DB, o EventOpts) {
	t.Helper()
	insertEvent(t, d, insertWorkspaceEventSQL, o, true)
}
