-- name: GetSession :one
SELECT * FROM sessions WHERE id = ?;

-- name: SaveSession :exec
INSERT INTO sessions (id, agent_id, task_id, state, ref, live, last_seq, updated_at, model, effort, model_seq, effort_seq)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  state = excluded.state, ref = excluded.ref, live = excluded.live,
  last_seq = excluded.last_seq, updated_at = excluded.updated_at,
  model = excluded.model, effort = excluded.effort,
  model_seq = excluded.model_seq, effort_seq = excluded.effort_seq;

-- name: ListSessionsOnMachine :many
SELECT s.* FROM sessions s JOIN agents a ON a.id = s.agent_id
WHERE a.machine_id = ? ORDER BY s.id;

-- name: InsertSessionEvent :execrows
INSERT INTO session_events (session_id, seq, type, payload) VALUES (?, ?, ?, ?)
ON CONFLICT (session_id, seq) DO NOTHING;

-- name: ListSessionEvents :many
SELECT payload FROM session_events WHERE session_id = ? AND seq > ? ORDER BY seq LIMIT ?;

-- name: LastSessionEvent :one
SELECT payload FROM session_events WHERE session_id = ? AND type = ? ORDER BY seq DESC LIMIT 1;

-- name: LastSessionEventWithSeq :one
SELECT seq, payload FROM session_events WHERE session_id = ? AND type = ? ORDER BY seq DESC LIMIT 1;

-- name: ListFacts :many
SELECT object_id, label, state FROM session_facts WHERE session_id = ? ORDER BY pos;

-- name: ClearFacts :exec
DELETE FROM session_facts WHERE session_id = ?;

-- name: AddFact :exec
INSERT INTO session_facts (session_id, pos, object_id, label, state) VALUES (?, ?, ?, ?, ?);
