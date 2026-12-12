-- name: CreateOwner :exec
INSERT INTO owners (id, created_at) VALUES (?, ?);

-- name: GetDefaultOwner :one
SELECT id FROM owners ORDER BY created_at, id LIMIT 1;

-- name: ListOwners :many
SELECT * FROM owners ORDER BY created_at, id;
