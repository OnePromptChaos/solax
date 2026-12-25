-- name: GetSession :one
SELECT * FROM sessions WHERE id = ?;

-- name: SaveSession :exec
INSERT INTO sessions (id, target_kind, bot_id, machine_id, runtime, task_id, state, ref, live, last_seq, updated_at, model, effort, model_seq, effort_seq,
                      closed, token_epoch)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  state = excluded.state, ref = excluded.ref, live = excluded.live,
  last_seq = excluded.last_seq, updated_at = excluded.updated_at,
  model = excluded.model, effort = excluded.effort,
  model_seq = excluded.model_seq, effort_seq = excluded.effort_seq,
  closed = excluded.closed, token_epoch = excluded.token_epoch;

-- name: ListSessionsOnMachine :many
SELECT * FROM sessions WHERE machine_id = ? ORDER BY id;

-- name: InsertSessionEvent :execrows
INSERT INTO session_events (session_id, seq, type, payload) VALUES (?, ?, ?, ?)
ON CONFLICT (session_id, seq) DO NOTHING;

-- name: ListSessionEvents :many
SELECT payload FROM session_events WHERE session_id = ? AND seq > ? ORDER BY seq LIMIT ?;

-- name: LastSessionEvent :one
SELECT payload FROM session_events WHERE session_id = ? AND type = ? ORDER BY seq DESC LIMIT 1;

-- name: LastSessionEventWithSeq :one
SELECT seq, payload FROM session_events WHERE session_id = ? AND type = ? ORDER BY seq DESC LIMIT 1;
