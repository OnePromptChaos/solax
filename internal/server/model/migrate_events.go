package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/austiecodes/solax/internal/server/model/legacy"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// convertSessionEvents writes the stored session events again in the current
// layout, with the ACP tag of each update as its type. A stored event can become
// more than one event, such as the commands, the model and the start of a
// session. Each added event moves the later events of the session up by one
// seq, and sessions.last_seq with them.
func convertSessionEvents(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE session_events RENAME TO session_events_old;
		CREATE TABLE session_events (
			session_id  TEXT NOT NULL,
			seq         INTEGER NOT NULL,
			type        TEXT NOT NULL,
			payload     TEXT NOT NULL,
			PRIMARY KEY (session_id, seq)
		) WITHOUT ROWID`); err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO session_events(session_id, seq, type, payload) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	rows, err := tx.QueryContext(ctx, `SELECT session_id, seq, payload FROM session_events_old ORDER BY session_id, seq`)
	if err != nil {
		return err
	}
	defer rows.Close()
	shifts := map[string]uint64{}
	for rows.Next() {
		var id string
		var seq uint64
		var payload []byte
		if err := rows.Scan(&id, &seq, &payload); err != nil {
			return err
		}
		evs, err := legacy.Convert(payload)
		if err != nil {
			return fmt.Errorf("event %d of session %s: %w", seq, id, err)
		}
		for i, e := range evs {
			if i > 0 {
				shifts[id]++
			}
			e.SessionID, e.Seq = acp.SessionID(id), seq+shifts[id]
			b, err := json.Marshal(e)
			if err != nil {
				return err
			}
			if _, err := insert.ExecContext(ctx, id, e.Seq, e.Update.Tag(), string(b)); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for id, n := range shifts {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET last_seq = last_seq + ? WHERE id = ?`, n, id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `DROP TABLE session_events_old`)
	return err
}
