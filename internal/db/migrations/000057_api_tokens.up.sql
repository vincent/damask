-- Personal API tokens: long-lived bearer credentials for integrations
-- (CMS plugins, CI, scripts). Only the sha256 of the secret is stored; the
-- plaintext is shown once at creation. role caps the owner's workspace role
-- (effective role = min(token role, membership role)).
CREATE TABLE api_tokens (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_prefix TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    role         TEXT NOT NULL CHECK(role IN ('viewer', 'editor', 'owner')),
    expires_at   DATETIME,
    last_used_at DATETIME,
    revoked_at   DATETIME,
    created_at   DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_api_tokens_user ON api_tokens(workspace_id, user_id, created_at DESC);
