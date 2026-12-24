-- Publish targets push a project's assets into an external CMS media library
-- (WordPress first). Unlike exports (file archives), publishing is object
-- oriented: publish_items maps each asset to the remote media id so runs are
-- incremental and can update metadata in place.
CREATE TABLE publish_targets (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    created_by      TEXT NOT NULL REFERENCES users(id),
    label           TEXT NOT NULL,
    target_type     TEXT NOT NULL CHECK(target_type IN ('wordpress')),
    target_config   TEXT NOT NULL, -- AES-GCM encrypted JSON (APP_SECRET)
    selection_type  TEXT NOT NULL DEFAULT 'project'
                    CHECK(selection_type IN ('project', 'folder', 'collection', 'tag')),
    selection_value TEXT,          -- folder id / collection id / tag name
    rendition       TEXT NOT NULL DEFAULT 'original', -- 'original' or a variant key
    field_map       TEXT NOT NULL DEFAULT '{}',       -- {"alt_text": "<field key>", ...}
    delete_remote   INTEGER NOT NULL DEFAULT 0,
    schedule_type   TEXT NOT NULL DEFAULT 'manual'
                    CHECK(schedule_type IN ('manual', 'after_quiet')),
    quiet_minutes   INTEGER,
    enabled         INTEGER NOT NULL DEFAULT 1,
    last_run_at     DATETIME,
    last_run_status TEXT,
    last_error      TEXT,
    created_at      DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at      DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_publish_targets_workspace ON publish_targets(workspace_id);
CREATE INDEX idx_publish_targets_schedule  ON publish_targets(schedule_type, enabled);

CREATE TABLE publish_runs (
    id                TEXT PRIMARY KEY,
    publish_target_id TEXT NOT NULL REFERENCES publish_targets(id) ON DELETE CASCADE,
    workspace_id      TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    triggered_by      TEXT REFERENCES users(id) ON DELETE SET NULL,
    status            TEXT NOT NULL DEFAULT 'pending'
                      CHECK(status IN ('pending', 'running', 'done', 'failed')),
    items_total       INTEGER NOT NULL DEFAULT 0,
    items_created     INTEGER NOT NULL DEFAULT 0,
    items_updated     INTEGER NOT NULL DEFAULT 0,
    items_skipped     INTEGER NOT NULL DEFAULT 0,
    items_deleted     INTEGER NOT NULL DEFAULT 0,
    items_failed      INTEGER NOT NULL DEFAULT 0,
    error             TEXT,
    started_at        DATETIME,
    completed_at      DATETIME,
    created_at        DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_publish_runs_target ON publish_runs(publish_target_id, created_at DESC);
CREATE INDEX idx_publish_runs_status ON publish_runs(status);

-- asset_id deliberately has no FK: when an asset is deleted the mapping must
-- survive so the next run can remove the remote copy.
CREATE TABLE publish_items (
    publish_target_id TEXT NOT NULL REFERENCES publish_targets(id) ON DELETE CASCADE,
    asset_id          TEXT NOT NULL,
    remote_id         TEXT NOT NULL,
    remote_url        TEXT NOT NULL DEFAULT '',
    content_hash      TEXT NOT NULL,
    meta_hash         TEXT NOT NULL DEFAULT '',
    synced_at         DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (publish_target_id, asset_id)
);
