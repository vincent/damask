-- Workspace-level audit events: changes to workspace configuration objects
-- (e.g. recipes) that are not tied to an asset or project. entity_id has no
-- foreign key so the history survives deletion of the entity.
CREATE TABLE workspace_events (
  id           TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  entity_type  TEXT NOT NULL,
  entity_id    TEXT NOT NULL,
  user_id      TEXT REFERENCES users(id),
  actor_type   TEXT NOT NULL DEFAULT 'user' CHECK(actor_type IN ('user','system')),
  event_type   TEXT NOT NULL,
  payload      TEXT NOT NULL DEFAULT '{}',
  created_at   TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_wevents_workspace ON workspace_events(workspace_id, created_at DESC);
CREATE INDEX idx_wevents_entity    ON workspace_events(entity_type, entity_id, created_at DESC);
