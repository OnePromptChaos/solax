-- name: GetPublicSession :one
SELECT * FROM public_sessions WHERE owner_id = ? AND id = ?;

-- name: PublicTree :many
SELECT sqlc.embed(s),
       CAST(coalesce(e.high, 0) AS INTEGER) AS high,
       CAST(coalesce(t.id, '') AS TEXT) AS task_found,
       CAST(coalesce(t.target_kind, '') AS TEXT) AS target_kind,
       CAST(coalesce(t.bot_id, '') AS TEXT) AS bot_id,
       CAST(coalesce(b.id, '') AS TEXT) AS bot_found,
       CAST(coalesce(b.name, '') AS TEXT) AS bot_name,
       CAST(coalesce(t.machine_id, '') AS TEXT) AS machine_id,
       CAST(coalesce(m.id, '') AS TEXT) AS machine_found,
       CAST(coalesce(m.name, '') AS TEXT) AS machine_name,
       CAST(coalesce(t.runtime, '') AS TEXT) AS runtime,
       CAST(coalesce(t.requested_by, '') AS TEXT) AS requested_by
FROM public_sessions s
LEFT JOIN public_sequences e ON e.owner_id = s.owner_id AND e.session_id = s.id
LEFT JOIN tasks t ON s.kind = 'task' AND t.id = s.business_id AND t.owner_id = s.owner_id
LEFT JOIN machines m ON m.id = t.machine_id AND m.owner_id = s.owner_id
LEFT JOIN bots b ON b.id = t.bot_id AND b.machine_id = t.machine_id
WHERE s.owner_id = ? AND s.root_id = ?
ORDER BY CASE WHEN s.parent_id = '' THEN 0 WHEN s.parent_id = s.root_id THEN 1 ELSE 2 END,
         s.created_at, s.id;

-- name: ListPublicRoots :many
SELECT sqlc.embed(s),
       CAST(coalesce(t.target_kind, '') AS TEXT) AS target_kind,
       CAST(coalesce(b.id, '') AS TEXT) AS bot_id,
       CAST(coalesce(b.name, '') AS TEXT) AS bot_name,
       CAST(coalesce(t.machine_id, '') AS TEXT) AS machine_id,
       CAST(coalesce(m.name, '') AS TEXT) AS machine_name,
       CAST(coalesce(t.runtime, '') AS TEXT) AS runtime,
       CAST(coalesce(t.requested_by, '') AS TEXT) AS requested_by
FROM public_sessions s
LEFT JOIN tasks t ON s.kind = 'task' AND t.id = s.business_id AND t.owner_id = s.owner_id
LEFT JOIN machines m ON m.id = t.machine_id AND m.owner_id = s.owner_id
LEFT JOIN bots b ON b.id = t.bot_id AND b.machine_id = t.machine_id
WHERE s.owner_id = sqlc.arg(owner_id) AND s.parent_id = sqlc.arg(parent_id)
  AND (s.cwd = sqlc.arg(cwd) OR CAST(sqlc.arg(cwd) AS TEXT) = '')
  AND (s.id < sqlc.arg(last_id) AND s.updated_at = sqlc.arg(last_at)
    OR s.updated_at < sqlc.arg(last_at) OR CAST(sqlc.arg(last_id) AS TEXT) = '')
ORDER BY s.updated_at DESC, s.id DESC LIMIT sqlc.arg(page_size);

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
