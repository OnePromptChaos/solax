-- name: AddInput :exec
INSERT INTO inputs (id, session_id, text, blocks_json, created_at, mode, system, author, message_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetInput :one
SELECT * FROM inputs WHERE id = ?;

-- name: ListPendingInputs :many
SELECT * FROM inputs WHERE session_id = ? AND sent = 0 ORDER BY created_at, rowid;

-- name: ListBatchInputs :many
SELECT * FROM inputs
WHERE session_id = sqlc.arg(session_id) AND consumed = 0 AND system = 0
  AND (batch = sqlc.arg(ref) OR id = sqlc.arg(ref)) AND sqlc.arg(ref) != ''
ORDER BY created_at, rowid;

-- name: ListStagedInputs :many
SELECT * FROM inputs
WHERE session_id = ? AND consumed = 0 AND system = 0 AND mode NOT IN ('note', 'prompt')
ORDER BY created_at, rowid;

-- name: HasActiveInput :one
SELECT EXISTS (SELECT 1 FROM inputs WHERE session_id = ? AND consumed = 0 AND mode != 'note');

-- name: ChatInputActivity :one
SELECT EXISTS (SELECT 1 FROM inputs a WHERE a.session_id = sqlc.arg(session_id)
               AND consumed = 0 AND sent = 1 AND mode != 'note') AS sent,
       EXISTS (SELECT 1 FROM inputs b WHERE b.session_id = sqlc.arg(session_id)
               AND consumed = 0 AND sent = 0 AND mode != 'note') AS queued;

-- name: MarkInputsSent :exec
UPDATE inputs SET sent = 1 WHERE id IN (sqlc.slice('ids'));

-- name: MarkInputsConsumed :exec
UPDATE inputs SET consumed = 1 WHERE id IN (sqlc.slice('ids'));

-- name: ConsumeInputsByBatch :execrows
UPDATE inputs SET consumed = 1
WHERE session_id = sqlc.arg(session_id) AND consumed = 0 AND (batch = sqlc.arg(ref) OR id = sqlc.arg(ref))
  AND sqlc.arg(ref) != '';

-- name: ConsumeSentInputs :execrows
UPDATE inputs SET consumed = 1 WHERE session_id = ? AND sent = 1 AND consumed = 0;

-- name: DeletePendingInput :execrows
DELETE FROM inputs WHERE id = ? AND session_id = ? AND sent = 0 AND batch = '';

-- name: PromotePendingInput :execrows
UPDATE inputs SET mode = ? WHERE id = ? AND session_id = ? AND sent = 0 AND batch = '';

-- name: ClaimInputs :execrows
UPDATE inputs SET batch = sqlc.arg(batch)
WHERE sent = 0 AND batch IN ('', sqlc.arg(batch)) AND id IN (sqlc.slice('ids'));

-- name: CountHeldInputs :one
SELECT COUNT(*) FROM inputs WHERE batch = ? AND sent = 0 AND id IN (sqlc.slice('ids'));

-- name: MarkClaimSent :execrows
UPDATE inputs SET sent = 1 WHERE batch = ? AND sent = 0 AND id IN (sqlc.slice('ids'));

-- name: DeletePendingUserInputs :many
DELETE FROM inputs WHERE session_id = ? AND sent = 0 AND system = 0 AND mode != 'note'
RETURNING message_id;

-- name: ReleasePendingInputs :exec
UPDATE inputs SET batch = '', mode = CASE WHEN system = 1 THEN 'note' ELSE mode END
WHERE session_id = ? AND sent = 0;

-- name: ListPendingSessions :many
SELECT session_id FROM inputs WHERE sent = 0 AND mode != 'note'
GROUP BY session_id ORDER BY MIN(created_at), MIN(rowid);
