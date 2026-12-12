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
		switch u := e.Update.Variant().(type) {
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
