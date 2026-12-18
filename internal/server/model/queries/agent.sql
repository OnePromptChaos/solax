-- name: GetAgent :one
SELECT * FROM agents WHERE id = ?;

-- name: GetAgentByName :one
SELECT * FROM agents WHERE name = ? AND deleted = 0;

-- name: FindAgent :one
SELECT a.* FROM agents a JOIN machines m ON m.id = a.machine_id
WHERE m.owner_id = sqlc.arg(owner_id) AND a.deleted = 0
  AND (a.id = sqlc.arg(ref) OR a.name = sqlc.arg(ref));

-- name: SuperAgent :one
SELECT * FROM agents WHERE role = 'super' AND deleted = 0 ORDER BY name LIMIT 1;

-- name: ClearSuper :exec
UPDATE agents SET role = '' WHERE role = 'super' AND deleted = 0;

-- name: ListAgents :many
SELECT * FROM agents WHERE deleted = 0 ORDER BY name;

-- name: SaveAgent :exec
INSERT INTO agents (id, machine_id, name, runtime, role, model, description, options,
                    deleted, created_at, instructions, max_concurrent, effort)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  machine_id = excluded.machine_id, name = excluded.name, runtime = excluded.runtime,
  role = excluded.role, model = excluded.model, description = excluded.description,
  options = excluded.options, deleted = excluded.deleted, instructions = excluded.instructions,
  max_concurrent = excluded.max_concurrent, effort = excluded.effort;
