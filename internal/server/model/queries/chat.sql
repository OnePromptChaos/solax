-- name: SaveChat :exec
INSERT INTO chats (id, owner_id, session_id, title, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  session_id = excluded.session_id,
  title = excluded.title,
  updated_at = excluded.updated_at;

-- name: GetChat :one
SELECT * FROM chats WHERE id = ?;

-- name: GetChatBySession :one
SELECT * FROM chats WHERE session_id = ? AND session_id != '';

-- name: DefaultChat :one
SELECT * FROM chats
WHERE owner_id = ?
ORDER BY created_at, id
LIMIT 1;

-- name: ListChats :many
SELECT * FROM chats
WHERE owner_id = ?
ORDER BY updated_at DESC, id DESC
LIMIT ?;
