-- name: CreateAPIToken :one
INSERT INTO api_tokens (id, workspace_id, user_id, name, token_prefix, token_hash, role, expires_at, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, datetime('now'))
RETURNING *;

-- name: GetAPITokenByHash :one
SELECT * FROM api_tokens WHERE token_hash = ?;

-- name: ListAPITokensByUser :many
SELECT * FROM api_tokens
WHERE workspace_id = ? AND user_id = ?
ORDER BY created_at DESC;

-- name: RevokeAPIToken :execrows
UPDATE api_tokens
SET revoked_at = datetime('now')
WHERE id = ? AND workspace_id = ? AND user_id = ? AND revoked_at IS NULL;

-- name: TouchAPIToken :exec
-- Throttled: only writes when last_used_at is unset or older than a minute,
-- so authenticated request bursts don't turn into a write per request.
UPDATE api_tokens
SET last_used_at = datetime('now')
WHERE id = ? AND (last_used_at IS NULL OR last_used_at < datetime('now', '-1 minute'));
