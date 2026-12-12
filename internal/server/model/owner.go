package model

import (
	"context"
	"time"
)

type Owner struct {
	ID        string
	CreatedAt time.Time
}

func SaveOwner(ctx context.Context, db Executor, o Owner) error {
	_, err := exec(ctx, db, `INSERT INTO owners(id, created_at) VALUES (?, ?)
		ON CONFLICT(id) DO NOTHING`, o.ID, ms(o.CreatedAt))
	return err
}

func GetDefaultOwner(ctx context.Context, db Querier) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM owners ORDER BY created_at, id LIMIT 1`).Scan(&id)
	return id, mapErr(err)
}

func ListOwners(ctx context.Context, db Querier) ([]Owner, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, created_at FROM owners ORDER BY created_at, id`)
	return collect(rows, err, scanOwner)
}

func scanOwner(s scanner) (Owner, error) {
	var o Owner
	var created int64
	if err := s.Scan(&o.ID, &created); err != nil {
		return o, mapErr(err)
	}
	o.CreatedAt = tm(created)
	return o, nil
}
