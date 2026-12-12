package model

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

type Input struct {
	ID        string
	SessionID string
	Mode      protocol.InputMode
	Author    AuthorKind
	Text      string
	MessageID string
	System    bool
	Sent      bool
	Consumed  bool
	Batch     string
	CreatedAt time.Time
}

const inputCols = `id, session_id, mode, author, text, message_id, system, sent, consumed, batch, created_at`

func AddInput(ctx context.Context, db Executor, in Input) error {
	if in.Mode == "" {
		in.Mode = protocol.ModeFollowUp
	}
	_, err := exec(ctx, db, `INSERT INTO inputs(id, session_id, mode, author, text, message_id, system, sent, consumed, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.SessionID, in.Mode, in.Author, in.Text, in.MessageID, b2i(in.System), b2i(in.Sent), b2i(in.Consumed), ms(in.CreatedAt))
	return err
}

func GetInput(ctx context.Context, db Querier, id string) (Input, error) {
	return scanInput(db.QueryRowContext(ctx, `SELECT `+inputCols+` FROM inputs WHERE id = ?`, id))
}

func ListPendingInputs(ctx context.Context, db Querier, sessionID string) ([]Input, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+inputCols+` FROM inputs
		WHERE session_id = ? AND sent = 0 ORDER BY created_at, rowid`, sessionID)
	return collect(rows, err, scanInput)
}

func ListStagedInputs(ctx context.Context, db Querier, sessionID string) ([]Input, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+inputCols+` FROM inputs
		WHERE session_id = ? AND consumed = 0 AND system = 0 AND mode NOT IN ('note', 'prompt') ORDER BY created_at, rowid`, sessionID)
	return collect(rows, err, scanInput)
}

func HasActiveInput(ctx context.Context, db Querier, sessionID string) (bool, error) {
	var has int
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inputs WHERE session_id = ? AND consumed = 0 AND mode != 'note')`, sessionID).Scan(&has)
	return has != 0, mapErr(err)
}

func ChatInputActivity(ctx context.Context, db Querier, sessionID string) (sent, queued bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sent = 1), 0), COALESCE(MAX(sent = 0), 0)
  FROM inputs WHERE session_id = ? AND consumed = 0 AND mode != 'note'`, sessionID).Scan(&sent, &queued)
	return sent, queued, mapErr(err)
}

func scanInput(s scanner) (Input, error) {
	var in Input
	var mode, author string
	var system, sent, consumed, created int64
	err := s.Scan(&in.ID, &in.SessionID, &mode, &author, &in.Text, &in.MessageID, &system, &sent, &consumed, &in.Batch, &created)
	in.Mode, in.Author = protocol.InputMode(mode), AuthorKind(author)
	in.System, in.Sent, in.Consumed, in.CreatedAt = system != 0, sent != 0, consumed != 0, tm(created)
	return in, mapErr(err)
}

func MarkInputsSent(ctx context.Context, db Executor, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := exec(ctx, db, `UPDATE inputs SET sent = 1 WHERE id IN (`+marks(len(ids))+`)`, idArgs(ids)...)
	return err
}

func MarkInputsConsumed(ctx context.Context, db Executor, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := exec(ctx, db, `UPDATE inputs SET consumed = 1 WHERE id IN (`+marks(len(ids))+`)`, idArgs(ids)...)
	return err
}

func ConsumeInputsByBatch(ctx context.Context, db Executor, sessionID, ref string) (bool, error) {
	if ref == "" {
		return false, nil
	}
	res, err := exec(ctx, db, `UPDATE inputs SET consumed = 1 WHERE session_id = ? AND consumed = 0 AND (batch = ? OR id = ?)`, sessionID, ref, ref)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, mapErr(err)
}

func ConsumeSentInputs(ctx context.Context, db Executor, sessionID string) (bool, error) {
	res, err := exec(ctx, db, `UPDATE inputs SET consumed = 1 WHERE session_id = ? AND sent = 1 AND consumed = 0`, sessionID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, mapErr(err)
}

func DeletePendingInput(ctx context.Context, db Executor, sessionID, id string) (bool, error) {
	res, err := exec(ctx, db, `DELETE FROM inputs WHERE id = ? AND session_id = ? AND sent = 0 AND batch = ''`, id, sessionID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, mapErr(err)
}

func PromotePendingInput(ctx context.Context, db Executor, sessionID, id string, mode protocol.InputMode) (bool, error) {
	res, err := exec(ctx, db, `UPDATE inputs SET mode = ? WHERE id = ? AND session_id = ? AND sent = 0 AND batch = ''`, mode, id, sessionID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, mapErr(err)
}

func ClaimInputs(ctx context.Context, db Executor, batch string, ids []string) (bool, error) {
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

func ClaimHeld(ctx context.Context, db Querier, batch string, ids []string) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	var n int
	args := append([]any{batch}, idArgs(ids)...)
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inputs WHERE batch = ? AND sent = 0 AND id IN (`+marks(len(ids))+`)`, args...).Scan(&n)
	return n == len(ids), mapErr(err)
}

// MarkClaimSent marks the inputs that are still in the claimed batch as
// sent. It returns how many it marked.
func MarkClaimSent(ctx context.Context, db Executor, batch string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := append([]any{batch}, idArgs(ids)...)
	res, err := exec(ctx, db, `UPDATE inputs SET sent = 1 WHERE batch = ? AND sent = 0 AND id IN (`+marks(len(ids))+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), mapErr(err)
}

// UnqueueInputs keeps the unsent inputs of a session from starting a turn.
// It deletes the user inputs, turns the system inputs into notes and
// releases all claims. It returns the messages of the deleted inputs.
func UnqueueInputs(ctx context.Context, tx *sql.Tx, sessionID string) ([]string, error) {
	const user = `session_id = ? AND sent = 0 AND system = 0 AND mode != 'note'`
	rows, err := tx.QueryContext(ctx, `SELECT message_id FROM inputs WHERE `+user+` AND message_id != ''`, sessionID)
	msgs, err := collect(rows, err, func(s scanner) (string, error) {
		var id string
		return id, s.Scan(&id)
	})
	if err != nil {
		return nil, err
	}
	if _, err := exec(ctx, tx, `DELETE FROM inputs WHERE `+user, sessionID); err != nil {
		return nil, err
	}
	_, err = exec(ctx, tx, `UPDATE inputs SET batch = '', mode = CASE WHEN system = 1 THEN 'note' ELSE mode END
		WHERE session_id = ? AND sent = 0`, sessionID)
	return msgs, err
}

func marks(n int) string {
	return "?" + strings.Repeat(", ?", n-1)
}

func idArgs(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func ListPendingSessions(ctx context.Context, db Querier) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT session_id FROM inputs WHERE sent = 0 AND mode != 'note' GROUP BY session_id ORDER BY MIN(created_at), MIN(rowid)`)
	return collect(rows, err, func(s scanner) (string, error) {
		var id string
		return id, mapErr(s.Scan(&id))
	})
}
