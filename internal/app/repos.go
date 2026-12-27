package app

import (
	"context"

	"damask/server/internal/db"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
)

// Stores groups every production repository constructed over one database.
// Splitting this out of Build keeps Build focused on wiring services together,
// and lets tests build the same repositories production does (see
// internal/testdb). It is also the production [repository.Transactor].
type Stores struct {
	repository.Stores

	db *db.DB
}

// NewStores constructs every production repository over database.
func NewStores(database *db.DB) Stores {
	return Stores{Stores: newRepositories(database), db: database}
}

// WithTx runs fn in one database transaction. The repositories passed to fn
// are built over that transaction (db.DB.InTx), so reads inside fn see its own
// writes and a returned error rolls everything back.
func (s Stores) WithTx(ctx context.Context, fn func(tx repository.Stores) error) error {
	return s.db.InTx(ctx, func(tx *db.DB) error {
		return fn(newRepositories(tx))
	})
}

func newRepositories(database *db.DB) repository.Stores {
	return repository.Stores{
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
