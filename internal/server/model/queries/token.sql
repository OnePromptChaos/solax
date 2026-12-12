-- name: CreateClient :one
INSERT INTO client_tokens (id, owner_id, name, hash, created_at) VALUES (?, ?, ?, ?, ?) RETURNING *;

-- name: GetClientByHash :one
SELECT * FROM client_tokens WHERE hash = ?;

-- name: RevokeClient :execrows
UPDATE client_tokens SET revoked = 1 WHERE id = ?;

-- name: TouchClient :exec
UPDATE client_tokens SET last_used = ? WHERE id = ? AND revoked = 0;

-- name: ListClients :many
SELECT * FROM client_tokens WHERE owner_id = ? ORDER BY created_at, id;
