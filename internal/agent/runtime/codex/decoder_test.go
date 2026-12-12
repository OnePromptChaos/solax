package codex

import (
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestGoldenToolAndText(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(protocol.KindCodex, "tool_and_text.jsonl"))
	agenttest.CheckTurns(t, evs)
	last := evs[len(evs)-1]
	if last.Type() != protocol.TurnCompleted || last.Turn().Status != protocol.TurnOK {
		t.Fatalf("last event = %+v, want a completed turn", last)
	}
	var tool, text bool
	for _, e := range evs {
		if e.Type() != protocol.ItemCompleted {
			continue
		}
		switch e.Item().Kind {
		case protocol.ItemToolCall:
			tool = e.Item().Tool.Class == protocol.ToolShell && e.Item().Tool.Output != ""
		case protocol.ItemAgentMessage:
			text = text || e.Item().Text == "hello"
		}
	}
	if !tool || !text {
		t.Fatalf("shell tool with output = %v, final text \"hello\" = %v", tool, text)
	}
}
