// Package app is the single composition root for Damask's dependency graph.
// Build constructs every repository and service exactly once; both the HTTP
// server (internal/api) and the job server (internal/jobs) consume the
// resulting *Deps instead of each wiring their own copy. This guarantees
// that any given asset/variant/tag mutation goes through the same service
// instance regardless of whether it originated from an HTTP request or a
// background job — no divergent behavior between the two entry points.
package app

import (
	"errors"

	"damask/server/internal/ai"
	"damask/server/internal/audit"
	"damask/server/internal/config"
	"damask/server/internal/db"
	"damask/server/internal/events"
	"damask/server/internal/mail"
	"damask/server/internal/media/ingest"
	"damask/server/internal/publish"
	"damask/server/internal/publish/wordpress"
	"damask/server/internal/queue"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/storage"
	"damask/server/internal/transform"
	"damask/server/internal/visualsimilarity"
	"damask/server/internal/workflow"
)

// Deps is the fully constructed dependency graph shared by every server
// entry point (HTTP API, job workers). Every field is populated exactly
// once by Build; nothing here is workspace-scoped state — services here
// must derive any per-workspace behavior from the workspaceID argument on
// each call, never from server-side mutable state keyed on anything else.
type Deps struct {
	// Infra
	Config      *config.Config
	DB          *db.DB
	Storage     storage.Storage
	Queue       queue.JobQueue
	Hub         events.EventHub
	Mailer      mail.Mailer
	Transformer transform.Transformer
	Thumbnailer transform.Thumbnailer
	Media       *ingest.Registry
	Audit       *audit.EventWriter

	// Cross-cutting infra
	KeyResolver       ai.KeyResolver
	AIProviderFactory ai.ProviderFactory
	TriggerDispatcher *workflow.TriggerDispatcher
	WorkflowExec      *workflow.Executor

	// Services — single instance shared by API handlers and job handlers.
	Assets           service.AssetService
	Projects         service.ProjectService
	Folders          service.FolderService
	Tags             service.TagService
	Collections      service.CollectionService
	Shares           service.ShareService
	SharePublic      service.SharePublicService
	Fields           service.FieldService
	Integrations     service.IntegrationService
	AssetFields      service.AssetFieldService
	ProjectFields    service.ProjectFieldService
	Versions         service.VersionService
	Variants         service.VariantService
	TextTracks       service.TextTrackService
	AuditLog         service.AuditLogService
	Workspace        service.WorkspaceService
	Users            service.UserService
	Ingress          service.IngressService
	Exports          service.ExportService
	Stack            service.StackService
	Upload           service.UploadService
	Workflows        service.WorkflowService
	StorageSvc       service.StorageService
	AutoTag          service.AutoTagService
	EmbedTokens      service.EmbedTokenService
	APITokens        service.APITokenService
	Publish          service.PublishService
	Recipes          service.RecipeService
	VisualSimilarity *visualsimilarity.Service
	Exif             *service.ExifService
	Ingester         service.AssetIngester
}

// Build constructs the entire dependency graph exactly once. cfg, database,
// stor, hub, q, mailer, trf and tmb must already be initialized by the
// caller (they involve I/O — opening the DB, connecting to storage — that
// callers may want to sequence or fail fast on independently).
func Build(
	cfg *config.Config,
	database *db.DB,
	stor storage.Storage,
	hub events.EventHub,
	q queue.JobQueue,
	mailer mail.Mailer,
	trf transform.Transformer,
	tmb transform.Thumbnailer,
) (*Deps, error) {
	if cfg == nil || database == nil || stor == nil || hub == nil || q == nil {
		return nil, errors.New("app: Build requires non-nil cfg, database, storage, hub and queue")
	}

	media := ingest.NewRegistry(trf)
	auditWriter := audit.New(database.Writer)
	r := NewStores(database)

	// --- cross-cutting infra ---
	keyResolver := ai.NewKeyResolver(r.Workspace, *cfg)
	triggerDispatcher := workflow.NewTriggerDispatcher(r.Workflow, r.WorkflowRun, q)
	storageSvc := service.NewStorageService(r.StorageStats)

	// --- single TagService instance, real dispatcher wired in. ---
	// Both API-driven tag mutations and workflow "set tag" actions go
	// through this instance; workflow.TriggerDispatcher's depth guard
	// (workflow.WithTriggerDepth / TriggerDepthFrom) prevents a workflow's
	// own tag mutation from re-triggering itself.
	tagSvc := service.NewTagService(r.Tag, auditWriter, service.TagServiceDeps{
		Assets:   r.Asset,
		Triggers: triggerDispatcher,
		Tx:       r,
	})

	autoTagSvc := service.NewAutoTagService(r.Asset, r.Workspace, r.AutoTagSug, q, tagSvc, keyResolver)
	duplicateSvc := service.NewDuplicateService(r.Version, r.Asset, r.Workspace, stor)
	ingester := service.NewAssetIngester(r.Asset, r.Version, r, stor, q, media, autoTagSvc, duplicateSvc)

	// variantSvc always carries Workflows + Invalidate: previously main.go's
	// job-server copy omitted them, so background-job variant operations
	// skipped storage-size invalidation and workflow lookups performed by
	// API-driven ones. The single instance here converges both call paths.
	variantSvc := service.NewVariantServiceWithDeps(
		r.Variant,
		r.Asset,
		tagSvc,
		auditWriter,
		service.VariantServiceDeps{
			Actions:    service.NewSQLVariantActionsStore(database),
			Queue:      q,
			Storage:    stor,
			Workflows:  r.Workflow,
			Invalidate: storageSvc,
		},
	)

	fieldSvc := service.NewFieldService(r.Field)
	assetSvc := service.NewAssetService(
		r.Asset, r.Version, r.Tag, r.Field, stor, auditWriter, q, storageSvc,
	)
	assetFieldSvc := service.NewAssetFieldService(r.Asset, r.Field, r.AssetField, auditWriter, r)
	shareSvc := service.NewShareService(r.Share, auditWriter)
	workspaceSvc := service.NewWorkspaceService(r.Workspace, r.User, cfg.AppSecret, keyResolver)
	exportSvc := service.NewExportService(database, stor, cfg.AppSecret, q, r.Project)
	exifSvc := service.NewExifService(r.Workspace, r.Asset, r.Field, r.AssetField, stor)
	textTrackSvc := service.NewTextTrackService(r.TextTrack, q, stor)

	versionSvc := service.NewVersionService(r.Version, auditWriter, service.VersionServiceDeps{
		Assets:     r.Asset,
		Tx:         r,
		Storage:    stor,
		Queue:      q,
		Media:      media,
		Triggers:   triggerDispatcher,
		Invalidate: storageSvc,
		AutoTag:    autoTagSvc,
	})

	// --- workflow executor ---
	// Built after the services it wraps so its adapters close over the same
	// single instances used everywhere else in the graph.
	workflowExec := workflow.NewExecutor(workflow.Deps{
		Workflows:   r.Workflow,
		Runs:        r.WorkflowRun,
		Queue:       q,
		Storage:     stor,
		Mailer:      mailer,
		Hub:         hub,
		Audit:       auditWriter,
		Assets:      newAssetManager(assetSvc),
		Variants:    newVariantManager(variantSvc),
		Versions:    newVersionManager(r.Version),
		Shares:      newShareManager(shareSvc),
		Tags:        newTagManager(tagSvc),
		AssetFields: newAssetFieldManager(assetFieldSvc),
		Workspace:   newWorkspaceManager(workspaceSvc),
		TextTracks:  newTextTrackManager(textTrackSvc),
		AutoTag:     newAutoTagManager(autoTagSvc),
		Config:      cfg,
	})

	return &Deps{
		Config:            cfg,
		DB:                database,
		Storage:           stor,
		Queue:             q,
		Hub:               hub,
		Mailer:            mailer,
		Transformer:       trf,
		Thumbnailer:       tmb,
		Media:             media,
		Audit:             auditWriter,
		KeyResolver:       keyResolver,
		AIProviderFactory: ai.NewProvider,
		TriggerDispatcher: triggerDispatcher,
		WorkflowExec:      workflowExec,

		Assets:        assetSvc,
		Projects:      service.NewProjectService(r.Project, auditWriter),
		Folders:       service.NewFolderService(r.Folder),
		Tags:          tagSvc,
		Collections:   service.NewCollectionService(r.Collection, r.Asset),
		Shares:        shareSvc,
		SharePublic:   service.NewSharePublicService(r.Share, r.User, r.Variant, mailer),
		Fields:        fieldSvc,
		Integrations:  service.NewIntegrationService(reposqlc.NewOAuthRepo(database)),
		AssetFields:   assetFieldSvc,
		ProjectFields: service.NewProjectFieldService(r.Project, r.Field, r.ProjectField, auditWriter),
		Versions:      versionSvc,
		Variants:      variantSvc,
		TextTracks:    textTrackSvc,
		AuditLog:      service.NewAuditLogService(r.AuditLog),
		Workspace:     workspaceSvc,
		Users:         service.NewUserService(r.User, r.Workspace, stor, r),
		Ingress:       service.NewIngressService(r.Ingress, r.User, cfg.AppSecret, q, mailer),
		Exports:       exportSvc,
		Stack:         service.NewStackService(r.Asset, r.Version, r.Variant, stor, q),
		Upload: service.NewUploadService(
			ingester,
			auditWriter,
			storageSvc,
			triggerDispatcher,
		),
		Workflows: service.NewWorkflowService(
			r.Workflow,
			r.WorkflowRun,
			r.WorkflowWebhook,
			q,
			service.WorkflowServiceDeps{Assets: r.Asset, Variants: r.Variant, Versions: r.Version},
		),
		StorageSvc: storageSvc,
		AutoTag:    autoTagSvc,
		EmbedTokens: service.NewEmbedTokenService(
			r.EmbedToken, r.Asset, r.Version, r.Variant, cfg.BaseURL.String(),
		),
		APITokens: service.NewAPITokenService(r.APIToken, r.Workspace),
		Publish:   newPublishService(r, stor, q, cfg.AppSecret),
		Recipes: service.NewRecipeService(
			r.Recipe, auditWriter, service.NewAIRecipeModel(keyResolver, ai.NewProvider),
		),
		VisualSimilarity: visualsimilarity.NewService(database.WQ, database.Writer),
		Exif:             exifSvc,
		Ingester:         ingester,
	}, nil
}

// newPublishService wires the publish service with every supported CMS connector.
func newPublishService(r Stores, stor storage.Storage, q queue.JobQueue, appSecret string) service.PublishService {
	return service.NewPublishService(service.PublishServiceDeps{
		Repo:        r.Publish,
		Projects:    r.Project,
		Folders:     r.Folder,
		Collections: r.Collection,
		Storage:     stor,
		Queue:       q,
		Registry:    publish.Registry{wordpress.TargetType: wordpress.Factory{}},
		AppSecret:   appSecret,
	})
}
