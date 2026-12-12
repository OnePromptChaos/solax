package model

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMixedSessionHistory(t *testing.T) {
	open(t)
	ctx := t.Context()
	const id ID = "ses_history"
	const old = `{"session_id":"ses_history","seq":1,"type":"session.started","session":{"commands":[{"name":"old"}]}}`
	if _, err := WriteDB.ExecContext(ctx, "INSERT INTO session_events(session_id,seq,type,payload) VALUES (?,?,?,?)", id, 1, "session.started", old); err != nil {
		t.Fatal(err)
	}
	commands, err := LastSessionCommands(ctx, ReadDB, id)
	if err != nil || len(commands) != 1 || commands[0].Name != "old" {
		t.Fatalf("legacy commands: %v (%v)", commands, err)
	}
	info := protocol.SessionInfo{Commands: []command.Command{{Name: "build", ArgsHint: "target"}}}
	e := protocol.NewEvent("", protocol.Lifecycle(protocol.SessionUpdated, info))
	e.SessionID, e.Seq = acp.SessionID(id), 2
	if fresh, err := AddSessionEvent(ctx, WriteDB, id, e); err != nil || !fresh {
		t.Fatalf("insert: %v (%v)", fresh, err)
	}
	if fresh, err := AddSessionEvent(ctx, WriteDB, id, e); err != nil || fresh {
		t.Fatalf("duplicate: %v (%v)", fresh, err)
	}
	var tag string
	var payload []byte
	if err := ReadDB.QueryRowContext(ctx, "SELECT type,payload FROM session_events WHERE session_id=? AND seq=2", id).Scan(&tag, &payload); err != nil {
		t.Fatal(err)
	}
	n, err := acp.Decode[acp.UpdateSessionNotification](payload)
	if err != nil || tag != "available_commands_update" || n.Update.Tag() != tag {
		t.Fatalf("stored payload: %s (%v)", payload, err)
	}
	commands, err = LastSessionCommands(ctx, ReadDB, id)
	if err != nil || len(commands) != 1 || commands[0].Name != "build" || commands[0].ArgsHint != "target" {
		t.Fatalf("ACP commands: %v (%v)", commands, err)
	}
	events, err := ListSessionEvents(ctx, ReadDB, id, 0, 10)
	if err != nil || len(events) != 2 || events[0].Type() != protocol.SessionStarted || events[1].Type() != protocol.SessionUpdated || events[1].Seq != 2 {
		t.Fatalf("mixed history: %+v (%v)", events, err)
	}
}
