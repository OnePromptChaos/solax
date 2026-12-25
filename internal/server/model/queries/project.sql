-- name: GetProject :one
SELECT * FROM projects WHERE id = ?;

-- name: GetProjectByName :one
SELECT * FROM projects WHERE owner_id = ? AND machine_id = ? AND name = ? AND deleted = 0;

-- name: FindProjects :many
SELECT sqlc.embed(p), CAST(COALESCE(m.name, '') AS TEXT) AS machine_name
FROM projects p
LEFT JOIN machines m ON m.id = p.machine_id
WHERE p.owner_id = sqlc.arg(owner_id) AND p.deleted = 0
  AND (p.id = sqlc.arg(ref) OR p.name = sqlc.arg(ref))
ORDER BY machine_name, p.id;

-- name: ListProjects :many
SELECT * FROM projects WHERE owner_id = ? AND deleted = 0 ORDER BY name, id;

-- name: ListAllProjects :many
SELECT * FROM projects WHERE owner_id = ? ORDER BY name, id;

-- name: SaveProject :exec
INSERT INTO projects (id, owner_id, name, description, kind, machine_id, path, deleted, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  name = excluded.name, description = excluded.description, kind = excluded.kind,
  machine_id = excluded.machine_id, path = excluded.path, deleted = excluded.deleted;
