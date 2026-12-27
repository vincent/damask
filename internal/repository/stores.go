package repository

import "context"

// Stores groups every repository. A value built over a *db.DB talks to the
// pool; the value handed to a [Transactor] callback is built over the open
// transaction, so every repository in it shares that transaction.
type Stores struct {
	Workspace       WorkspaceRepository
	Asset           AssetRepository
	Tag             TagRepository
	Field           FieldRepository
	User            UserRepository
	Version         VersionRepository
	Variant         VariantRepository
	AssetField      AssetFieldRepository
	Workflow        WorkflowRepository
	WorkflowRun     WorkflowRunRepository
	WorkflowWebhook WorkflowWebhookRepository
	Project         ProjectRepository
	Folder          FolderRepository
	Collection      CollectionRepository
	Share           ShareRepository
	ProjectField    ProjectFieldRepository
	EmbedToken      EmbedTokenRepository
	APIToken        APITokenRepository
	Publish         PublishRepository
	Recipe          RecipeRepository
	Ingress         IngressRepository
	TextTrack       TextTrackRepository
	AuditLog        AuditLogRepository
	AutoTagSug      AutoTagSuggestionRepository
	StorageStats    StorageStatsRepository
}

// Transactor is the one way services run several repository calls atomically.
// fn's error rolls the transaction back and is returned; nil commits.
// Nested WithTx calls join the outer transaction.
type Transactor interface {
	WithTx(ctx context.Context, fn func(tx Stores) error) error
}
