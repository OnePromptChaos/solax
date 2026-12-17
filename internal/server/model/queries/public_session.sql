-- name: GetPublicSession :one
SELECT * FROM public_sessions WHERE owner_id = ? AND id = ?;

-- name: PublicTree :many
SELECT sqlc.embed(s),
       CAST(coalesce(e.high, 0) AS INTEGER) AS high
FROM public_sessions s LEFT JOIN public_sequences e ON e.owner_id = s.owner_id AND e.session_id = s.id
WHERE s.owner_id = ? AND s.root_id = ?
ORDER BY CASE WHEN parent_id = '' THEN 0 WHEN parent_id = root_id THEN 1 ELSE 2 END,
         created_at, id;

-- name: ListPublicRoots :many
SELECT * FROM public_sessions
WHERE owner_id = sqlc.arg(owner_id) AND parent_id = sqlc.arg(parent_id)
  AND (cwd = sqlc.arg(cwd) OR CAST(sqlc.arg(cwd) AS TEXT) = '')
  AND (id < sqlc.arg(last_id) AND updated_at = sqlc.arg(last_at)
    OR updated_at < sqlc.arg(last_at) OR CAST(sqlc.arg(last_id) AS TEXT) = '')
ORDER BY updated_at DESC, id DESC LIMIT sqlc.arg(page_size);

-- name: ListPublicEvents :many
SELECT seq, payload FROM public_events
WHERE owner_id = ? AND session_id = ? AND seq > ?
ORDER BY seq;

-- name: SnapshotPublicWatermarks :many
SELECT session_id, high FROM public_sequences WHERE owner_id = ?;

-- name: GetPublicEventBySourceKey :one
SELECT seq, source_key, CAST(payload AS TEXT) AS payload FROM public_events
WHERE owner_id = ? AND session_id = ? AND source_key = ?;

-- name: HasPublicTurnActivityAfter :one
SELECT EXISTS (
  SELECT 1 FROM public_events
  WHERE owner_id = ? AND session_id = ? AND seq > ?
    AND (
      json_extract(payload, '$.update.sessionUpdate') IN (
        'agent_message', 'agent_thought', 'tool_call_update',
        'session_message', 'compaction_update', 'notice'
      )
      OR (
        json_extract(payload, '$.update.sessionUpdate') = 'state_update'
        AND coalesce(json_extract(payload, '$.update.state'), '') != 'running'
      )
    )
);

-- name: DeletePublicEventBySourceKey :exec
DELETE FROM public_events WHERE owner_id = ? AND session_id = ? AND source_key = ?;

-- name: AppendPublicEvent :exec
INSERT INTO public_event_writes (owner_id, session_id, source_key, payload)
VALUES (?, ?, ?, ?);
