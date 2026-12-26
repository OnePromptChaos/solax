-- name: GetTask :one
SELECT * FROM tasks WHERE id = ?;

-- name: GetTaskByNumber :one
SELECT * FROM tasks WHERE owner_id = ? AND number > 0 AND number = ?;

-- name: NextTaskNumber :one
SELECT CAST(COALESCE(MAX(number), 0) + 1 AS INTEGER) AS next_number
FROM tasks WHERE owner_id = ? AND number > 0;

-- name: ListTasks :many
SELECT sqlc.embed(t),
       CAST(COALESCE(b.name, '') AS TEXT) AS bot_name,
       CAST(COALESCE(m.name, '') AS TEXT) AS machine_name,
       CAST(COALESCE(p.name, '') AS TEXT) AS project_name
FROM tasks t
LEFT JOIN bots b ON b.id = t.bot_id
LEFT JOIN machines m ON m.id = t.machine_id
LEFT JOIN projects p ON p.id = t.project_id
WHERE t.owner_id = ?
ORDER BY t.created_at DESC, t.id DESC LIMIT ?;

-- name: ListChildTasks :many
SELECT sqlc.embed(t),
       CAST(COALESCE(b.name, '') AS TEXT) AS bot_name,
       CAST(COALESCE(m.name, '') AS TEXT) AS machine_name,
       CAST(COALESCE(p.name, '') AS TEXT) AS project_name
FROM tasks t
LEFT JOIN bots b ON b.id = t.bot_id
LEFT JOIN machines m ON m.id = t.machine_id
LEFT JOIN projects p ON p.id = t.project_id
WHERE t.owner_id = ? AND t.parent_session_id = ?
  AND t.parent_session_id <> '' AND t.requested_by = 'delegate' AND t.workflow_id = ''
ORDER BY t.created_at DESC, t.id DESC LIMIT ?;

-- name: GetTaskNames :one
SELECT CAST(COALESCE(b.name, '') AS TEXT) AS bot_name,
       CAST(COALESCE(m.name, '') AS TEXT) AS machine_name,
       CAST(COALESCE(p.name, '') AS TEXT) AS project_name
FROM tasks t
LEFT JOIN bots b ON b.id = t.bot_id
LEFT JOIN machines m ON m.id = t.machine_id
LEFT JOIN projects p ON p.id = t.project_id
WHERE t.id = ?;

-- name: ListWorkflowTasks :many
SELECT * FROM tasks WHERE workflow_id = ? ORDER BY created_at, id;

-- name: SaveTask :exec
INSERT INTO tasks (id, owner_id, target_kind, bot_id, machine_id, runtime, session_id,
                   requested_by, title, prompt, state, result, error, created_at, updated_at,
                   turn_by, workflow_id, project_id, number, parent_session_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  turn_by = excluded.turn_by, state = excluded.state, result = excluded.result,
  error = excluded.error, title = excluded.title, updated_at = excluded.updated_at;
