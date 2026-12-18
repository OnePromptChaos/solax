-- name: GetMachine :one
SELECT * FROM machines WHERE id = ?;

-- name: GetMachineByTokenHash :one
SELECT * FROM machines WHERE token_hash = ?;

-- name: GetMachineByPairCode :one
SELECT * FROM machines WHERE pair_code = ? AND pair_code <> '';

-- name: FindMachines :many
SELECT * FROM machines
WHERE owner_id = sqlc.arg(owner_id)
  AND (id = sqlc.arg(ref) OR (name = sqlc.arg(ref) AND state != 'revoked'))
LIMIT 2;

-- name: ListMachines :many
SELECT * FROM machines WHERE owner_id = ? ORDER BY name, id;

-- name: SaveMachine :exec
INSERT INTO machines (id, owner_id, name, state, token_hash, pair_code, pair_until,
                      last_seen, online, runtimes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
  owner_id = excluded.owner_id, name = excluded.name, state = excluded.state,
  token_hash = excluded.token_hash, pair_code = excluded.pair_code,
  pair_until = excluded.pair_until, last_seen = excluded.last_seen,
  online = excluded.online, runtimes = excluded.runtimes;

-- name: TouchMachine :exec
UPDATE machines SET last_seen = ? WHERE id = ? AND state = 'approved';

-- name: UpdateRuntimes :one
UPDATE machines SET runtimes = ? WHERE id = ? AND state = 'approved' RETURNING owner_id;
