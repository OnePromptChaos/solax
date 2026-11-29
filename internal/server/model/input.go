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
	Sent      bool
	CreatedAt time.Time
}

func AddInput(ctx context.Context, db Executor, in Input) error {
	if in.Mode == "" {
		in.Mode = ir.ModeFollowUp
	}
	_, err := exec(ctx, db, `INSERT INTO inputs(id, session_id, mode, text, sent, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		in.ID, in.SessionID, in.Mode, in.Text, b2i(in.Sent), ms(in.CreatedAt))
	return err
}

func ListPendingInputs(ctx context.Context, db Querier, sessionID ID) ([]Input, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, session_id, mode, text, created_at FROM inputs
		WHERE session_id = ? AND sent = 0 ORDER BY created_at, id`, sessionID)
	return collect(rows, err, func(s scanner) (Input, error) {
		var in Input
		var mode string
		var created int64
		err := s.Scan(&in.ID, &in.SessionID, &mode, &in.Text, &created)
		in.Mode, in.CreatedAt = ir.InputMode(mode), tm(created)
		return in, mapErr(err)
	})
}

func MarkInputsSent(ctx context.Context, db Executor, ids []ID) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	_, err := exec(ctx, db, `UPDATE inputs SET sent = 1 WHERE id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	return err
}

func ListPendingSessions(ctx context.Context, db Querier) ([]ID, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT session_id FROM inputs WHERE sent = 0 AND mode != 'note' ORDER BY session_id`)
	return collect(rows, err, func(s scanner) (ID, error) {
		var id ID
		return id, mapErr(s.Scan(&id))
	})
}
