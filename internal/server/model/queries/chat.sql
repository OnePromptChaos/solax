-- name: CreateChat :exec
INSERT INTO chats (id, owner_id, session_id, title, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: RenameChat :one
UPDATE chats SET title = ? WHERE owner_id = ? AND id = ? RETURNING *;

-- name: BindChatSession :exec
UPDATE chats SET session_id = ? WHERE id = ?;

-- name: UpdateChat :exec
UPDATE chats SET title = ?, updated_at = ? WHERE id = ?;

-- name: TouchChat :exec
UPDATE chats SET updated_at = ? WHERE id = ?;

-- name: GetChat :one
SELECT * FROM chats WHERE id = ?;

-- name: GetChatBySession :one
SELECT * FROM chats WHERE session_id = ? AND session_id != '';

-- name: DefaultChat :one
SELECT * FROM chats WHERE owner_id = ? ORDER BY created_at, id LIMIT 1;

-- name: ListChatStates :many
SELECT sqlc.embed(c),
       CAST(CASE WHEN s.live AND (s.state = 'busy' OR EXISTS (
         SELECT 1 FROM inputs i WHERE i.session_id = s.id
           AND i.consumed = 0 AND i.sent = 1 AND i.mode != 'note'
       )) THEN 1 ELSE 0 END AS INTEGER) AS busy,
       EXISTS (
         SELECT 1 FROM inputs i WHERE i.session_id = s.id
           AND i.consumed = 0 AND i.sent = 0 AND i.mode != 'note'
       ) AS queued
FROM chats c LEFT JOIN sessions s ON c.session_id != '' AND c.session_id = s.id
WHERE c.owner_id = ? ORDER BY c.updated_at DESC, c.id DESC LIMIT ?;
