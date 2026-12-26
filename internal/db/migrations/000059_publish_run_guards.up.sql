-- At most one active (pending or running) run per publish target, enforced
-- by the database so concurrent triggers (API and scheduler) cannot both be
-- admitted. Older duplicates, if any, are closed first.
UPDATE publish_runs
SET status = 'failed', error = 'superseded by a concurrent run', completed_at = datetime('now')
WHERE status IN ('pending', 'running')
  AND rowid NOT IN (
      SELECT MAX(rowid) FROM publish_runs
      WHERE status IN ('pending', 'running')
      GROUP BY publish_target_id
  );

CREATE UNIQUE INDEX idx_publish_runs_one_active
    ON publish_runs(publish_target_id)
    WHERE status IN ('pending', 'running');

-- Remote media whose deletion was requested (a replaced file with
-- delete_remote on) but not yet confirmed by the remote. Retried at the start
-- of every run until the remote acknowledges it.
CREATE TABLE publish_pending_deletes (
    publish_target_id TEXT NOT NULL REFERENCES publish_targets(id) ON DELETE CASCADE,
    remote_id         TEXT NOT NULL,
    created_at        DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (publish_target_id, remote_id)
);
