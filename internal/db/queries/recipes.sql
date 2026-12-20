-- name: CreateRecipe :one
INSERT INTO recipes (id, workspace_id, name, description, source_kind, recipe, created_by)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetRecipe :one
SELECT * FROM recipes WHERE id = ? AND workspace_id = ?;

-- name: ListRecipes :many
SELECT * FROM recipes WHERE workspace_id = ? ORDER BY name COLLATE NOCASE;

-- name: UpdateRecipe :one
UPDATE recipes
SET name        = ?,
    description = ?,
    recipe      = ?,
    updated_at  = datetime('now')
WHERE id = ? AND workspace_id = ?
RETURNING *;

-- name: DeleteRecipe :execrows
DELETE FROM recipes WHERE id = ? AND workspace_id = ?;
