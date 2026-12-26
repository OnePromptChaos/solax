-- name: GetBot :one
SELECT * FROM bots WHERE id = ?;

-- name: GetBotByName :one
SELECT * FROM bots WHERE machine_id = ? AND name = ? AND deleted = 0;

-- name: FindBots :many
SELECT sqlc.embed(b), m.name AS machine_name FROM bots b JOIN machines m ON m.id = b.machine_id
WHERE m.owner_id = sqlc.arg(owner_id) AND b.deleted = 0
  AND (b.id = sqlc.arg(ref) OR (b.name = sqlc.arg(ref)
       AND NOT EXISTS (SELECT 1 FROM bots WHERE id = sqlc.arg(ref))))
ORDER BY m.name, b.id;

-- name: ListBotsByOwner :many
SELECT sqlc.embed(b), m.name AS machine_name, m.online AS machine_online, m.runtimes AS machine_runtimes
FROM bots b
JOIN machines m ON m.id = b.machine_id
WHERE m.owner_id = ? AND b.deleted = 0
ORDER BY b.name, b.machine_id;

-- name: GetBotView :one
SELECT sqlc.embed(b), m.name AS machine_name, m.online AS machine_online, m.runtimes AS machine_runtimes
FROM bots b
JOIN machines m ON m.id = b.machine_id
WHERE m.owner_id = ? AND b.id = ?;

-- name: SaveBot :exec
INSERT INTO bots (id, machine_id, name, runtime, model, description, options,
                  deleted, created_at, instructions, max_concurrent, effort)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  machine_id = excluded.machine_id, name = excluded.name, runtime = excluded.runtime,
  model = excluded.model, description = excluded.description,
  options = excluded.options, deleted = excluded.deleted, instructions = excluded.instructions,
  max_concurrent = excluded.max_concurrent, effort = excluded.effort;
