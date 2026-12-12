package model

import "context"

type Fact struct {
	Object string
	Label  string
	State  string
}

func ListFacts(ctx context.Context, db Querier, sessionID string) ([]Fact, error) {
	rows, err := db.QueryContext(ctx, `SELECT object_id, label, state FROM session_facts
		WHERE session_id = ? ORDER BY pos`, sessionID)
	return collect(rows, err, func(s scanner) (Fact, error) {
		var f Fact
		return f, mapErr(s.Scan(&f.Object, &f.Label, &f.State))
	})
}

func SaveFacts(ctx context.Context, db Executor, sessionID string, facts []Fact) error {
	if _, err := exec(ctx, db, `DELETE FROM session_facts WHERE session_id = ?`, sessionID); err != nil {
		return err
	}
	for i, f := range facts {
		if _, err := exec(ctx, db, `INSERT INTO session_facts(session_id, pos, object_id, label, state) VALUES (?, ?, ?, ?, ?)`,
			sessionID, i, f.Object, f.Label, f.State); err != nil {
			return err
		}
	}
	return nil
}
