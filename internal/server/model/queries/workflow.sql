-- name: SaveWorkflow :exec
INSERT INTO workflows (id, owner_id, requested_by, name, title, source, args_json, resume_from,
                       state, result, error, logs, log_seq, created_at, updated_at, meta_json, chat_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  state = excluded.state, result = excluded.result, error = excluded.error,
  logs = excluded.logs, log_seq = excluded.log_seq, updated_at = excluded.updated_at;

-- name: GetWorkflow :one
SELECT * FROM workflows WHERE id = ?;

-- name: ListWorkflows :many
SELECT * FROM workflows WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: RecentWorkflowRuns :many
SELECT * FROM workflows WHERE owner_id = ? AND name = ?
ORDER BY created_at DESC, id DESC LIMIT 20;

-- name: ListActiveWorkflows :many
SELECT * FROM workflows WHERE state IN ('running', 'waiting') ORDER BY created_at, id;

-- name: SaveStep :exec
INSERT INTO workflow_steps (workflow_id, step_key, seq, kind, fingerprint, target_id, phase,
                            label, state, output_json, created_at, updated_at, loop, round, max_rounds)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (workflow_id, step_key) DO UPDATE SET
  target_id = excluded.target_id, state = excluded.state, output_json = excluded.output_json,
  updated_at = excluded.updated_at;

-- name: GetStep :one
SELECT * FROM workflow_steps WHERE workflow_id = ? AND step_key = ?;

-- name: ListSteps :many
SELECT * FROM workflow_steps WHERE workflow_id = ? ORDER BY seq, step_key;

-- name: SaveSavedWorkflow :exec
INSERT INTO saved_workflows (owner_id, name, description, meta_json, source, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (owner_id, name) DO UPDATE SET
  description = excluded.description, meta_json = excluded.meta_json,
  source = excluded.source, updated_at = excluded.updated_at;

-- name: GetSavedWorkflow :one
SELECT * FROM saved_workflows WHERE owner_id = ? AND name = ?;

-- name: ListSavedWorkflows :many
SELECT * FROM saved_workflows WHERE owner_id = ? ORDER BY name;
