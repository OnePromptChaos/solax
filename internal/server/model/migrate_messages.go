package model

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"

	"github.com/austiecodes/solax/internal/server/model/legacy"
)

// addMessageUpdates adds the payload column, which holds the ACP update of a
// message. It converts the system messages that reported a task or a
// workflow only as text.
func addMessageUpdates(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN payload TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, text FROM messages WHERE author_kind = 'system' AND kind = 'system'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	payloads := map[string][]byte{}
	for rows.Next() {
		var id, text string
		if err := rows.Scan(&id, &text); err != nil {
			return err
		}
		u, ok := legacy.ChildUpdate(text)
		if !ok {
			continue
		}
		if payloads[id], err = jsonv2.Marshal(u); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for id, payload := range payloads {
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET payload = ? WHERE id = ?`, string(payload), id); err != nil {
			return err
		}
	}
	return nil
}
