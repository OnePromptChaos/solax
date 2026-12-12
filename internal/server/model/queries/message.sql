-- name: GetMessage :one
SELECT * FROM messages WHERE id = ?;

-- name: NextMessageSeq :one
UPDATE owners SET super_seq = super_seq + 1 WHERE id = ? RETURNING super_seq;

-- name: InsertMessage :exec
INSERT INTO messages (id, owner_id, seq, author_kind, author_id, kind, text, created_at, chat_id, payload)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListMessages :many
SELECT * FROM messages WHERE owner_id = ? AND seq > ? ORDER BY seq LIMIT ?;

-- name: ListChatMessages :many
SELECT * FROM messages WHERE owner_id = ? AND chat_id = ? AND seq > ? ORDER BY seq LIMIT ?;

-- name: LatestMessages :many
SELECT * FROM messages WHERE owner_id = ? ORDER BY seq DESC LIMIT ?;

-- name: LatestChatMessages :many
SELECT * FROM messages WHERE owner_id = ? AND chat_id = ? ORDER BY seq DESC LIMIT ?;

-- name: DeleteMessage :exec
DELETE FROM messages WHERE owner_id = ? AND id = ?;
