-- name: SaveWorkflow :exec
INSERT INTO workflows (id, owner_id, requested_by, name, title, source, args_json, resume_from,
                       state, result, error, logs, log_seq, created_at, updated_at, meta_json, chat_id, generation,
                       parent_session_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  state = excluded.state, result = excluded.result, error = excluded.error,
  logs = excluded.logs, log_seq = excluded.log_seq, updated_at = excluded.updated_at;

-- name: BeginExecution :one
UPDATE workflows SET generation = generation + 1
WHERE id = ? AND generation = ? AND state IN ('running', 'waiting')
RETURNING *;

-- name: ApproveWorkflow :execrows
UPDATE workflows SET state = 'running', args_json = ?, updated_at = ?
WHERE id = ? AND state = 'pending';

-- name: GetWorkflow :one
SELECT * FROM workflows WHERE id = ?;

-- name: ListWorkflows :many
SELECT * FROM workflows WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: ListChildWorkflows :many
SELECT * FROM workflows WHERE owner_id = ? AND parent_session_id = ?
  AND parent_session_id <> '' AND requested_by IN ('super', 'delegate')
ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: RecentWorkflowRuns :many
SELECT * FROM workflows WHERE owner_id = ? AND name = ?
ORDER BY created_at DESC, id DESC LIMIT 20;

-- name: RecentChildWorkflowRuns :many
SELECT * FROM workflows WHERE owner_id = ? AND parent_session_id = ? AND name = ?
  AND parent_session_id <> '' AND requested_by IN ('super', 'delegate')
ORDER BY created_at DESC, id DESC LIMIT 20;

-- name: ListActiveWorkflows :many
SELECT * FROM workflows WHERE state IN ('running', 'waiting')
  AND id IN (SELECT business_id FROM public_sessions WHERE kind = 'workflow' AND NOT read_only)
ORDER BY created_at, id;

-- name: ClaimStep :execrows
INSERT INTO workflow_steps (workflow_id, step_key, seq, kind, fingerprint, target_id, phase,
                            label, state, output_json, created_at, updated_at, loop, round, max_rounds,
                            question, wake_at, schema_json, attempts, input_id, turn_id, release_order)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (workflow_id, step_key) DO NOTHING;

-- name: HasOtherStepAtSequence :one
SELECT EXISTS (SELECT 1 FROM workflow_steps
               WHERE workflow_id = ? AND seq = ? AND step_key <> ?);

-- name: HasUnknownReleaseOrder :one
SELECT EXISTS (SELECT 1 FROM workflow_steps WHERE workflow_id = ? AND release_order < 0);

-- name: ReleaseStep :one
UPDATE workflow_steps SET release_order = CASE WHEN release_order = 0 THEN (
  SELECT COALESCE(MAX(released.release_order), 0) + 1 FROM workflow_steps AS released
  WHERE released.workflow_id = sqlc.arg(workflow_id) AND released.release_order > 0
) ELSE release_order END
WHERE workflow_steps.workflow_id = sqlc.arg(workflow_id) AND workflow_steps.step_key = sqlc.arg(step_key)
  AND workflow_steps.state IN ('done', 'failed') AND workflow_steps.release_order >= 0
RETURNING release_order;

-- name: CompleteStep :execrows
UPDATE workflow_steps SET state = 'done', output_json = ?, updated_at = ?
WHERE workflow_id = ? AND step_key = ? AND state = 'pending'
  AND kind = ? AND fingerprint = ?;

-- name: FailPendingSteps :exec
UPDATE workflow_steps SET state = 'failed', output_json = '"workflow ended before this step completed"', updated_at = ?
WHERE workflow_id = ? AND state = 'pending';

-- name: HasOpenQuestion :one
SELECT EXISTS (SELECT 1 FROM workflow_steps
               WHERE workflow_id = ? AND kind = 'ask' AND state = 'pending');

-- name: PendingTaskStep :one
SELECT * FROM workflow_steps WHERE target_id = ? AND state = 'pending' AND input_id <> '';

-- name: PendingTurnID :one
SELECT turn_id FROM workflow_steps WHERE target_id = ? AND state = 'pending' AND input_id <> '';

-- name: BindStepTurn :exec
UPDATE workflow_steps SET turn_id = ?
WHERE target_id = ? AND state = 'pending' AND input_id <> '' AND turn_id = ''
  AND EXISTS (SELECT 1 FROM inputs WHERE id = workflow_steps.input_id AND batch <> '');

-- name: RetryStep :execrows
UPDATE workflow_steps SET input_id = sqlc.arg(next_input), turn_id = '',
    attempts = attempts + 1, updated_at = sqlc.arg(updated_at)
WHERE workflow_id = sqlc.arg(workflow_id) AND step_key = sqlc.arg(step_key)
  AND input_id = sqlc.arg(input_id) AND state = 'pending' AND attempts < 2;

-- name: GetStep :one
SELECT * FROM workflow_steps WHERE workflow_id = ? AND step_key = ?;

-- name: ListSteps :many
SELECT * FROM workflow_steps WHERE workflow_id = ? ORDER BY seq, step_key;

-- name: StepCounts :one
SELECT count(*) AS steps,
       count(*) FILTER (WHERE kind IN ('task', 'reply') AND state = 'pending') AS tasks
FROM workflow_steps WHERE workflow_id = ?;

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
