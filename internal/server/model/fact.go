package model

import "context"

// Fact is the state of one object as a session last saw it: for example,
// "agent coder@mac (claude)" is "online".
type Fact struct {
	Object ID     // the agent or machine
	Label  string // the object as the agent reads it
	State  string
}

// ListFacts returns the facts that a session saw, in the order of
// SaveFacts.
func ListFacts(ctx context.Context, db Querier, sessionID ID) ([]Fact, error) {
	rows, err := db.QueryContext(ctx, `SELECT object_id, label, state FROM session_facts
		WHERE session_id = ? ORDER BY pos`, sessionID)
	return collect(rows, err, func(s scanner) (Fact, error) {
		var f Fact
		return f, mapErr(s.Scan(&f.Object, &f.Label, &f.State))
	})
}

// SaveFacts replaces the facts that a session saw.
func SaveFacts(ctx context.Context, db Executor, sessionID ID, facts []Fact) error {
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
