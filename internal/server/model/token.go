package model

import (
	"context"
	"time"
)

type ClientToken struct {
	ID        string
	OwnerID   string
	Name      string
	Hash      string
	CreatedAt time.Time
	LastUsed  time.Time
	Revoked   bool
}

const clientCols = `id, owner_id, name, hash, created_at, last_used, revoked`

func GetClientByHash(ctx context.Context, db Querier, hash string) (ClientToken, error) {
	return scanClient(db.QueryRowContext(ctx, `SELECT `+clientCols+` FROM client_tokens WHERE hash = ?`, hash))
}

func GetClient(ctx context.Context, db Querier, id string) (ClientToken, error) {
	return scanClient(db.QueryRowContext(ctx, `SELECT `+clientCols+` FROM client_tokens WHERE id = ?`, id))
}

func SaveClient(ctx context.Context, db Executor, t ClientToken) error {
	_, err := exec(ctx, db, `INSERT INTO client_tokens(`+clientCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, last_used = excluded.last_used, revoked = excluded.revoked`,
		t.ID, t.OwnerID, t.Name, t.Hash, ms(t.CreatedAt), ms(t.LastUsed), b2i(t.Revoked))
	return err
}

func ListClients(ctx context.Context, db Querier, ownerID string) ([]ClientToken, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+clientCols+` FROM client_tokens WHERE owner_id = ? ORDER BY created_at, id`, ownerID)
	return collect(rows, err, scanClient)
}

func scanClient(sc scanner) (ClientToken, error) {
	var t ClientToken
	var created, used int64
	var revoked int
	if err := sc.Scan(&t.ID, &t.OwnerID, &t.Name, &t.Hash, &created, &used, &revoked); err != nil {
		return t, mapErr(err)
	}
	t.CreatedAt, t.LastUsed, t.Revoked = tm(created), tm(used), revoked != 0
	return t, nil
}
