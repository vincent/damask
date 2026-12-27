package app

import (
	"damask/server/internal/db"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
)

// Stores groups every production repository constructed over one database.
// Splitting this out of Build keeps Build focused on wiring services together,
// and lets tests build the same repositories production does (see
// internal/testdb).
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
	WorkflowWebhook repository.WorkflowWebhookRepository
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

// NewStores constructs every production repository over database.
func NewStores(database *db.DB) Stores {
	return Stores{
		Workspace:       reposqlc.NewWorkspaceRepo(database),
		Asset:           reposqlc.NewAssetRepo(database),
		Tag:             reposqlc.NewTagRepo(database),
		Field:           reposqlc.NewFieldRepo(database),
		User:            reposqlc.NewUserRepo(database),
		Version:         reposqlc.NewVersionRepo(database),
		Variant:         reposqlc.NewVariantRepo(database),
		AssetField:      reposqlc.NewAssetFieldRepo(database),
		Workflow:        reposqlc.NewWorkflowRepo(database),
		WorkflowRun:     reposqlc.NewWorkflowRunRepo(database),
		WorkflowWebhook: reposqlc.NewWorkflowWebhookRepo(database),
		Project:         reposqlc.NewProjectRepo(database),
		Folder:          reposqlc.NewFolderRepo(database),
		Collection:      reposqlc.NewCollectionRepo(database),
		Share:           reposqlc.NewShareRepo(database),
		ProjectField:    reposqlc.NewProjectFieldRepo(database),
		EmbedToken:      reposqlc.NewEmbedTokenRepo(database),
		APIToken:        reposqlc.NewAPITokenRepo(database),
		Publish:         reposqlc.NewPublishRepo(database),
		Recipe:          reposqlc.NewRecipeRepo(database),
		Ingress:         reposqlc.NewIngressRepo(database),
		TextTrack:       reposqlc.NewTextTrackRepo(database),
		AuditLog:        reposqlc.NewAuditLogRepo(database),
		AutoTagSug:      reposqlc.NewAutoTagSuggestionRepo(database),
		StorageStats:    reposqlc.NewStorageStatsRepo(database),
	}
}
