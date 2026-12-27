package reposqlc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// PublishRepo handles persistence for publish targets, their runs, the
// asset → remote item mapping, and candidate selection.
type PublishRepo struct {
	d *db.DB
}

// NewPublishRepo returns a PublishRepo backed by SQLite.
func NewPublishRepo(d *db.DB) *PublishRepo {
	return &PublishRepo{d: d}
}

func publishNotFound(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return apperr.ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (r *PublishRepo) CreateTarget(ctx context.Context, t repository.PublishTarget) (repository.PublishTarget, error) {
	row, err := r.d.WQ.CreatePublishTarget(ctx, dbgen.CreatePublishTargetParams{
		ID:             t.ID,
		WorkspaceID:    t.WorkspaceID,
		ProjectID:      t.ProjectID,
		CreatedBy:      t.CreatedBy,
		Label:          t.Label,
		TargetType:     t.TargetType,
		TargetConfig:   t.TargetConfig,
		SelectionType:  t.SelectionType,
		SelectionValue: t.SelectionValue,
		Rendition:      t.Rendition,
		FieldMap:       t.FieldMap,
		DeleteRemote:   boolToInt(t.DeleteRemote),
		ScheduleType:   t.ScheduleType,
		QuietMinutes:   t.QuietMinutes,
		Enabled:        boolToInt(t.Enabled),
	})
	if err != nil {
		return repository.PublishTarget{}, fmt.Errorf("create publish target: %w", err)
	}
	return toPublishTarget(row), nil
}

// GetTarget returns apperr.ErrNotFound unless the target exists in workspaceID.
func (r *PublishRepo) GetTarget(ctx context.Context, workspaceID, id string) (repository.PublishTarget, error) {
	row, err := r.d.RQ.GetPublishTarget(ctx, dbgen.GetPublishTargetParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return repository.PublishTarget{}, publishNotFound(err, "get publish target")
	}
	return toPublishTarget(row), nil
}

func (r *PublishRepo) ListTargets(ctx context.Context, workspaceID string) ([]repository.PublishTarget, error) {
	rows, err := r.d.RQ.ListPublishTargets(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list publish targets: %w", err)
	}
	out := make([]repository.PublishTarget, 0, len(rows))
	for _, row := range rows {
		out = append(out, toPublishTarget(row))
	}
	return out, nil
}

// UpdateTarget saves t only if the stored (encrypted) target config is
// still readConfig, the value the caller read; otherwise it returns
// apperr.ErrConflict, so a stale edit cannot restore an old destination.
func (r *PublishRepo) UpdateTarget(
	ctx context.Context,
	t repository.PublishTarget,
	readConfig string,
) (repository.PublishTarget, error) {
	row, err := r.d.WQ.UpdatePublishTarget(ctx, dbgen.UpdatePublishTargetParams{
		Label:          t.Label,
		TargetConfig:   t.TargetConfig,
		SelectionType:  t.SelectionType,
		SelectionValue: t.SelectionValue,
		Rendition:      t.Rendition,
		FieldMap:       t.FieldMap,
		DeleteRemote:   boolToInt(t.DeleteRemote),
		ScheduleType:   t.ScheduleType,
		QuietMinutes:   t.QuietMinutes,
		Enabled:        boolToInt(t.Enabled),
		ID:             t.ID,
		WorkspaceID:    t.WorkspaceID,
		TargetConfig_2: readConfig,
	})
	if err != nil {
		return repository.PublishTarget{}, r.updateRefused(ctx, t, err,
			"the target's configuration changed meanwhile; reload and try again")
	}
	return toPublishTarget(row), nil
}

// UpdateTargetMovingSite is UpdateTarget for a change of destination: it
// also applies only while the target has no mapping, active run or
// pending delete, checked atomically, and returns apperr.ErrConflict
// otherwise.
func (r *PublishRepo) UpdateTargetMovingSite(
	ctx context.Context,
	t repository.PublishTarget,
	readConfig string,
) (repository.PublishTarget, error) {
	row, err := r.d.WQ.UpdatePublishTargetMovingSite(ctx, dbgen.UpdatePublishTargetMovingSiteParams{
		Label:          t.Label,
		TargetConfig:   t.TargetConfig,
		SelectionType:  t.SelectionType,
		SelectionValue: t.SelectionValue,
		Rendition:      t.Rendition,
		FieldMap:       t.FieldMap,
		DeleteRemote:   boolToInt(t.DeleteRemote),
		ScheduleType:   t.ScheduleType,
		QuietMinutes:   t.QuietMinutes,
		Enabled:        boolToInt(t.Enabled),
		ID:             t.ID,
		WorkspaceID:    t.WorkspaceID,
		TargetConfig_2: readConfig,
	})
	if err != nil {
		return repository.PublishTarget{}, r.updateRefused(ctx, t, err,
			"this target has already published to its site, or its configuration changed meanwhile; "+
				"create a new target to publish elsewhere")
	}
	return toPublishTarget(row), nil
}

// updateRefused maps a conditional target update that matched no row to
// ErrNotFound (the target is gone) or ErrConflict (a guard refused it).
func (r *PublishRepo) updateRefused(ctx context.Context, t repository.PublishTarget, err error, why string) error {
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("update publish target: %w", err)
	}
	if _, getErr := r.GetTarget(ctx, t.WorkspaceID, t.ID); getErr != nil {
		return getErr
	}
	return fmt.Errorf("%s: %w", why, apperr.ErrConflict)
}

func (r *PublishRepo) DeleteTarget(ctx context.Context, workspaceID, id string) error {
	n, err := r.d.WQ.DeletePublishTarget(ctx, dbgen.DeletePublishTargetParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return fmt.Errorf("delete publish target: %w", err)
	}
	if n == 0 {
		return apperr.ErrNotFound
	}
	return nil
}

// SetTargetLastRun records the outcome of a run, stamping last_run_at with
// the database clock.
func (r *PublishRepo) SetTargetLastRun(ctx context.Context, id, status string, lastError *string) error {
	if err := r.d.WQ.SetPublishTargetLastRun(ctx, dbgen.SetPublishTargetLastRunParams{
		LastRunStatus: &status,
		LastError:     lastError,
		ID:            id,
	}); err != nil {
		return fmt.Errorf("set publish target last run: %w", err)
	}
	return nil
}

// ListDueTargets returns enabled after_quiet targets whose last run is at
// least quiet_minutes old and whose project had no asset updates in that
// window, with no active run.
func (r *PublishRepo) ListDueTargets(ctx context.Context) ([]repository.PublishTarget, error) {
	rows, err := r.d.RQ.ListDuePublishTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list due publish targets: %w", err)
	}
	out := make([]repository.PublishTarget, 0, len(rows))
	for _, row := range rows {
		out = append(out, toPublishTarget(row))
	}
	return out, nil
}

// CountActiveRuns counts pending or running runs of a target.
func (r *PublishRepo) CountActiveRuns(ctx context.Context, targetID string) (int64, error) {
	// Read from the writer so a run created a moment ago is always visible.
	n, err := r.d.WQ.CountActivePublishRuns(ctx, targetID)
	if err != nil {
		return 0, fmt.Errorf("count active publish runs: %w", err)
	}
	return n, nil
}

// CreateRun returns apperr.ErrConflict when the target already has a
// pending or running run (enforced by a unique index).
func (r *PublishRepo) CreateRun(ctx context.Context, run repository.PublishRun) (repository.PublishRun, error) {
	row, err := r.d.WQ.CreatePublishRun(ctx, dbgen.CreatePublishRunParams{
		ID:              run.ID,
		PublishTargetID: run.PublishTargetID,
		WorkspaceID:     run.WorkspaceID,
		TriggeredBy:     run.TriggeredBy,
	})
	if err != nil {
		if isUniqueConstraintErr(err) {
			return repository.PublishRun{}, fmt.Errorf(
				"publish target already has an active run: %w",
				apperr.ErrConflict,
			)
		}
		return repository.PublishRun{}, fmt.Errorf("create publish run: %w", err)
	}
	return toPublishRun(row), nil
}

func (r *PublishRepo) GetRun(ctx context.Context, workspaceID, id string) (repository.PublishRun, error) {
	row, err := r.d.WQ.GetPublishRun(ctx, dbgen.GetPublishRunParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return repository.PublishRun{}, publishNotFound(err, "get publish run")
	}
	return toPublishRun(row), nil
}

func (r *PublishRepo) ListRuns(
	ctx context.Context,
	targetID string,
	limit, offset int,
) ([]repository.PublishRun, error) {
	rows, err := r.d.RQ.ListPublishRuns(ctx, dbgen.ListPublishRunsParams{
		PublishTargetID: targetID,
		Limit:           int64(limit),
		Offset:          int64(offset),
	})
	if err != nil {
		return nil, fmt.Errorf("list publish runs: %w", err)
	}
	out := make([]repository.PublishRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, toPublishRun(row))
	}
	return out, nil
}

// StartRun moves a pending run to running. It reports false, without
// error, when the run was not pending (already started or finished).
func (r *PublishRepo) StartRun(ctx context.Context, id string) (bool, error) {
	n, err := r.d.WQ.StartPublishRun(ctx, id)
	if err != nil {
		return false, fmt.Errorf("start publish run: %w", err)
	}
	return n > 0, nil
}

// sqliteAgo formats d as a negative SQLite datetime modifier, e.g. "-120 minutes".
func sqliteAgo(d time.Duration) string {
	return "-" + strconv.FormatInt(int64(d/time.Minute), 10) + " minutes"
}

// FailStaleRuns marks as failed the runs that have been running longer
// than runningFor, or pending longer than pendingFor, and returns how many.
// Each reaped run's failure is also recorded on its target, unless the
// target has a newer run.
func (r *PublishRepo) FailStaleRuns(
	ctx context.Context,
	runningFor, pendingFor time.Duration,
	msg string,
) (int64, error) {
	var reapedCount int64
	err := r.d.InTx(ctx, func(tx *db.DB) error {
		qtx := tx.WQ
		running, err := qtx.FailStaleRunningPublishRuns(ctx, dbgen.FailStaleRunningPublishRunsParams{
			Error: &msg, Datetime: sqliteAgo(runningFor),
		})
		if err != nil {
			return fmt.Errorf("fail stale running publish runs: %w", err)
		}
		pending, err := qtx.FailStalePendingPublishRuns(ctx, dbgen.FailStalePendingPublishRunsParams{
			Error: &msg, Datetime: sqliteAgo(pendingFor),
		})
		if err != nil {
			return fmt.Errorf("fail stale pending publish runs: %w", err)
		}
		reaped := make([]dbgen.FailStaleRunningPublishRunsRow, 0, len(running)+len(pending))
		reaped = append(reaped, running...)
		for _, p := range pending {
			reaped = append(reaped, dbgen.FailStaleRunningPublishRunsRow(p))
		}
		// The target still shows the reaped run as in progress (or the outcome
		// before it); record the failure unless a newer run has taken over.
		for _, run := range reaped {
			newer, countErr := qtx.CountNewerPublishRuns(ctx, run.ID)
			if countErr != nil {
				return fmt.Errorf("check newer runs: %w", countErr)
			}
			if newer > 0 {
				continue
			}
			if updErr := qtx.FailPublishTargetForStaleRun(ctx, dbgen.FailPublishTargetForStaleRunParams{
				LastError: &msg, ID: run.PublishTargetID,
			}); updErr != nil {
				return fmt.Errorf("update target: %w", updErr)
			}
		}
		reapedCount = int64(len(reaped))
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("fail stale publish runs: %w", err)
	}
	return reapedCount, nil
}

func (r *PublishRepo) UpdateRunProgress(ctx context.Context, id string, c repository.PublishCounts) error {
	if err := r.d.WQ.UpdatePublishRunProgress(ctx, dbgen.UpdatePublishRunProgressParams{
		ItemsTotal:   c.Total,
		ItemsCreated: c.Created,
		ItemsUpdated: c.Updated,
		ItemsSkipped: c.Skipped,
		ItemsDeleted: c.Deleted,
		ItemsFailed:  c.Failed,
		ID:           id,
	}); err != nil {
		return fmt.Errorf("update publish run progress: %w", err)
	}
	return nil
}

func (r *PublishRepo) FinishRun(
	ctx context.Context,
	id, status string,
	c repository.PublishCounts,
	errMsg *string,
) error {
	if err := r.d.WQ.FinishPublishRun(ctx, dbgen.FinishPublishRunParams{
		Status:       status,
		ItemsTotal:   c.Total,
		ItemsCreated: c.Created,
		ItemsUpdated: c.Updated,
		ItemsSkipped: c.Skipped,
		ItemsDeleted: c.Deleted,
		ItemsFailed:  c.Failed,
		Error:        errMsg,
		ID:           id,
	}); err != nil {
		return fmt.Errorf("finish publish run: %w", err)
	}
	return nil
}

func (r *PublishRepo) ListItems(ctx context.Context, targetID string) ([]repository.PublishItem, error) {
	rows, err := r.d.WQ.ListPublishItems(ctx, targetID)
	if err != nil {
		return nil, fmt.Errorf("list publish items: %w", err)
	}
	out := make([]repository.PublishItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, repository.PublishItem{
			PublishTargetID: row.PublishTargetID,
			AssetID:         row.AssetID,
			RemoteID:        row.RemoteID,
			RemoteURL:       row.RemoteUrl,
			ContentHash:     row.ContentHash,
			MetaHash:        row.MetaHash,
			SyncedAt:        row.SyncedAt,
		})
	}
	return out, nil
}

func upsertItemParams(it repository.PublishItem) dbgen.UpsertPublishItemParams {
	return dbgen.UpsertPublishItemParams{
		PublishTargetID: it.PublishTargetID,
		AssetID:         it.AssetID,
		RemoteID:        it.RemoteID,
		RemoteUrl:       it.RemoteURL,
		ContentHash:     it.ContentHash,
		MetaHash:        it.MetaHash,
	}
}

// ReplaceItem moves an asset's mapping to a new remote item and queues
// the previous remote item for deletion, atomically: either both change
// or neither does. Pending deletes are remote media whose removal was
// requested but not yet confirmed by the remote.
func (r *PublishRepo) ReplaceItem(ctx context.Context, it repository.PublishItem, previousRemoteID string) error {
	err := r.d.InTx(ctx, func(tx *db.DB) error {
		if err := tx.WQ.AddPublishPendingDelete(ctx, dbgen.AddPublishPendingDeleteParams{
			PublishTargetID: it.PublishTargetID, RemoteID: previousRemoteID,
		}); err != nil {
			return fmt.Errorf("queue delete: %w", err)
		}
		if err := tx.WQ.UpsertPublishItem(ctx, upsertItemParams(it)); err != nil {
			return fmt.Errorf("upsert: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("replace publish item: %w", err)
	}
	return nil
}

func (r *PublishRepo) UpsertItem(ctx context.Context, it repository.PublishItem) error {
	if err := r.d.WQ.UpsertPublishItem(ctx, upsertItemParams(it)); err != nil {
		return fmt.Errorf("upsert publish item: %w", err)
	}
	return nil
}

func (r *PublishRepo) DeleteItem(ctx context.Context, targetID, assetID string) error {
	if err := r.d.WQ.DeletePublishItem(ctx, dbgen.DeletePublishItemParams{
		PublishTargetID: targetID,
		AssetID:         assetID,
	}); err != nil {
		return fmt.Errorf("delete publish item: %w", err)
	}
	return nil
}

func (r *PublishRepo) ListPendingDeletes(ctx context.Context, targetID string) ([]string, error) {
	ids, err := r.d.RQ.ListPublishPendingDeletes(ctx, targetID)
	if err != nil {
		return nil, fmt.Errorf("list publish pending deletes: %w", err)
	}
	return ids, nil
}

func (r *PublishRepo) RemovePendingDelete(ctx context.Context, targetID, remoteID string) error {
	if err := r.d.WQ.RemovePublishPendingDelete(ctx, dbgen.RemovePublishPendingDeleteParams{
		PublishTargetID: targetID, RemoteID: remoteID,
	}); err != nil {
		return fmt.Errorf("remove publish pending delete: %w", err)
	}
	return nil
}

// candidateFilters maps a selection type to the extra WHERE clause applied to
// the base candidate query. Each takes exactly the args built in selectionArgs.
var candidateFilters = map[string]string{
	repository.PublishSelectProject: "",
	repository.PublishSelectFolder: ` AND a.folder_id IN (
		WITH RECURSIVE sub(id) AS (
			SELECT id FROM folders WHERE id = ? AND project_id = a.project_id
			UNION ALL
			SELECT f.id FROM folders f JOIN sub ON f.parent_id = sub.id
		) SELECT id FROM sub)`,
	repository.PublishSelectCollection: ` AND a.id IN (
		SELECT ca.asset_id FROM collection_assets ca
		JOIN collections c ON c.id = ca.collection_id
		WHERE c.id = ? AND c.workspace_id = a.workspace_id)`,
	repository.PublishSelectTag: ` AND a.id IN (
		SELECT at.asset_id FROM asset_tags at
		JOIN tags t ON t.id = at.tag_id
		WHERE t.name = ? AND t.workspace_id = a.workspace_id)`,
}

// ListCandidates returns the assets of projectID matching sel, each with
// its current version, ready variants and asset-scope field values.
func (r *PublishRepo) ListCandidates(
	ctx context.Context,
	workspaceID, projectID string,
	sel repository.PublishSelection,
) ([]repository.PublishCandidate, error) {
	filter, ok := candidateFilters[sel.Type]
	if !ok {
		return nil, fmt.Errorf("list publish candidates: unknown selection %q: %w", sel.Type, apperr.ErrInvalidInput)
	}
	args := []any{workspaceID, projectID}
	if sel.Type != repository.PublishSelectProject {
		args = append(args, sel.Value)
	}
	// filter comes from the fixed candidateFilters map, never from input.
	rows, err := r.d.R().QueryContext(ctx, `
		SELECT a.id, a.original_filename, v.id, v.storage_key, v.content_hash, v.mime_type, v.size
		FROM assets a
		JOIN asset_versions v ON v.id = a.current_version_id
		WHERE a.workspace_id = ? AND a.project_id = ? AND v.deleted_at IS NULL`+filter+`
		ORDER BY a.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list publish candidates: %w", err)
	}
	defer rows.Close()

	var out []repository.PublishCandidate
	index := map[string]int{}        // asset id → position in out
	byVersion := map[string]string{} // version id → asset id
	for rows.Next() {
		var c repository.PublishCandidate
		if scanErr := rows.Scan(
			&c.AssetID, &c.OriginalFilename, &c.VersionID, &c.StorageKey, &c.ContentHash, &c.MimeType, &c.Size,
		); scanErr != nil {
			return nil, fmt.Errorf("scan publish candidate: %w", scanErr)
		}
		c.Fields = map[string]string{}
		index[c.AssetID] = len(out)
		byVersion[c.VersionID] = c.AssetID
		out = append(out, c)
	}
	if qErr := rows.Err(); qErr != nil {
		return nil, fmt.Errorf("iterate publish candidates: %w", qErr)
	}
	if len(out) == 0 {
		return out, nil
	}
	if qErr := r.attachVariants(ctx, workspaceID, projectID, out, index, byVersion); qErr != nil {
		return nil, qErr
	}
	if qErr := r.attachFields(ctx, workspaceID, projectID, out, index); qErr != nil {
		return nil, qErr
	}
	return out, nil
}

// attachVariants loads ready variants of every current version in the project
// in one query and attaches those belonging to selected candidates.
func (r *PublishRepo) attachVariants(
	ctx context.Context,
	workspaceID, projectID string,
	out []repository.PublishCandidate,
	index map[string]int,
	byVersion map[string]string,
) error {
	rows, err := r.d.R().QueryContext(ctx, `
		SELECT vr.id, vr.workspace_id, vr.asset_version_id, vr.type, vr.storage_key, vr.transform_params, vr.size,
		       vr.status, vr.thumbnail_key, vr.thumbnail_content_type, vr.title, vr.is_shared, vr.content_hash,
		       vr.created_at
		FROM variants vr
		JOIN assets a ON a.current_version_id = vr.asset_version_id
		WHERE a.workspace_id = ? AND a.project_id = ? AND vr.status = 'ready'
		ORDER BY vr.created_at ASC, vr.id ASC`, workspaceID, projectID)
	if err != nil {
		return fmt.Errorf("list publish candidate variants: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		v, scanErr := scanVariant(rows)
		if scanErr != nil {
			return fmt.Errorf("scan publish candidate variant: %w", scanErr)
		}
		if assetID, ok := byVersion[v.AssetVersionID]; ok {
			i := index[assetID]
			out[i].Variants = append(out[i].Variants, v)
		}
	}
	if qErr := rows.Err(); qErr != nil {
		return fmt.Errorf("iterate publish candidate variants: %w", qErr)
	}
	return nil
}

// attachFields loads asset-scope custom field values for the project's assets.
func (r *PublishRepo) attachFields(
	ctx context.Context,
	workspaceID, projectID string,
	out []repository.PublishCandidate,
	index map[string]int,
) error {
	rows, err := r.d.R().QueryContext(ctx, `
		SELECT afv.asset_id, fd.key, afv.value_text, afv.value_number, afv.value_date, afv.value_boolean
		FROM asset_field_values afv
		JOIN field_definitions fd ON fd.id = afv.field_id
		JOIN assets a ON a.id = afv.asset_id
		WHERE a.workspace_id = ? AND a.project_id = ?
		  AND fd.scope = 'asset' AND fd.deleted_at IS NULL`, workspaceID, projectID)
	if err != nil {
		return fmt.Errorf("list publish candidate fields: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			assetID, key string
			text, date   *string
			number       *float64
			boolean      *int64
		)
		if scanErr := rows.Scan(&assetID, &key, &text, &number, &date, &boolean); scanErr != nil {
			return fmt.Errorf("scan publish candidate field: %w", scanErr)
		}
		i, ok := index[assetID]
		if !ok {
			continue
		}
		switch {
		case text != nil:
			out[i].Fields[key] = *text
		case number != nil:
			out[i].Fields[key] = strconv.FormatFloat(*number, 'f', -1, 64)
		case date != nil:
			out[i].Fields[key] = *date
		case boolean != nil:
			out[i].Fields[key] = strconv.FormatBool(*boolean != 0)
		}
	}
	if qErr := rows.Err(); qErr != nil {
		return fmt.Errorf("iterate publish candidate fields: %w", qErr)
	}
	return nil
}

func toPublishTarget(t dbgen.PublishTarget) repository.PublishTarget {
	return repository.PublishTarget{
		ID:             t.ID,
		WorkspaceID:    t.WorkspaceID,
		ProjectID:      t.ProjectID,
		CreatedBy:      t.CreatedBy,
		Label:          t.Label,
		TargetType:     t.TargetType,
		TargetConfig:   t.TargetConfig,
		SelectionType:  t.SelectionType,
		SelectionValue: t.SelectionValue,
		Rendition:      t.Rendition,
		FieldMap:       t.FieldMap,
		DeleteRemote:   t.DeleteRemote != 0,
		ScheduleType:   t.ScheduleType,
		QuietMinutes:   t.QuietMinutes,
		Enabled:        t.Enabled != 0,
		LastRunAt:      t.LastRunAt,
		LastRunStatus:  t.LastRunStatus,
		LastError:      t.LastError,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
	}
}

func toPublishRun(r dbgen.PublishRun) repository.PublishRun {
	return repository.PublishRun{
		ID:              r.ID,
		PublishTargetID: r.PublishTargetID,
		WorkspaceID:     r.WorkspaceID,
		TriggeredBy:     r.TriggeredBy,
		Status:          r.Status,
		Counts: repository.PublishCounts{
			Total:   r.ItemsTotal,
			Created: r.ItemsCreated,
			Updated: r.ItemsUpdated,
			Skipped: r.ItemsSkipped,
			Deleted: r.ItemsDeleted,
			Failed:  r.ItemsFailed,
		},
		Error:       r.Error,
		StartedAt:   r.StartedAt,
		CompletedAt: r.CompletedAt,
		CreatedAt:   r.CreatedAt,
	}
}
