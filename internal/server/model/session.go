package model

import (
	"context"
	"encoding/json"
	"time"

	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Session struct {
	ID        ID
	AgentID   ID
	TaskID    ID
	State     protocol.SessionState
	Ref       *protocol.SessionRef
	Live      bool
	LastSeq   int64
	UpdatedAt time.Time
}

const SessionStopped protocol.SessionState = "stopped"

const sessionCols = `s.id, s.agent_id, s.task_id, s.state, s.ref, s.live, s.last_seq, s.updated_at`

func GetSession(ctx context.Context, db Querier, id ID) (Session, error) {
	return scanSession(db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions s WHERE s.id = ?`, id))
}

func SaveSession(ctx context.Context, db Executor, s Session) error {
	ref := ""
	if s.Ref != nil {
		b, err := json.Marshal(s.Ref)
		if err != nil {
			return err
		}
		ref = string(b)
	}
	_, err := exec(ctx, db, `INSERT INTO sessions(id, agent_id, task_id, state, ref, live, last_seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET state = excluded.state, ref = excluded.ref, live = excluded.live,
			last_seq = excluded.last_seq, updated_at = excluded.updated_at`,
		s.ID, s.AgentID, s.TaskID, s.State, ref, b2i(s.Live), s.LastSeq, ms(s.UpdatedAt))
	return err
}

func ListSessionsOnMachine(ctx context.Context, db Querier, machineID ID) ([]Session, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions s JOIN agents a ON a.id = s.agent_id
		WHERE a.machine_id = ? ORDER BY s.id`, machineID)
	return collect(rows, err, scanSession)
}

func scanSession(sc scanner) (Session, error) {
	var s Session
	var state, ref string
	var updated int64
	var live int
	if err := sc.Scan(&s.ID, &s.AgentID, &s.TaskID, &state, &ref, &live, &s.LastSeq, &updated); err != nil {
		return s, mapErr(err)
	}
	s.State, s.Live, s.UpdatedAt = protocol.SessionState(state), live != 0, tm(updated)
	if ref != "" {
		s.Ref = new(protocol.SessionRef)
		if err := json.Unmarshal([]byte(ref), s.Ref); err != nil {
			return s, err
		}
	}
	return s, nil
}

func limitOr(n int) int {
	switch {
	case n <= 0:
		return 500
	case n > 5000:
		return 5000
	default:
		return n
	}
}

func AddSessionEvent(ctx context.Context, db Executor, sessionID ID, e protocol.Event) (bool, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return false, err
	}
	res, err := exec(ctx, db, `INSERT INTO session_events(session_id, seq, type, payload) VALUES (?, ?, ?, ?)
		ON CONFLICT(session_id, seq) DO NOTHING`, sessionID, e.Seq, e.Update.Tag(), string(b))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func ListSessionEvents(ctx context.Context, db Querier, sessionID ID, after int64, limit int) ([]protocol.Event, error) {
	rows, err := db.QueryContext(ctx, `SELECT payload FROM session_events WHERE session_id = ? AND seq > ? ORDER BY seq LIMIT ?`,
		sessionID, after, limitOr(limit))
	return collect(rows, err, scanEvent)
}

func LastSessionCommands(ctx context.Context, db Querier, sessionID ID) ([]command.Command, error) {
	rows, err := db.QueryContext(ctx, `SELECT payload FROM session_events WHERE session_id = ? AND type IN (?, ?, ?, ?)
		ORDER BY seq DESC LIMIT 20`, sessionID, protocol.SessionStarted, protocol.SessionUpdated, protocol.SessionReset, "available_commands_update")
	evs, err := collect(rows, err, scanEvent)
	if err != nil {
		return nil, err
	}
	for _, e := range evs {
		if info := e.Session(); info != nil && len(info.Commands) > 0 {
			return info.Commands, nil
		}
	}
	return nil, nil
}

func scanEvent(s scanner) (protocol.Event, error) {
	var e protocol.Event
	var p string
	if err := s.Scan(&p); err != nil {
		return e, mapErr(err)
	}
	return e, json.Unmarshal([]byte(p), &e)
}
