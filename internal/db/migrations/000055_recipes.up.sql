-- Migration 055: Recipes
-- Workspace-saved transform recipes (see transform.Recipe). A variant created
-- from a recipe stores a snapshot of the recipe JSON as its params, so editing
-- or deleting a recipe never changes existing variants.

CREATE TABLE recipes (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    source_kind  TEXT NOT NULL CHECK (source_kind IN ('image', 'video', 'audio')),
    recipe       TEXT NOT NULL,  -- canonical recipe JSON
    created_by   TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at   DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at   DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE UNIQUE INDEX idx_recipes_workspace_name ON recipes(workspace_id, name COLLATE NOCASE);
