package model

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSessionEvents(t *testing.T) {
	open(t)
	ctx := t.Context()
	const id string = "ses_events"
	event := func(seq uint64, u acp.SessionUpdate) protocol.Event {
		e := protocol.NewEvent("", u)
		e.SessionID, e.Seq = acp.SessionID(id), seq
		return e
	}
	if commands, err := LastSessionCommands(ctx, ReadDB, id); err != nil || commands != nil {
		t.Fatalf("commands of a session without events = %v (%v), want none", commands, err)
	}
	for _, e := range []protocol.Event{
		event(1, command.Update([]command.Command{{Name: "old"}})),
		event(2, protocol.Lifecycle{Kind: protocol.LifecycleStarted, Ref: &protocol.SessionRef{Kind: protocol.KindPi, NativeID: "n1"}}.Update()),
		event(3, command.Update([]command.Command{{Name: "build", ArgsHint: "target"}})),
	} {
		if fresh, err := AddSessionEvent(ctx, WriteDB, id, e); err != nil || !fresh {
			t.Fatalf("insert %d: %v (%v)", e.Seq, fresh, err)
		}
	}
	if fresh, err := AddSessionEvent(ctx, WriteDB, id, event(3, protocol.Running(protocol.CauseInput))); err != nil || fresh {
		t.Fatalf("duplicate seq: %v (%v)", fresh, err)
	}

	tags := map[int]string{}
	rows, err := ReadDB.QueryContext(ctx, "SELECT seq, type, payload FROM session_events WHERE session_id = ? ORDER BY seq", id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var tag string
		var payload []byte
		if err := rows.Scan(&seq, &tag, &payload); err != nil {
			t.Fatal(err)
		}
		n, err := acp.Decode[acp.UpdateSessionNotification](payload)
		if err != nil || n.Update.Tag() != tag {
			t.Fatalf("row %d: type %q, payload %s (%v)", seq, tag, payload, err)
		}
		tags[seq] = tag
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if tags[1] != "available_commands_update" || tags[2] != string(protocol.LifecycleStarted) {
		t.Fatalf("stored types = %v", tags)
	}

	commands, err := LastSessionCommands(ctx, ReadDB, id)
	if err != nil || len(commands) != 1 || commands[0].Name != "build" || commands[0].ArgsHint != "target" {
		t.Fatalf("last commands = %v (%v), want build with its hint", commands, err)
	}
	events, err := ListSessionEvents(ctx, ReadDB, id, 1, 10)
	if err != nil || len(events) != 2 || events[0].Seq != 2 || events[1].Seq != 3 {
		t.Fatalf("events after seq 1 = %+v (%v)", events, err)
	}
	if l, ok := protocol.LifecycleOf(events[0].Update); !ok || l.Kind != protocol.LifecycleStarted || l.Ref == nil || l.Ref.NativeID != "n1" || events[0].SessionID != acp.SessionID(id) {
		t.Fatalf("event 2 = %+v, want the start of n1", events[0])
	}
}
