package model

import (
	"context"
	"strings"
	"time"

	"github.com/austiecodes/solax/pkg/ir"
)

type Input struct {
	ID        ID
	SessionID ID
	Mode      ir.InputMode
	Text      string
	System    bool
	Sent      bool
	Batch     ID
	CreatedAt time.Time
}

func AddInput(ctx context.Context, db Executor, in Input) error {
	if in.Mode == "" {
		in.Mode = ir.ModeFollowUp
	}
	_, err := exec(ctx, db, `INSERT INTO inputs(id, session_id, mode, text, system, sent, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.SessionID, in.Mode, in.Text, b2i(in.System), b2i(in.Sent), ms(in.CreatedAt))
	return err
}

func ListPendingInputs(ctx context.Context, db Querier, sessionID ID) ([]Input, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, session_id, mode, text, system, batch, created_at FROM inputs
		WHERE session_id = ? AND sent = 0 ORDER BY created_at, id`, sessionID)
	return collect(rows, err, func(s scanner) (Input, error) {
		var in Input
		var mode string
		var system, created int64
		err := s.Scan(&in.ID, &in.SessionID, &mode, &in.Text, &system, &in.Batch, &created)
		in.Mode, in.System, in.CreatedAt = ir.InputMode(mode), system != 0, tm(created)
		return in, mapErr(err)
	})
}

func MarkInputsSent(ctx context.Context, db Executor, ids []ID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := exec(ctx, db, `UPDATE inputs SET sent = 1 WHERE id IN (`+marks(len(ids))+`)`, idArgs(ids)...)
	return err
}

func ClaimInputs(ctx context.Context, db Executor, batch ID, ids []ID) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	args := append([]any{batch, batch}, idArgs(ids)...)
	res, err := exec(ctx, db, `UPDATE inputs SET batch = ? WHERE sent = 0 AND batch IN ('', ?) AND id IN (`+marks(len(ids))+`)`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == int64(len(ids)), mapErr(err)
}

func marks(n int) string {
	return "?" + strings.Repeat(", ?", n-1)
}

func idArgs(ids []ID) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func ListPendingSessions(ctx context.Context, db Querier) ([]ID, error) {
	rows, err := db.QueryContext(ctx, `SELECT session_id FROM inputs WHERE sent = 0 AND mode != 'note' GROUP BY session_id ORDER BY MIN(created_at), session_id`)
	return collect(rows, err, func(s scanner) (ID, error) {
		var id ID
		return id, mapErr(s.Scan(&id))
	})
}
