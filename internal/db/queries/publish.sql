-- name: CreatePublishTarget :one
INSERT INTO publish_targets (
    id, workspace_id, project_id, created_by, label, target_type, target_config,
    selection_type, selection_value, rendition, field_map, delete_remote,
    schedule_type, quiet_minutes, enabled
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetPublishTarget :one
SELECT * FROM publish_targets WHERE id = ? AND workspace_id = ?;

-- name: ListPublishTargets :many
SELECT * FROM publish_targets WHERE workspace_id = ? ORDER BY created_at ASC;

-- name: UpdatePublishTarget :one
-- The last parameter is the (encrypted) target_config the caller read: a
-- concurrent config change makes this match no row, so a stale edit cannot
-- write an old destination back.
UPDATE publish_targets SET
    label = ?, target_config = ?, selection_type = ?, selection_value = ?,
    rendition = ?, field_map = ?, delete_remote = ?, schedule_type = ?,
    quiet_minutes = ?, enabled = ?, updated_at = datetime('now')
WHERE id = ? AND workspace_id = ? AND target_config = ?
RETURNING *;

-- name: UpdatePublishTargetMovingSite :one
-- Same as UpdatePublishTarget (including the read-config check), for a
-- change of destination site: applies only
-- while the target has no mapping, no active run and no pending delete, all
-- checked in this one statement so a run admitted concurrently (against the
-- old site) cannot slip in between the check and the update.
UPDATE publish_targets SET
    label = ?, target_config = ?, selection_type = ?, selection_value = ?,
    rendition = ?, field_map = ?, delete_remote = ?, schedule_type = ?,
    quiet_minutes = ?, enabled = ?, updated_at = datetime('now')
WHERE id = ? AND workspace_id = ? AND target_config = ?
  AND NOT EXISTS (SELECT 1 FROM publish_items i WHERE i.publish_target_id = publish_targets.id)
  AND NOT EXISTS (
      SELECT 1 FROM publish_runs r
      WHERE r.publish_target_id = publish_targets.id AND r.status IN ('pending', 'running'))
  AND NOT EXISTS (SELECT 1 FROM publish_pending_deletes d WHERE d.publish_target_id = publish_targets.id)
RETURNING *;

-- name: DeletePublishTarget :execrows
DELETE FROM publish_targets WHERE id = ? AND workspace_id = ?;

-- name: SetPublishTargetLastRun :exec
-- last_run_at is stamped by SQLite rather than bound from Go: the driver
-- serialises time.Time in a format datetime() cannot parse, which would
-- silently break ListDuePublishTargets.
UPDATE publish_targets
SET last_run_at = datetime('now'), last_run_status = ?, last_error = ?
WHERE id = ?;

-- name: ListDuePublishTargets :many
-- after_quiet targets re-sync periodically: due once quiet_minutes have
-- passed since the last run AND no asset of the project was updated during
-- that window (so a burst of uploads is published once it settles), with no
-- run already queued or running. Runs are incremental, so a due target with
-- no changes only costs a credentials check and a diff.
SELECT pt.* FROM publish_targets pt
WHERE pt.schedule_type = 'after_quiet'
  AND pt.enabled = 1
  AND (
      pt.last_run_at IS NULL
      OR datetime(pt.last_run_at, '+' || pt.quiet_minutes || ' minutes') <= datetime('now')
  )
  AND NOT EXISTS (
      SELECT 1 FROM assets a
      WHERE a.project_id = pt.project_id
        AND datetime(a.updated_at) > datetime('now', '-' || pt.quiet_minutes || ' minutes')
  )
  AND NOT EXISTS (
      SELECT 1 FROM publish_runs pr
      WHERE pr.publish_target_id = pt.id AND pr.status IN ('pending', 'running')
  );

-- name: CountActivePublishRuns :one
SELECT COUNT(*) FROM publish_runs
WHERE publish_target_id = ? AND status IN ('pending', 'running');

-- name: CreatePublishRun :one
INSERT INTO publish_runs (id, publish_target_id, workspace_id, triggered_by, status)
VALUES (?, ?, ?, ?, 'pending')
RETURNING *;

-- name: GetPublishRun :one
SELECT * FROM publish_runs WHERE id = ? AND workspace_id = ?;

-- name: ListPublishRuns :many
SELECT * FROM publish_runs
WHERE publish_target_id = ?
ORDER BY created_at DESC
LIMIT ? OFFSET ?;

-- name: StartPublishRun :execrows
-- Only a pending run can start, so a redelivered job cannot run twice.
UPDATE publish_runs SET status = 'running', started_at = datetime('now')
WHERE id = ? AND status = 'pending';

-- name: FailStaleRunningPublishRuns :many
-- Closes runs whose worker died (or could not record the outcome) so they do
-- not block the target forever. The modifier is e.g. '-120 minutes'.
UPDATE publish_runs
SET status = 'failed', error = ?, completed_at = datetime('now')
WHERE status = 'running' AND datetime(started_at) < datetime('now', ?)
RETURNING id, publish_target_id;

-- name: FailStalePendingPublishRuns :many
UPDATE publish_runs
SET status = 'failed', error = ?, completed_at = datetime('now')
WHERE status = 'pending' AND datetime(created_at) < datetime('now', ?)
RETURNING id, publish_target_id;

-- name: CountNewerPublishRuns :one
-- Runs of the same target created after the given run.
SELECT COUNT(*) FROM publish_runs reaped
JOIN publish_runs newer
  ON newer.publish_target_id = reaped.publish_target_id
 AND (datetime(newer.created_at) > datetime(reaped.created_at)
      -- created_at has one-second resolution: break ties by insertion order.
      OR (datetime(newer.created_at) = datetime(reaped.created_at) AND newer.rowid > reaped.rowid))
WHERE reaped.id = ?;

-- name: FailPublishTargetForStaleRun :exec
-- Records a reaped run's failure on its target; callers first check, in the
-- same transaction, that no newer run exists (CountNewerPublishRuns).
UPDATE publish_targets SET last_run_status = 'failed', last_error = ? WHERE id = ?;

-- name: UpdatePublishRunProgress :exec
UPDATE publish_runs SET
    items_total = ?, items_created = ?, items_updated = ?, items_skipped = ?,
    items_deleted = ?, items_failed = ?
WHERE id = ?;

-- name: FinishPublishRun :exec
UPDATE publish_runs SET
    status = ?, items_total = ?, items_created = ?, items_updated = ?,
    items_skipped = ?, items_deleted = ?, items_failed = ?, error = ?,
    completed_at = datetime('now')
WHERE id = ?;

-- name: ListPublishItems :many
SELECT * FROM publish_items WHERE publish_target_id = ? ORDER BY synced_at DESC;

-- name: UpsertPublishItem :exec
INSERT INTO publish_items (publish_target_id, asset_id, remote_id, remote_url, content_hash, meta_hash, synced_at)
VALUES (?, ?, ?, ?, ?, ?, datetime('now'))
ON CONFLICT (publish_target_id, asset_id) DO UPDATE SET
    remote_id = excluded.remote_id,
    remote_url = excluded.remote_url,
    content_hash = excluded.content_hash,
    meta_hash = excluded.meta_hash,
    synced_at = excluded.synced_at;

-- name: DeletePublishItem :exec
DELETE FROM publish_items WHERE publish_target_id = ? AND asset_id = ?;

-- name: AddPublishPendingDelete :exec
INSERT INTO publish_pending_deletes (publish_target_id, remote_id) VALUES (?, ?)
ON CONFLICT DO NOTHING;

-- name: ListPublishPendingDeletes :many
SELECT remote_id FROM publish_pending_deletes WHERE publish_target_id = ? ORDER BY created_at;

-- name: RemovePublishPendingDelete :exec
DELETE FROM publish_pending_deletes WHERE publish_target_id = ? AND remote_id = ?;
