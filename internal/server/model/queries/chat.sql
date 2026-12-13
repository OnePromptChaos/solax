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
