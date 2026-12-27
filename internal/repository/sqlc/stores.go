package reposqlc

import (
	"damask/server/internal/db"
	"damask/server/internal/repository"
)

// Stores groups every repository. A value built over a *db.DB talks to the
// pool; the value handed to a service.Transactor callback is built over the
// open transaction, so every repository in it shares that transaction.
type Stores struct {
	Workspace       repository.WorkspaceRepository
	Asset           repository.AssetRepository
	Tag             repository.TagRepository
	Field           repository.FieldRepository
	User            repository.UserRepository
	Version         repository.VersionRepository
	Variant         repository.VariantRepository
	AssetField      repository.AssetFieldRepository
	Workflow        repository.WorkflowRepository
	WorkflowRun     repository.WorkflowRunRepository
	WorkflowWebhook *WorkflowWebhookRepo
	Project         repository.ProjectRepository
	Folder          repository.FolderRepository
	Collection      repository.CollectionRepository
	Share           repository.ShareRepository
	ProjectField    repository.ProjectFieldRepository
	EmbedToken      repository.EmbedTokenRepository
	APIToken        repository.APITokenRepository
	Publish         repository.PublishRepository
	Recipe          repository.RecipeRepository
	Ingress         repository.IngressRepository
	TextTrack       repository.TextTrackRepository
	AuditLog        repository.AuditLogRepository
	AutoTagSug      repository.AutoTagSuggestionRepository
	StorageStats    repository.StorageStatsRepository
}

// NewStores constructs every repository over d. Pass a tx-scoped *db.DB (see
// db.DB.InTx) to get repositories that share its transaction.
func NewStores(database *db.DB) Stores {
	return Stores{
		Workspace:       NewWorkspaceRepo(database),
		Asset:           NewAssetRepo(database),
		Tag:             NewTagRepo(database),
		Field:           NewFieldRepo(database),
		User:            NewUserRepo(database),
		Version:         NewVersionRepo(database),
		Variant:         NewVariantRepo(database),
		AssetField:      NewAssetFieldRepo(database),
		Workflow:        NewWorkflowRepo(database),
		WorkflowRun:     NewWorkflowRunRepo(database),
		WorkflowWebhook: NewWorkflowWebhookRepo(database),
		Project:         NewProjectRepo(database),
		Folder:          NewFolderRepo(database),
		Collection:      NewCollectionRepo(database),
		Share:           NewShareRepo(database),
		ProjectField:    NewProjectFieldRepo(database),
		EmbedToken:      NewEmbedTokenRepo(database),
		APIToken:        NewAPITokenRepo(database),
		Publish:         NewPublishRepo(database),
		Recipe:          NewRecipeRepo(database),
		Ingress:         NewIngressRepo(database),
		TextTrack:       NewTextTrackRepo(database),
		AuditLog:        NewAuditLogRepo(database),
		AutoTagSug:      NewAutoTagSuggestionRepo(database),
		StorageStats:    NewStorageStatsRepo(database),
	}
}
