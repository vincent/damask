package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/ingress"
	"damask/server/internal/publish"
	"damask/server/internal/queue"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/storage"
	"damask/server/internal/variantkey"

	"github.com/google/uuid"
)

const (
	publishRenditionOriginal = "original"
	publishMaxLabelLength    = 128
	publishMaxQuietMinutes   = 10080
	publishProgressEvery     = 10
	publishMaxErrorsReported = 5
	publishRecordTimeout     = 10 * time.Second
	// A run's job times out after 30 minutes (queue/retry.go); a run still
	// "running" long after that has lost its worker. Pending runs get longer
	// because the queue may legitimately be backed up.
	publishStaleRunning = 2 * time.Hour
	publishStalePending = 24 * time.Hour

	publishRunPending = "pending"
	publishRunRunning = "running"
	publishRunDone    = "done"
	publishRunFailed  = "failed"

	publishStatusOK      = "ok"
	publishStatusPartial = "partial"
	publishStatusFailed  = "failed"
)

var variantKeyPattern = regexp.MustCompile(`^[a-z0-9_]+-[0-9a-f]{8}$`)

// PublishRepository is the persistence surface PublishService uses. It stays an
// interface because tests wrap it to inject races and failures; the production
// implementation is *reposqlc.PublishRepo. It covers publish targets, their
// runs, the asset → remote item mapping, and candidate selection.
type PublishRepository interface {
	CreateTarget(ctx context.Context, t repository.PublishTarget) (repository.PublishTarget, error)
	// GetTarget returns apperr.ErrNotFound unless the target exists in workspaceID.
	GetTarget(ctx context.Context, workspaceID, id string) (repository.PublishTarget, error)
	ListTargets(ctx context.Context, workspaceID string) ([]repository.PublishTarget, error)
	// UpdateTarget saves t only if the stored (encrypted) target config is
	// still readConfig, the value the caller read; otherwise it returns
	// apperr.ErrConflict, so a stale edit cannot restore an old destination.
	UpdateTarget(ctx context.Context, t repository.PublishTarget, readConfig string) (repository.PublishTarget, error)
	// UpdateTargetMovingSite is UpdateTarget for a change of destination: it
	// also applies only while the target has no mapping, active run or
	// pending delete, checked atomically, and returns apperr.ErrConflict
	// otherwise.
	UpdateTargetMovingSite(
		ctx context.Context,
		t repository.PublishTarget,
		readConfig string,
	) (repository.PublishTarget, error)
	DeleteTarget(ctx context.Context, workspaceID, id string) error
	// SetTargetLastRun records the outcome of a run, stamping last_run_at with
	// the database clock.
	SetTargetLastRun(ctx context.Context, id, status string, lastError *string) error
	// ListDueTargets returns enabled after_quiet targets whose last run is at
	// least quiet_minutes old and whose project had no asset updates in that
	// window, with no active run.
	ListDueTargets(ctx context.Context) ([]repository.PublishTarget, error)
	// CountActiveRuns counts pending or running runs of a target.
	CountActiveRuns(ctx context.Context, targetID string) (int64, error)

	// CreateRun returns apperr.ErrConflict when the target already has a
	// pending or running run (enforced by a unique index).
	CreateRun(ctx context.Context, r repository.PublishRun) (repository.PublishRun, error)
	GetRun(ctx context.Context, workspaceID, id string) (repository.PublishRun, error)
	ListRuns(ctx context.Context, targetID string, limit, offset int) ([]repository.PublishRun, error)
	// StartRun moves a pending run to running. It reports false, without
	// error, when the run was not pending (already started or finished).
	StartRun(ctx context.Context, id string) (bool, error)
	// FailStaleRuns marks as failed the runs that have been running longer
	// than runningFor, or pending longer than pendingFor, and returns how many.
	// Each reaped run's failure is also recorded on its target, unless the
	// target has a newer run.
	FailStaleRuns(ctx context.Context, runningFor, pendingFor time.Duration, msg string) (int64, error)
	UpdateRunProgress(ctx context.Context, id string, c repository.PublishCounts) error
	FinishRun(ctx context.Context, id, status string, c repository.PublishCounts, errMsg *string) error

	ListItems(ctx context.Context, targetID string) ([]repository.PublishItem, error)
	UpsertItem(ctx context.Context, it repository.PublishItem) error
	DeleteItem(ctx context.Context, targetID, assetID string) error

	// ReplaceItem moves an asset's mapping to a new remote item and queues
	// the previous remote item for deletion, atomically: either both change
	// or neither does.
	ReplaceItem(ctx context.Context, it repository.PublishItem, previousRemoteID string) error
	ListPendingDeletes(ctx context.Context, targetID string) ([]string, error)
	RemovePendingDelete(ctx context.Context, targetID, remoteID string) error

	// ListCandidates returns the assets of projectID matching sel, each with
	// its current version, ready variants and asset-scope field values.
	ListCandidates(
		ctx context.Context,
		workspaceID, projectID string,
		sel repository.PublishSelection,
	) ([]repository.PublishCandidate, error)
}

var _ PublishRepository = (*reposqlc.PublishRepo)(nil)

// PublishTargetDTO describes a publish target. Target holds only the
// non-secret parts of the connector config (e.g. site URL, username).
type PublishTargetDTO struct {
	ID             string
	ProjectID      string
	Label          string
	TargetType     string
	Target         map[string]string
	SelectionType  string
	SelectionValue *string
	Rendition      string
	FieldMap       map[string]string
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

// PublishRunDTO describes one execution of a publish target.
type PublishRunDTO struct {
	ID              string
	PublishTargetID string
	TriggeredBy     *string
	Status          string
	Counts          repository.PublishCounts
	Error           *string
	StartedAt       *time.Time
	CompletedAt     *time.Time
	CreatedAt       time.Time
}

// PublishItemDTO is an asset as published on the remote.
type PublishItemDTO struct {
	AssetID   string
	RemoteID  string
	RemoteURL string
	SyncedAt  time.Time
}

// PublishRenditionDTO is a rendition available in a project: the original,
// or a variant definition shared by Count assets.
type PublishRenditionDTO struct {
	Key   string
	Type  string
	Title *string
	Count int
}

// PublishTargetParams is the input for creating or updating a publish target.
// ProjectID and TargetType are ignored on update. On update, TargetConfig is
// optional: omitted keeps the stored config, and any empty string value keeps
// the stored value for that key (so the UI never has to echo secrets back).
type PublishTargetParams struct {
	ProjectID      string
	Label          string
	TargetType     string
	TargetConfig   json.RawMessage
	SelectionType  string
	SelectionValue string
	Rendition      string
	FieldMap       map[string]string
	DeleteRemote   bool
	ScheduleType   string
	QuietMinutes   *int64
	Enabled        bool
}

func (p *PublishTargetParams) validate(registry publish.Registry, creating bool) error {
	p.Label = strings.TrimSpace(p.Label)
	if p.Label == "" || len(p.Label) > publishMaxLabelLength {
		return fmt.Errorf("label must be 1-%d characters: %w", publishMaxLabelLength, apperr.ErrInvalidInput)
	}
	if creating {
		if p.ProjectID == "" {
			return fmt.Errorf("project_id is required: %w", apperr.ErrInvalidInput)
		}
		if _, err := registry.Lookup(p.TargetType); err != nil {
			return fmt.Errorf("target_type must be one of %v: %w", registry.Types(), apperr.ErrInvalidInput)
		}
		if len(p.TargetConfig) == 0 {
			return fmt.Errorf("target_config is required: %w", apperr.ErrInvalidInput)
		}
	}
	for _, check := range []func() error{p.validateSelection, p.validateOutput, p.validateSchedule} {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func (p *PublishTargetParams) validateSelection() error {
	p.SelectionValue = strings.TrimSpace(p.SelectionValue)
	switch p.SelectionType {
	case "", repository.PublishSelectProject:
		p.SelectionType, p.SelectionValue = repository.PublishSelectProject, ""
	case repository.PublishSelectFolder, repository.PublishSelectCollection, repository.PublishSelectTag:
		if p.SelectionValue == "" {
			return fmt.Errorf(
				"selection_value is required for %s selections: %w",
				p.SelectionType,
				apperr.ErrInvalidInput,
			)
		}
	default:
		return fmt.Errorf("selection_type must be project, folder, collection or tag: %w", apperr.ErrInvalidInput)
	}
	return nil
}

func (p *PublishTargetParams) validateOutput() error {
	if p.Rendition == "" {
		p.Rendition = publishRenditionOriginal
	}
	if p.Rendition != publishRenditionOriginal && !variantKeyPattern.MatchString(p.Rendition) {
		return fmt.Errorf("rendition must be %q or a variant key: %w", publishRenditionOriginal, apperr.ErrInvalidInput)
	}
	allowed := map[string]bool{}
	for _, f := range publish.MetaFields {
		allowed[f] = true
	}
	for k, v := range p.FieldMap {
		if !allowed[k] {
			return fmt.Errorf("field_map key %q must be one of %v: %w", k, publish.MetaFields, apperr.ErrInvalidInput)
		}
		if strings.TrimSpace(v) == "" {
			delete(p.FieldMap, k)
		}
	}
	return nil
}

func (p *PublishTargetParams) validateSchedule() error {
	switch p.ScheduleType {
	case "", scheduleTypeManual:
		p.ScheduleType, p.QuietMinutes = scheduleTypeManual, nil
	case scheduleTypeAfterQuiet:
		if p.QuietMinutes == nil || *p.QuietMinutes < 1 || *p.QuietMinutes > publishMaxQuietMinutes {
			return fmt.Errorf(
				"quiet_minutes must be 1-%d for after_quiet: %w",
				publishMaxQuietMinutes,
				apperr.ErrInvalidInput,
			)
		}
	default:
		return fmt.Errorf("schedule_type must be manual or after_quiet: %w", apperr.ErrInvalidInput)
	}
	return nil
}

type publishService struct {
	repo        PublishRepository
	projects    repository.ProjectRepository
	folders     repository.FolderRepository
	collections *reposqlc.CollectionRepo
	storage     storage.Storage
	queue       queue.JobQueue
	registry    publish.Registry
	appSecret   string
}

// PublishServiceDeps groups the dependencies of NewPublishService.
type PublishServiceDeps struct {
	Repo        PublishRepository
	Projects    repository.ProjectRepository
	Folders     repository.FolderRepository
	Collections *reposqlc.CollectionRepo
	Storage     storage.Storage
	Queue       queue.JobQueue
	Registry    publish.Registry
	AppSecret   string
}

// NewPublishService returns a PublishService.
func NewPublishService(d PublishServiceDeps) PublishService {
	return &publishService{
		repo:        d.Repo,
		projects:    d.Projects,
		folders:     d.Folders,
		collections: d.Collections,
		storage:     d.Storage,
		queue:       d.Queue,
		registry:    d.Registry,
		appSecret:   d.AppSecret,
	}
}

// checkSelection verifies that the project and the selected folder or
// collection exist in the workspace, so a typo cannot silently select nothing.
func (s *publishService) checkSelection(
	ctx context.Context,
	workspaceID, projectID string,
	p PublishTargetParams,
) error {
	if _, err := s.projects.GetByID(ctx, workspaceID, projectID); err != nil {
		return fmt.Errorf("project: %w", err)
	}
	switch p.SelectionType {
	case repository.PublishSelectFolder:
		f, err := s.folders.GetByID(ctx, workspaceID, p.SelectionValue)
		if err != nil || f.ProjectID != projectID {
			return fmt.Errorf("folder not found in project: %w", apperr.ErrInvalidInput)
		}
	case repository.PublishSelectCollection:
		if _, err := s.collections.GetByID(ctx, workspaceID, p.SelectionValue); err != nil {
			return fmt.Errorf("collection not found: %w", apperr.ErrInvalidInput)
		}
	}
	return nil
}

func (s *publishService) describe(t repository.PublishTarget) map[string]string {
	f, err := s.registry.Lookup(t.TargetType)
	if err != nil {
		return map[string]string{}
	}
	raw, err := ingress.DecryptConfig(s.appSecret, t.TargetConfig)
	if err != nil {
		return map[string]string{}
	}
	d, err := f.Describe(raw)
	if err != nil {
		return map[string]string{}
	}
	return d
}

func (s *publishService) toDTO(t repository.PublishTarget) *PublishTargetDTO {
	fm := map[string]string{}
	_ = json.Unmarshal([]byte(t.FieldMap), &fm) // written by us; a bad row just shows an empty map
	return &PublishTargetDTO{
		ID:             t.ID,
		ProjectID:      t.ProjectID,
		Label:          t.Label,
		TargetType:     t.TargetType,
		Target:         s.describe(t),
		SelectionType:  t.SelectionType,
		SelectionValue: t.SelectionValue,
		Rendition:      t.Rendition,
		FieldMap:       fm,
		DeleteRemote:   t.DeleteRemote,
		ScheduleType:   t.ScheduleType,
		QuietMinutes:   t.QuietMinutes,
		Enabled:        t.Enabled,
		LastRunAt:      t.LastRunAt,
		LastRunStatus:  t.LastRunStatus,
		LastError:      t.LastError,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
	}
}

// parseConnectorConfig checks a config with the factory (no network).
func (s *publishService) parseConnectorConfig(targetType string, raw []byte) error {
	f, err := s.registry.Lookup(targetType)
	if err != nil {
		return fmt.Errorf("%w: %w", apperr.ErrInvalidInput, err)
	}
	if _, stepErr := f.New(raw); stepErr != nil {
		return fmt.Errorf("%w: %w", apperr.ErrInvalidInput, stepErr)
	}
	return nil
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *publishService) Create(
	ctx context.Context,
	workspaceID, userID string,
	p PublishTargetParams,
) (*PublishTargetDTO, error) {
	if err := p.validate(s.registry, true); err != nil {
		return nil, err
	}
	if err := s.checkSelection(ctx, workspaceID, p.ProjectID, p); err != nil {
		return nil, err
	}
	if err := s.parseConnectorConfig(p.TargetType, p.TargetConfig); err != nil {
		return nil, err
	}
	enc, err := ingress.EncryptConfig(s.appSecret, p.TargetConfig)
	if err != nil {
		return nil, fmt.Errorf("publish: encrypt target config: %w", err)
	}
	fm, err := json.Marshal(p.FieldMap)
	if err != nil {
		return nil, fmt.Errorf("publish: encode field map: %w", err)
	}
	created, err := s.repo.CreateTarget(ctx, repository.PublishTarget{
		ID:             uuid.NewString(),
		WorkspaceID:    workspaceID,
		ProjectID:      p.ProjectID,
		CreatedBy:      userID,
		Label:          p.Label,
		TargetType:     p.TargetType,
		TargetConfig:   enc,
		SelectionType:  p.SelectionType,
		SelectionValue: optString(p.SelectionValue),
		Rendition:      p.Rendition,
		FieldMap:       string(fm),
		DeleteRemote:   p.DeleteRemote,
		ScheduleType:   p.ScheduleType,
		QuietMinutes:   p.QuietMinutes,
		Enabled:        p.Enabled,
	})
	if err != nil {
		return nil, err
	}
	return s.toDTO(created), nil
}

func (s *publishService) Get(ctx context.Context, workspaceID, id string) (*PublishTargetDTO, error) {
	t, err := s.repo.GetTarget(ctx, workspaceID, id)
	if err != nil {
		return nil, err
	}
	return s.toDTO(t), nil
}

func (s *publishService) List(ctx context.Context, workspaceID string) ([]*PublishTargetDTO, error) {
	ts, err := s.repo.ListTargets(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	return mapDTOs(ts, s.toDTO), nil
}

// mergeConfig overlays update onto stored: keys with empty string values in
// update keep the stored value, so secrets need not be re-sent.
func mergeConfig(stored, update []byte) ([]byte, error) {
	var old, upd map[string]any
	if err := json.Unmarshal(stored, &old); err != nil {
		return nil, fmt.Errorf("decode stored config: %w", err)
	}
	if err := json.Unmarshal(update, &upd); err != nil {
		return nil, fmt.Errorf("target_config must be a JSON object: %w", apperr.ErrInvalidInput)
	}
	for k, v := range upd {
		if str, ok := v.(string); ok && str == "" {
			continue
		}
		old[k] = v
	}
	out, err := json.Marshal(old)
	if err != nil {
		return nil, fmt.Errorf("encode merged config: %w", err)
	}
	return out, nil
}

// updatedConfig returns the plaintext config resulting from an update.
// Within the same destination, empty values keep the stored ones (secrets
// need not be re-sent). Moving to another destination (e.g. a different
// WordPress site) never carries stored values over, so credentials for one
// site cannot be sent to another; and it is refused once anything has been
// published, because the asset → remote media mapping belongs to the old
// site. Publishing somewhere else means creating a new target.
func (s *publishService) updatedConfig(
	ctx context.Context,
	existing repository.PublishTarget,
	update json.RawMessage,
) (cfg []byte, moved bool, err error) {
	f, err := s.registry.Lookup(existing.TargetType)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", apperr.ErrInvalidInput, err)
	}
	stored, err := ingress.DecryptConfig(s.appSecret, existing.TargetConfig)
	if err != nil {
		return nil, false, fmt.Errorf("publish: decrypt target config: %w", err)
	}
	merged, err := mergeConfig(stored, update)
	if err != nil {
		return nil, false, err
	}
	oldDest, oldErr := f.Destination(stored)
	newDest, newErr := f.Destination(merged)
	if oldErr != nil || newErr != nil || oldDest != newDest {
		if chkErr := s.checkDestinationChange(ctx, existing.ID, stored, update); chkErr != nil {
			return nil, false, chkErr
		}
		merged, moved = update, true
	}
	if parseErr := s.parseConnectorConfig(existing.TargetType, merged); parseErr != nil {
		return nil, false, parseErr
	}
	return merged, moved, nil
}

// checkDestinationChange allows a destination change only on a target that
// has nothing published and no active run, with every config value re-entered.
func (s *publishService) checkDestinationChange(
	ctx context.Context,
	targetID string,
	stored, update []byte,
) error {
	items, err := s.repo.ListItems(ctx, targetID)
	if err != nil {
		return err
	}
	active, err := s.repo.CountActiveRuns(ctx, targetID)
	if err != nil {
		return err
	}
	// Pending deletes are old-site media ids too: retried on another site
	// they would delete unrelated media there.
	pending, err := s.repo.ListPendingDeletes(ctx, targetID)
	if err != nil {
		return err
	}
	if len(items) > 0 || active > 0 || len(pending) > 0 {
		return fmt.Errorf(
			"this target has already published to its site; create a new target to publish elsewhere: %w",
			apperr.ErrConflict,
		)
	}
	var old, upd map[string]any
	if jsonErr := json.Unmarshal(stored, &old); jsonErr != nil {
		return fmt.Errorf("decode stored config: %w", jsonErr)
	}
	if jsonErr := json.Unmarshal(update, &upd); jsonErr != nil {
		return fmt.Errorf("target_config must be a JSON object: %w", apperr.ErrInvalidInput)
	}
	for k := range old {
		if v, ok := upd[k]; !ok || v == "" {
			return fmt.Errorf("changing the site requires re-entering %s: %w", k, apperr.ErrInvalidInput)
		}
	}
	return nil
}

func (s *publishService) Update(
	ctx context.Context,
	workspaceID, id string,
	p PublishTargetParams,
) (*PublishTargetDTO, error) {
	existing, err := s.repo.GetTarget(ctx, workspaceID, id)
	if err != nil {
		return nil, err
	}
	if stepErr := p.validate(s.registry, false); stepErr != nil {
		return nil, stepErr
	}
	if stepErr := s.checkSelection(ctx, workspaceID, existing.ProjectID, p); stepErr != nil {
		return nil, stepErr
	}
	readConfig := existing.TargetConfig
	enc := readConfig
	moved := false
	if len(p.TargetConfig) > 0 {
		var merged []byte
		var mergeErr error
		merged, moved, mergeErr = s.updatedConfig(ctx, existing, p.TargetConfig)
		if mergeErr != nil {
			return nil, mergeErr
		}
		if enc, err = ingress.EncryptConfig(s.appSecret, merged); err != nil {
			return nil, fmt.Errorf("publish: encrypt target config: %w", err)
		}
	}
	fm, err := json.Marshal(p.FieldMap)
	if err != nil {
		return nil, fmt.Errorf("publish: encode field map: %w", err)
	}
	existing.Label = p.Label
	existing.TargetConfig = enc
	existing.SelectionType = p.SelectionType
	existing.SelectionValue = optString(p.SelectionValue)
	existing.Rendition = p.Rendition
	existing.FieldMap = string(fm)
	existing.DeleteRemote = p.DeleteRemote
	existing.ScheduleType = p.ScheduleType
	existing.QuietMinutes = p.QuietMinutes
	existing.Enabled = p.Enabled
	save := s.repo.UpdateTarget
	if moved {
		// checkDestinationChange is only the friendly early answer; the
		// guarded update is what keeps a run admitted meanwhile (which would
		// publish to the old site) from ending up under the new one.
		save = s.repo.UpdateTargetMovingSite
	}
	// Both saves are conditional on the config read above, so an edit that
	// raced a destination change fails with a conflict instead of writing
	// the old destination back over the new one's mappings.
	updated, err := save(ctx, existing, readConfig)
	if err != nil {
		return nil, err
	}
	return s.toDTO(updated), nil
}

func (s *publishService) Delete(ctx context.Context, workspaceID, id string) error {
	return s.repo.DeleteTarget(ctx, workspaceID, id)
}

func (s *publishService) connectorFor(t repository.PublishTarget) (publish.Connector, error) {
	f, err := s.registry.Lookup(t.TargetType)
	if err != nil {
		return nil, err
	}
	raw, err := ingress.DecryptConfig(s.appSecret, t.TargetConfig)
	if err != nil {
		return nil, fmt.Errorf("publish: decrypt target config: %w", err)
	}
	c, err := f.New(raw)
	if err != nil {
		return nil, fmt.Errorf("publish: build connector: %w", err)
	}
	return c, nil
}

// validationError maps connector failures to invalid input so the API
// returns 422 with the remote's message rather than a 500.
func validationError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", apperr.ErrInvalidInput, err)
}

func (s *publishService) Validate(ctx context.Context, workspaceID, id string) error {
	t, err := s.repo.GetTarget(ctx, workspaceID, id)
	if err != nil {
		return err
	}
	c, err := s.connectorFor(t)
	if err != nil {
		return validationError(err)
	}
	return validationError(c.Validate(ctx))
}

func (s *publishService) ValidateConfig(ctx context.Context, targetType string, config json.RawMessage) error {
	f, err := s.registry.Lookup(targetType)
	if err != nil {
		return validationError(err)
	}
	c, err := f.New(config)
	if err != nil {
		return validationError(err)
	}
	return validationError(c.Validate(ctx))
}

func (s *publishService) enqueueRun(
	ctx context.Context,
	t repository.PublishTarget,
	triggeredBy *string,
) (repository.PublishRun, error) {
	run, err := s.repo.CreateRun(ctx, repository.PublishRun{
		ID:              uuid.NewString(),
		PublishTargetID: t.ID,
		WorkspaceID:     t.WorkspaceID,
		TriggeredBy:     triggeredBy,
		Status:          publishRunPending,
	})
	if err != nil {
		return repository.PublishRun{}, err
	}
	payload, err := json.Marshal(PublishRunPayload{PublishTargetID: t.ID, PublishRunID: run.ID})
	if err != nil {
		return repository.PublishRun{}, fmt.Errorf("publish: encode job payload: %w", err)
	}
	if _, stepErr := s.queue.Enqueue(ctx, t.WorkspaceID, queue.JobTypePublishRun, string(payload)); stepErr != nil {
		// Close the run even if ctx is what failed the enqueue (e.g. the
		// request was cancelled): a pending run without a job would block the
		// target until the stale-run sweep.
		msg := "could not enqueue run"
		if finErr := durable(ctx, func(ctx context.Context) error {
			return s.repo.FinishRun(ctx, run.ID, publishRunFailed, repository.PublishCounts{}, &msg)
		}); finErr != nil {
			return repository.PublishRun{}, fmt.Errorf(
				"publish: enqueue run: %w (and closing run %s failed: %w)", stepErr, run.ID, finErr)
		}
		return repository.PublishRun{}, fmt.Errorf("publish: enqueue run: %w", stepErr)
	}
	return run, nil
}

func (s *publishService) Trigger(ctx context.Context, workspaceID, userID, id string) (*PublishRunDTO, error) {
	t, err := s.repo.GetTarget(ctx, workspaceID, id)
	if err != nil {
		return nil, err
	}
	active, err := s.repo.CountActiveRuns(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, fmt.Errorf("a run is already pending or running for this target: %w", apperr.ErrConflict)
	}
	run, err := s.enqueueRun(ctx, t, &userID)
	if err != nil {
		return nil, err
	}
	return publishRunToDTO(run), nil
}

// EnqueueDue starts runs for every after_quiet target that is due. Called by
// the scheduler; returns the number of runs enqueued.
func (s *publishService) EnqueueDue(ctx context.Context) (int, error) {
	// Runs whose worker died never finish on their own and would block their
	// target (one active run per target) forever.
	if reaped, reapErr := s.repo.FailStaleRuns(ctx, publishStaleRunning, publishStalePending,
		"run did not complete (worker stopped or timed out)"); reapErr != nil {
		slog.WarnContext(ctx, "publish scheduler: close stale runs", "error", reapErr)
	} else if reaped > 0 {
		slog.InfoContext(ctx, "publish scheduler: closed stale runs", "count", reaped)
	}

	due, err := s.repo.ListDueTargets(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range due {
		// Recorded before the job becomes runnable so it cannot overwrite the
		// outcome of a fast run, and so the target is not picked again before
		// the run starts; ExecuteRun overwrites it with the final status.
		if setErr := s.repo.SetTargetLastRun(ctx, t.ID, publishRunPending, nil); setErr != nil {
			slog.WarnContext(ctx, "publish scheduler: set last run", "target_id", t.ID, "error", setErr)
			continue
		}
		if _, runErr := s.enqueueRun(ctx, t, nil); runErr != nil {
			if errors.Is(runErr, apperr.ErrConflict) {
				continue // a manual run was admitted first
			}
			slog.WarnContext(ctx, "publish scheduler: enqueue", "target_id", t.ID, "error", runErr)
			msg := "could not enqueue run"
			if setErr := s.repo.SetTargetLastRun(ctx, t.ID, publishStatusFailed, &msg); setErr != nil {
				slog.WarnContext(ctx, "publish scheduler: set last run", "target_id", t.ID, "error", setErr)
			}
			continue
		}
		n++
	}
	return n, nil
}

func (s *publishService) GetRun(ctx context.Context, workspaceID, runID string) (*PublishRunDTO, error) {
	run, err := s.repo.GetRun(ctx, workspaceID, runID)
	if err != nil {
		return nil, err
	}
	return publishRunToDTO(run), nil
}

func (s *publishService) ListRuns(
	ctx context.Context,
	workspaceID, id string,
	limit, offset int,
) ([]*PublishRunDTO, error) {
	if _, err := s.repo.GetTarget(ctx, workspaceID, id); err != nil {
		return nil, err
	}
	runs, err := s.repo.ListRuns(ctx, id, limit, offset)
	if err != nil {
		return nil, err
	}
	return mapDTOs(runs, publishRunToDTO), nil
}

func (s *publishService) ListItems(ctx context.Context, workspaceID, id string) ([]*PublishItemDTO, error) {
	if _, err := s.repo.GetTarget(ctx, workspaceID, id); err != nil {
		return nil, err
	}
	items, err := s.repo.ListItems(ctx, id)
	if err != nil {
		return nil, err
	}
	return mapDTOs(items, func(it repository.PublishItem) *PublishItemDTO {
		return &PublishItemDTO{
			AssetID:   it.AssetID,
			RemoteID:  it.RemoteID,
			RemoteURL: it.RemoteURL,
			SyncedAt:  it.SyncedAt,
		}
	}), nil
}

func (s *publishService) ListRenditions(
	ctx context.Context,
	workspaceID, projectID string,
) ([]*PublishRenditionDTO, error) {
	if _, err := s.projects.GetByID(ctx, workspaceID, projectID); err != nil {
		return nil, err
	}
	cands, err := s.repo.ListCandidates(
		ctx,
		workspaceID,
		projectID,
		repository.PublishSelection{Type: repository.PublishSelectProject},
	)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*PublishRenditionDTO{}
	for _, c := range cands {
		seen := map[string]bool{}
		for _, v := range c.Variants {
			k := variantkey.Key(v.Type, v.TransformParams)
			if seen[k] {
				continue
			}
			seen[k] = true
			r, ok := byKey[k]
			if !ok {
				r = &PublishRenditionDTO{Key: k, Type: v.Type, Title: v.Title}
				byKey[k] = r
			}
			r.Count++
		}
	}
	out := []*PublishRenditionDTO{{Key: publishRenditionOriginal, Type: publishRenditionOriginal, Count: len(cands)}}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, byKey[k])
	}
	return out, nil
}

// PublishRunPayload is the job payload for queue.JobTypePublishRun.
type PublishRunPayload struct {
	PublishTargetID string `json:"publish_target_id"`
	PublishRunID    string `json:"publish_run_id"`
}

// resolvedCandidate is a candidate with its rendition and metadata resolved.
type resolvedCandidate struct {
	plan  publish.Candidate
	media publish.Media
	meta  publish.Meta
}

func (s *publishService) resolveCandidate(
	c repository.PublishCandidate,
	rendition string,
	fieldMap map[string]string,
) resolvedCandidate {
	rc := resolvedCandidate{plan: publish.Candidate{AssetID: c.AssetID}}

	key, contentHash, filename, mimeType, size := c.StorageKey, c.ContentHash, c.OriginalFilename, c.MimeType, c.Size
	if rendition != publishRenditionOriginal {
		var found *repository.Variant
		for i := range c.Variants {
			if variantkey.Key(c.Variants[i].Type, c.Variants[i].TransformParams) == rendition {
				found = &c.Variants[i]
				break
			}
		}
		if found == nil {
			return rc // Available=false: variant missing or not ready yet
		}
		key, contentHash = found.StorageKey, variantETag(*found)
		filename = embedVariantFilename(c.OriginalFilename, found.Type, found.StorageKey)
		mimeType, size = inferMimeTypeFromKey(found.StorageKey), 0
		if found.Size != nil {
			size = *found.Size
		}
	}

	field := func(name string) *string {
		fieldKey, mapped := fieldMap[name]
		if !mapped {
			return nil
		}
		v := c.Fields[fieldKey]
		return &v
	}
	// An unmapped title is never sent: WordPress names new uploads after the
	// file, and later syncs leave titles edited in WordPress alone. A mapped
	// but empty field falls back to the file name rather than blanking it.
	title := field("title")
	if title != nil && strings.TrimSpace(*title) == "" {
		base := strings.TrimSuffix(c.OriginalFilename, filepath.Ext(c.OriginalFilename))
		title = &base
	}
	rc.meta = publish.Meta{
		Title:       title,
		AltText:     field("alt_text"),
		Caption:     field("caption"),
		Description: field("description"),
	}
	storageKey := key
	rc.media = publish.Media{
		Filename: filename,
		MimeType: mimeType,
		Size:     size,
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			return s.storage.Get(ctx, storageKey)
		},
	}
	rc.plan = publish.Candidate{
		AssetID:     c.AssetID,
		Available:   true,
		ContentHash: contentHash,
		MetaHash:    publish.MetaHash(rc.meta),
	}
	return rc
}

// runState accumulates counters and error messages during ExecuteRun.
type runState struct {
	counts repository.PublishCounts
	errs   []string
}

func (r *runState) fail(assetID string, err error) {
	r.counts.Failed++
	r.note(fmt.Sprintf("asset %s: %s", assetID, err))
}

// note records a message without counting a failed item.
func (r *runState) note(msg string) {
	if len(r.errs) < publishMaxErrorsReported {
		r.errs = append(r.errs, msg)
	}
}

// ExecuteRun performs a publish run. Failures are recorded on the run and the
// target; the returned error is non-nil only when the run itself could not be
// loaded, so the job queue does not blindly retry a run that already reported
// its outcome (users re-run from the UI instead).
func (s *publishService) ExecuteRun(ctx context.Context, workspaceID, targetID, runID string) error {
	t, err := s.repo.GetTarget(ctx, workspaceID, targetID)
	if err != nil {
		return fmt.Errorf("publish: load target %s: %w", targetID, err)
	}
	if _, stepErr := s.repo.GetRun(ctx, workspaceID, runID); stepErr != nil {
		return fmt.Errorf("publish: load run %s: %w", runID, stepErr)
	}
	started, stepErr := s.repo.StartRun(ctx, runID)
	if stepErr != nil {
		return fmt.Errorf("publish: start run %s: %w", runID, stepErr)
	}
	if !started {
		// Redelivered job: the run already started (or finished) elsewhere.
		// Running it again would race the first attempt on the same mappings.
		slog.WarnContext(ctx, "publish: run is not pending, skipping", "run_id", runID)
		return nil
	}

	state := &runState{}
	runErr := s.execute(ctx, t, runID, state)
	s.finish(ctx, t.ID, runID, state, runErr)
	return nil
}

func (s *publishService) execute(ctx context.Context, t repository.PublishTarget, runID string, st *runState) error {
	conn, err := s.connectorFor(t)
	if err != nil {
		return err
	}
	if stepErr := conn.Validate(ctx); stepErr != nil {
		return stepErr
	}
	if stepErr := s.retryPendingDeletes(ctx, conn, t.ID, st); stepErr != nil {
		return stepErr
	}
	fieldMap := map[string]string{}
	if stepErr := json.Unmarshal([]byte(t.FieldMap), &fieldMap); stepErr != nil {
		return fmt.Errorf("decode field map: %w", stepErr)
	}
	sel := repository.PublishSelection{Type: t.SelectionType}
	if t.SelectionValue != nil {
		sel.Value = *t.SelectionValue
	}
	cands, err := s.repo.ListCandidates(ctx, t.WorkspaceID, t.ProjectID, sel)
	if err != nil {
		return err
	}
	items, err := s.repo.ListItems(ctx, t.ID)
	if err != nil {
		return err
	}

	resolved := make(map[string]resolvedCandidate, len(cands))
	planCands := make([]publish.Candidate, 0, len(cands))
	for _, c := range cands {
		rc := s.resolveCandidate(c, t.Rendition, fieldMap)
		resolved[c.AssetID] = rc
		planCands = append(planCands, rc.plan)
	}
	planItems := make([]publish.Item, 0, len(items))
	for _, it := range items {
		planItems = append(planItems, publish.Item{
			AssetID:     it.AssetID,
			RemoteID:    it.RemoteID,
			RemoteURL:   it.RemoteURL,
			ContentHash: it.ContentHash,
			MetaHash:    it.MetaHash,
		})
	}

	deleteRemote := t.DeleteRemote
	if deleteRemote && len(cands) == 0 && len(items) > 0 {
		// An empty selection almost always means a misconfiguration (deleted
		// folder, renamed tag); never treat it as "delete everything".
		deleteRemote = false
		st.errs = append(st.errs, fmt.Sprintf(
			"selection is empty; kept %d previously published items instead of deleting them", len(items)))
	}
	actions := publish.Plan(planCands, planItems, deleteRemote)
	st.counts.Total = int64(len(actions))

	for i, a := range actions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if actErr := s.apply(ctx, conn, t, a, resolved[a.AssetID], st); errors.Is(actErr, publish.ErrUnauthorized) {
			return actErr
		}
		if (i+1)%publishProgressEvery == 0 {
			if pErr := s.repo.UpdateRunProgress(ctx, runID, st.counts); pErr != nil {
				slog.WarnContext(ctx, "publish: update progress", "run_id", runID, "error", pErr)
			}
		}
	}
	return nil
}

// retryPendingDeletes removes remote media whose deletion an earlier run
// requested but could not confirm. It returns only ErrUnauthorized-class
// errors, so the run aborts on bad credentials.
func (s *publishService) retryPendingDeletes(
	ctx context.Context,
	conn publish.Connector,
	targetID string,
	st *runState,
) error {
	pending, err := s.repo.ListPendingDeletes(ctx, targetID)
	if err != nil {
		return err
	}
	for _, remoteID := range pending {
		if delErr := conn.Delete(ctx, remoteID); delErr != nil {
			if errors.Is(delErr, publish.ErrUnauthorized) {
				return delErr
			}
			st.note(fmt.Sprintf("delete replaced media %s: %s", remoteID, delErr))
			continue
		}
		if rmErr := s.repo.RemovePendingDelete(ctx, targetID, remoteID); rmErr != nil {
			st.note(fmt.Sprintf("record deletion of media %s: %s", remoteID, rmErr))
			continue
		}
		st.counts.Deleted++
	}
	return nil
}

// durable runs a bookkeeping write that must survive the job context being
// cancelled: once the remote has accepted a change, failing to record it
// would make the next run repeat it (e.g. upload a duplicate).
func durable(ctx context.Context, write func(context.Context) error) error {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishRecordTimeout)
	defer cancel()
	return write(recordCtx)
}

func itemFor(targetID, assetID string, remote publish.Remote, contentHash, metaHash string) repository.PublishItem {
	return repository.PublishItem{
		PublishTargetID: targetID,
		AssetID:         assetID,
		RemoteID:        remote.ID,
		RemoteURL:       remote.URL,
		ContentHash:     contentHash,
		MetaHash:        metaHash,
	}
}

// apply performs one planned action, updating counters. It returns the
// action's error so the caller can abort on ErrUnauthorized.
func (s *publishService) apply(
	ctx context.Context,
	conn publish.Connector,
	t repository.PublishTarget,
	a publish.Action,
	rc resolvedCandidate,
	st *runState,
) error {
	record := func(remote publish.Remote, metaHash string) error {
		return durable(ctx, func(ctx context.Context) error {
			return s.repo.UpsertItem(ctx, itemFor(t.ID, a.AssetID, remote, rc.plan.ContentHash, metaHash))
		})
	}

	switch a.Kind {
	case publish.ActionSkip:
		st.counts.Skipped++
		return nil

	case publish.ActionCreate, publish.ActionReplace:
		return s.applyUpload(ctx, conn, t, a, rc, st, record)

	case publish.ActionUpdateMeta:
		if err := conn.UpdateMeta(ctx, a.Previous.RemoteID, rc.meta); err != nil {
			st.fail(a.AssetID, err)
			return err
		}
		if err := s.repo.UpsertItem(ctx, repository.PublishItem{
			PublishTargetID: t.ID,
			AssetID:         a.AssetID,
			RemoteID:        a.Previous.RemoteID,
			RemoteURL:       a.Previous.RemoteURL,
			ContentHash:     a.Previous.ContentHash,
			MetaHash:        rc.plan.MetaHash,
		}); err != nil {
			st.fail(a.AssetID, err)
			return err
		}
		st.counts.Updated++
		return nil

	case publish.ActionRemove:
		if err := conn.Delete(ctx, a.Previous.RemoteID); err != nil {
			st.fail(a.AssetID, err)
			return err
		}
		if err := s.repo.DeleteItem(ctx, t.ID, a.AssetID); err != nil {
			st.fail(a.AssetID, err)
			return err
		}
		st.counts.Deleted++
		return nil
	}
	return nil
}

// applyUpload uploads a new or replaced file, records the mapping, and (for
// replacements with delete_remote) removes the old media, keeping it as a
// pending delete until the remote confirms.
func (s *publishService) applyUpload(
	ctx context.Context,
	conn publish.Connector,
	t repository.PublishTarget,
	a publish.Action,
	rc resolvedCandidate,
	st *runState,
	record func(publish.Remote, string) error,
) error {
	remote, err := conn.Create(ctx, rc.media, rc.meta)
	if remote.ID == "" {
		st.fail(a.AssetID, err)
		return err
	}
	metaHash := rc.plan.MetaHash
	if err != nil {
		metaHash = "" // uploaded but metadata failed: retried next run
		st.fail(a.AssetID, err)
	}
	replacing := a.Kind == publish.ActionReplace && t.DeleteRemote && a.Previous != nil
	var recErr error
	if replacing {
		// The mapping moves to the new media and the old media is queued for
		// deletion in one transaction: a queued delete must never target the
		// media the mapping still points at. The queue entry is retried every
		// run until the remote confirms the deletion.
		recErr = durable(ctx, func(ctx context.Context) error {
			return s.repo.ReplaceItem(ctx, itemFor(t.ID, a.AssetID, remote, rc.plan.ContentHash, metaHash),
				a.Previous.RemoteID)
		})
	} else {
		recErr = record(remote, metaHash)
	}
	if recErr != nil {
		st.fail(a.AssetID, recErr)
		return recErr
	}
	if replacing {
		if delErr := conn.Delete(ctx, a.Previous.RemoteID); delErr != nil {
			st.fail(a.AssetID, fmt.Errorf("delete replaced media %s (will retry): %w", a.Previous.RemoteID, delErr))
		} else if rmErr := s.repo.RemovePendingDelete(ctx, t.ID, a.Previous.RemoteID); rmErr != nil {
			// Harmless: the next run deletes it again and WordPress
			// treats an already-deleted item as success.
			slog.WarnContext(ctx, "publish: clear pending delete", "remote_id", a.Previous.RemoteID, "error", rmErr)
		}
	}
	if err == nil {
		if a.Kind == publish.ActionCreate {
			st.counts.Created++
		} else {
			st.counts.Updated++
		}
	}
	return err
}

// finish records the run outcome on the run and its target.
func (s *publishService) finish(ctx context.Context, targetID, runID string, st *runState, runErr error) {
	runStatus, targetStatus := publishRunDone, publishStatusOK
	switch {
	case runErr != nil:
		runStatus, targetStatus = publishRunFailed, publishStatusFailed
		st.errs = append([]string{runErr.Error()}, st.errs...)
	case st.counts.Failed > 0 && st.counts.Failed == st.counts.Total-st.counts.Skipped:
		runStatus, targetStatus = publishRunFailed, publishStatusFailed
	case st.counts.Failed > 0 || len(st.errs) > 0:
		targetStatus = publishStatusPartial
	}

	var msg *string
	if len(st.errs) > 0 {
		m := strings.Join(st.errs, "; ")
		msg = &m
	}
	// Use a fresh context: the job context may be cancelled (shutdown), and
	// the outcome must still be recorded.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishRecordTimeout)
	defer cancel()
	if err := s.repo.FinishRun(recordCtx, runID, runStatus, st.counts, msg); err != nil {
		slog.ErrorContext(ctx, "publish: finish run", "run_id", runID, "error", err)
	}
	if err := s.repo.SetTargetLastRun(recordCtx, targetID, targetStatus, msg); err != nil {
		slog.ErrorContext(ctx, "publish: set target last run", "target_id", targetID, "error", err)
	}
}

func publishRunToDTO(r repository.PublishRun) *PublishRunDTO {
	return &PublishRunDTO{
		ID:              r.ID,
		PublishTargetID: r.PublishTargetID,
		TriggeredBy:     r.TriggeredBy,
		Status:          r.Status,
		Counts:          r.Counts,
		Error:           r.Error,
		StartedAt:       r.StartedAt,
		CompletedAt:     r.CompletedAt,
		CreatedAt:       r.CreatedAt,
	}
}
