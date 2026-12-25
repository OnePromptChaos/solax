-- name: GetTask :one
SELECT * FROM tasks WHERE id = ?;

-- name: GetTaskByNumber :one
SELECT * FROM tasks WHERE owner_id = ? AND number > 0 AND number = ?;

-- name: NextTaskNumber :one
SELECT CAST(COALESCE(MAX(number), 0) + 1 AS INTEGER) AS next_number
FROM tasks WHERE owner_id = ? AND number > 0;

-- name: ListTasks :many
SELECT * FROM tasks WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: ListChildTasks :many
SELECT * FROM tasks WHERE owner_id = ? AND parent_session_id = ?
  AND parent_session_id <> '' AND requested_by IN ('super', 'delegate') AND workflow_id = ''
ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: ListWorkflowTasks :many
SELECT * FROM tasks WHERE workflow_id = ? ORDER BY created_at, id;

-- name: SaveTask :exec
INSERT INTO tasks (id, owner_id, target_kind, bot_id, machine_id, runtime, session_id,
                   requested_by, title, prompt, state, result, error, created_at, updated_at,
                   turn_by, workflow_id, project_id, chat_id, number, parent_session_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  turn_by = excluded.turn_by, state = excluded.state, result = excluded.result,
  error = excluded.error, title = excluded.title, updated_at = excluded.updated_at;
