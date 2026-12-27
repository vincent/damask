package repository

import (
	"errors"
	"time"
)

// EnsureSystemFieldParams is the input for FieldRepository.EnsureSystemField.
type EnsureSystemFieldParams struct {
	ID          string
	WorkspaceID string
	Source      string
	Name        string
	Key         string
	FieldType   string
	Position    int64
}

// ErrRunAlreadyFinal is returned by WorkflowRunRepository.SetFinal when a
// conditional write (OnlyIfStatusIn) was skipped because the run's status
// did not match, i.e. another writer already recorded its result.
var ErrRunAlreadyFinal = errors.New("workflow run result already recorded")

// EmbedToken is the domain representation of a public asset embed token.
type EmbedToken struct {
	ID          string
	WorkspaceID string
	AssetID     string
	CreatedBy   string
	Label       string
	CreatedAt   time.Time
	RevokedAt   *time.Time
}

// CreateEmbedTokenParams is the input for EmbedTokenRepository.Create.
type CreateEmbedTokenParams struct {
	ID          string
	WorkspaceID string
	AssetID     string
	CreatedBy   string
	Label       string
}

// APIToken is the domain representation of a personal API token.
type APIToken struct {
	ID          string
	WorkspaceID string
	UserID      string
	Name        string
	TokenPrefix string
	TokenHash   string
	Role        string
	ExpiresAt   *time.Time
	LastUsedAt  *time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
}

// CreateAPITokenParams is the input for APITokenRepository.Create.
type CreateAPITokenParams struct {
	ID          string
	WorkspaceID string
	UserID      string
	Name        string
	TokenPrefix string
	TokenHash   string
	Role        string
	ExpiresAt   *time.Time
}

// Recipe is the domain representation of a workspace-saved recipe.
type Recipe struct {
	ID          string
	WorkspaceID string
	Name        string
	Description string
	SourceKind  string
	Recipe      string // canonical recipe JSON
	CreatedBy   *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// CreateRecipeParams is the input for RecipeRepository.Create.
type CreateRecipeParams struct {
	ID          string
	WorkspaceID string
	Name        string
	Description string
	SourceKind  string
	Recipe      string
	CreatedBy   *string
}

// UpdateRecipeParams is the input for RecipeRepository.Update.
type UpdateRecipeParams struct {
	ID          string
	WorkspaceID string
	Name        string
	Description string
	Recipe      string
}

// IngressSource is the domain representation of an ingress_sources row.
// Config remains the encrypted ciphertext blob; encryption/decryption stays in internal/ingress.
type IngressSource struct {
	ID              string
	WorkspaceID     string
	CreatedBy       string
	Type            string
	Label           string
	Config          string
	PublicToken     string
	DestFolderID    *string
	DestProjectID   *string
	Enabled         bool
	PollIntervalMin int64
	LastPolledAt    *time.Time
	LastError       *string
	ErrorCount      int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// CreateIngressSourceParams is the input for IngressRepository.CreateSource.
type CreateIngressSourceParams struct {
	ID              string
	WorkspaceID     string
	CreatedBy       string
	Type            string
	Label           string
	Config          string
	PublicToken     string
	DestFolderID    *string
	DestProjectID   *string
	Enabled         bool
	PollIntervalMin int64
}

// UpdateIngressSourceParams is the input for IngressRepository.UpdateSource.
type UpdateIngressSourceParams struct {
	ID              string
	WorkspaceID     string
	Label           string
	Config          string
	DestFolderID    *string
	DestProjectID   *string
	Enabled         bool
	PollIntervalMin int64
}

// IngressRule is the domain representation of an ingress_rules row.
type IngressRule struct {
	ID       string
	SourceID string
	Position int64
	Field    string
	Operator string
	Value    string
	Action   string
}

// CreateIngressRuleParams is the input for IngressRepository.CreateRule.
type CreateIngressRuleParams struct {
	ID          string
	WorkspaceID string
	SourceID    string
	Position    int64
	Field       string
	Operator    string
	Value       string
	Action      string
}

// UpdateIngressRuleParams is the input for IngressRepository.UpdateRule.
type UpdateIngressRuleParams struct {
	ID       string
	Position int64
	Field    string
	Operator string
	Value    string
	Action   string
}

// IngressLogEntry is the domain representation of an ingress_log row.
type IngressLogEntry struct {
	ID         string
	SourceID   string
	RemoteID   string
	Filename   string
	AssetID    *string
	Status     string
	Error      *string
	ImportedAt time.Time
}

// UpdateIngressLogEntryParams is the input for IngressRepository.UpdateLogEntry.
type UpdateIngressLogEntryParams struct {
	ID      string
	Status  string
	AssetID *string
	Error   *string
}

// StorageProjectTypeRow is one (project, asset_type) storage aggregate row.
type StorageProjectTypeRow struct {
	ProjectID     *string
	ProjectName   string
	AssetType     string
	VersionsBytes int64
	VariantsBytes int64
}

// StorageFolderCountRow is the folder count for one project.
type StorageFolderCountRow struct {
	ProjectID   *string
	FolderCount int64
}

// StorageFolderRow is one folder's storage aggregate row.
type StorageFolderRow struct {
	FolderID      *string
	FolderName    string
	VersionsBytes int64
	VariantsBytes int64
}

// AutoTagSuggestion is the domain representation of an auto_tag_suggestions row.
type AutoTagSuggestion struct {
	ID             string
	WorkspaceID    string
	AssetID        string
	AssetVersionID *string
	TagName        string
	CreatedAt      time.Time
}

// CreateAutoTagSuggestionParams is the input for AutoTagSuggestionRepository.Create.
type CreateAutoTagSuggestionParams struct {
	ID             string
	WorkspaceID    string
	AssetID        string
	AssetVersionID *string
	TagName        string
}

// TextTrack is the domain representation of an asset_text_tracks row.
type TextTrack struct {
	ID             string
	WorkspaceID    string
	AssetID        string
	AssetVersionID *string
	Source         string
	Lang           *string
	Content        string
	StorageKey     *string
	ContentType    *string
	Meta           *string
	Status         string
	Error          *string
	CreatedBy      *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// CreateTextTrackParams is the input for TextTrackRepository.Create.
type CreateTextTrackParams struct {
	ID             string
	WorkspaceID    string
	AssetID        string
	AssetVersionID *string
	Source         string
	Lang           *string
	Content        string
	Meta           *string
	Status         string
	CreatedBy      *string
}

// SetTextTrackReadyParams is the input for TextTrackRepository.SetReady.
type SetTextTrackReadyParams struct {
	Content     string
	StorageKey  *string
	ContentType *string
	Meta        *string
}

// InsertTextFTSParams is the input for TextTrackRepository.InsertFTS.
type InsertTextFTSParams struct {
	TrackID     string
	AssetID     string
	WorkspaceID string
	Source      string
	Lang        string
	Content     string
}

// AuditEvent is the domain representation of a single asset_events/project_events/workspace_events row.
type AuditEvent struct {
	ID         string
	EntityType string // only set for workspace-level events (e.g. "recipe")
	EntityID   string // asset_id, project_id or workspace-level entity ID, depending on the method
	EventType  string
	Payload    string
	CreatedAt  string // stored/returned as text; compared lexically for cursor pagination
	UserID     *string
	UserName   *string
	ActorType  string
}

// ListAuditEventsParams is the shared input for AuditLogRepository's List* methods.
// Not every field applies to every method: EntityID is required by ListAssetEvents/
// ListProjectEvents and ignored by the workspace-wide variants; UserID only applies
// to the workspace-wide variants.
type ListAuditEventsParams struct {
	WorkspaceID string
	EntityID    string
	Cursor      string // "" = no cursor
	UserID      string // "" = no filter
	EventType   string // "" = no filter
	Limit       int64
}

// PublishTarget is a configured push destination for one project.
type PublishTarget struct {
	ID             string
	WorkspaceID    string
	ProjectID      string
	CreatedBy      string
	Label          string
	TargetType     string
	TargetConfig   string // encrypted
	SelectionType  string
	SelectionValue *string
	Rendition      string
	FieldMap       string // JSON object
	DeleteRemote   bool
	ScheduleType   string
	QuietMinutes   *int64
	Enabled        bool
	LastRunAt      *time.Time
	LastRunStatus  *string
	LastError      *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// PublishCounts are the per-run item counters.
type PublishCounts struct {
	Total   int64
	Created int64
	Updated int64
	Skipped int64
	Deleted int64
	Failed  int64
}

// PublishRun is one execution of a publish target.
type PublishRun struct {
	ID              string
	PublishTargetID string
	WorkspaceID     string
	TriggeredBy     *string
	Status          string
	Counts          PublishCounts
	Error           *string
	StartedAt       *time.Time
	CompletedAt     *time.Time
	CreatedAt       time.Time
}

// PublishItem maps an asset to the remote media item it was published as.
type PublishItem struct {
	PublishTargetID string
	AssetID         string
	RemoteID        string
	RemoteURL       string
	ContentHash     string
	MetaHash        string
	SyncedAt        time.Time
}

// Publish selection types.
const (
	PublishSelectProject    = "project"
	PublishSelectFolder     = "folder"
	PublishSelectCollection = "collection"
	PublishSelectTag        = "tag"
)

// PublishSelection narrows a project to the assets a target publishes.
// Type is project, folder (recursive), collection or tag; Value is the
// folder id, collection id or tag name.
type PublishSelection struct {
	Type  string
	Value string
}

// PublishCandidate is an asset eligible for publishing.
type PublishCandidate struct {
	AssetID          string
	OriginalFilename string
	VersionID        string
	StorageKey       string
	ContentHash      string
	MimeType         string
	Size             int64
	Variants         []Variant         // ready variants of the current version
	Fields           map[string]string // asset-scope field key → display value
}
