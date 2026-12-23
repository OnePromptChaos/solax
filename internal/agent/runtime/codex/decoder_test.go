package codex

import (
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestGoldenToolAndText(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(protocol.KindCodex, "tool_and_text.jsonl"))
	agenttest.CheckTurns(t, evs)
	if _, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn); !ok {
		t.Fatalf("last event = %+v, want end_turn", evs[len(evs)-1])
	}
	var tool, text bool
	for _, e := range evs {
		switch u := e.Update.(type) {
		case acp.SessionUpdateToolCallUpdate:
			tool = tool || (u.Kind.Or("") == acp.ToolKindExecute && protocol.ToolText(u.Content.Or(nil)) != "")
		case acp.SessionUpdateAgentMessage:
			text = text || agenttest.Text(e.Update) == "hello"
		}
	}
	if !tool || !text {
		t.Fatalf("execute tool with output = %v, final text \"hello\" = %v", tool, text)
	}
}

func TestThreadNameUpdates(t *testing.T) {
	d := NewDecoder()

	// Empty or whitespace-only names are ignored.
	if evs, err := d.Decode([]byte(`{"method":"thread/name/updated","params":{"threadId":"th_1","threadName":"   "}}`)); err != nil || len(evs) != 0 {
		t.Fatalf("blank threadName = (%+v, %v), want none", evs, err)
	}

	// thread/started with name emits session_info_update.
	evs, err := d.Decode([]byte(`{"method":"thread/started","params":{"thread":{"id":"th_1","name":"Initial title"}}}`))
	if err != nil || len(evs) != 1 {
		t.Fatalf("thread/started = (%+v, %v)", evs, err)
	}
	if u, ok := evs[0].Update.(acp.SessionUpdateSessionInfoUpdate); !ok || u.Title.Or("") != "Initial title" {
		t.Fatalf("started title = %+v", evs[0].Update)
	}

	// Duplicate title is suppressed.
	if evs, err := d.Decode([]byte(`{"method":"thread/name/updated","params":{"threadId":"th_1","threadName":"Initial title"}}`)); err != nil || len(evs) != 0 {
		t.Fatalf("duplicate title = (%+v, %v), want none", evs, err)
	}

	// Updated title emits session_info_update.
	evs, err = d.Decode([]byte(`{"method":"thread/name/updated","params":{"threadId":"th_1","threadName":"Fix   reconnect\nbug"}}`))
	if err != nil || len(evs) != 1 {
		t.Fatalf("updated title = (%+v, %v)", evs, err)
	}
	if u, ok := evs[0].Update.(acp.SessionUpdateSessionInfoUpdate); !ok || u.Title.Or("") != "Fix reconnect bug" {
		t.Fatalf("updated title = %+v", evs[0].Update)
	}

	// After ResetTitle, the same title can be emitted again on a new thread.
	d.ResetTitle()
	if evs, err := d.Decode([]byte(`{"method":"thread/name/updated","params":{"threadId":"th_2","threadName":"Fix reconnect bug"}}`)); err != nil || len(evs) != 1 {
		t.Fatalf("after reset = (%+v, %v), want 1 event", evs, err)
	}
}
