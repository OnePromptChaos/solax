package agy

import (
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func sameTokens(u *acp.Usage, in, out, cache uint64) bool {
	return u != nil && u.InputTokens == in && u.OutputTokens == out && u.CachedReadTokens != nil && *u.CachedReadTokens == cache
}

func TestDecodeStreamingAndCumulativeUsage(t *testing.T) {
	dec := NewDecoder()
	dec.NoteInput("in-1", "say apple")
	lines := []string{
		`{"event":"init","conversation_id":"conv-1","init":{"cwd":"/tmp","model":"gemini-4-carbon-medium","permission_mode":"always-proceed"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":0,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo apple"}}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":1,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo apple"},"output":"apple\n"}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"app"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"le\n"}}`,
		`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"apple\n","num_turns":1,"usage":{"input_tokens":100,"output_tokens":20,"cache_read_tokens":40,"total_tokens":120}}}`,
	}
	var all []protocol.Event
	for _, l := range lines {
		evs, err := dec.Decode([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, evs...)
	}
	if dec.SessionID != "conv-1" || dec.Model() != "gemini-4-carbon-medium" {
		t.Fatalf("session = %q %q", dec.SessionID, dec.Model())
	}
	agenttest.CheckTurns(t, all)
	end, ok := agenttest.End(all[len(all)-1]).(acp.IdleStateUpdateEndTurn)
	if answer, _ := protocol.Answer(end); !ok || answer != "apple" {
		t.Errorf("last event = %+v, want end_turn with answer apple", all[len(all)-1])
	}
	tool, ok := agenttest.Call(all, "turn-1:step-1")
	if !ok || tool.Kind.Or("") != acp.ToolKindExecute || tool.Status.Or("") != acp.ToolCallStatusCompleted || protocol.ToolText(tool.Content.Or(nil)) != "apple\n" {
		t.Errorf("tool = %+v", tool)
	}
	if !sameTokens(end.Usage, 100, 20, 40) {
		t.Errorf("turn 1 usage = %+v, want in=100 out=20 cache=40", end.Usage)
	}

	dec.NoteInput("in-2", "repeat")
	turn2 := []string{
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":3,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":4,"state":"DONE","step_type":"agent_response","text_delta":"apple\n"}}`,
		`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"apple\n","num_turns":2,"usage":{"input_tokens":150,"output_tokens":35,"cache_read_tokens":130,"total_tokens":185}}}`,
	}
	var u2 *acp.Usage
	for _, l := range turn2 {
		evs, err := dec.Decode([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if end, ok := agenttest.End(e).(acp.IdleStateUpdateEndTurn); ok {
				u2 = end.Usage
			}
		}
	}
	if !sameTokens(u2, 50, 15, 90) {
		t.Errorf("turn 2 delta usage = %+v, want in=50 out=15 cache=90", u2)
	}
}

func TestDecodeErrorResult(t *testing.T) {
	dec := NewDecoder()
	dec.NoteInput("in-1", "fail")
	evs, err := dec.Decode([]byte(`{"event":"result","result":{"conversation_id":"c2","status":"ERROR","error":"authentication required"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateError); !ok || end.Error.Message != "authentication required" {
		t.Fatalf("last event = %+v, want an error with \"authentication required\"", evs[len(evs)-1])
	}
}

func TestDecodeTitleEvents(t *testing.T) {
	d := NewDecoder()
	evs, err := d.Decode([]byte(`{"event":"init","conversation_id":"conv-1","init":{"model":"gemini","title":"(untitled)"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if _, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
			t.Fatalf("should ignore (untitled): %+v", e)
		}
	}

	evs, err = d.Decode([]byte(`{"event":"session_info_update","conversation_id":"conv-1","session_info":{"title":"Streamed Agy Title"}}`))
	if err != nil || len(evs) != 1 {
		t.Fatalf("session_info_update = (%+v, %v)", evs, err)
	}
	if got := evs[0].Update.(acp.SessionUpdateSessionInfoUpdate).Title.Or(""); got != "Streamed Agy Title" {
		t.Fatalf("title = %q", got)
	}

	// Duplicate title is ignored.
	if evs, err := d.Decode([]byte(`{"event":"title_update","conversation_id":"conv-1","title":"Streamed Agy Title"}`)); err != nil || len(evs) != 0 {
		t.Fatalf("duplicate title_update = (%+v, %v), want none", evs, err)
	}
}

func TestDecodeNormalizesFamilyModelAndEffort(t *testing.T) {
	cat := parseAgyModelCatalog([]byte("gemini-4-neon-low\tGemini Neon (Low)\ngemini-4-neon-xhigh\tGemini Neon (XHigh)\n"))
	d := NewDecoder()
	d.NormalizeModel = func(raw string) (string, string) { return cat.normalizeReported(raw, "") }
	evs, err := d.Decode([]byte(`{"event":"init","conversation_id":"conv-1","init":{"model":"gemini-4-neon-xhigh"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.Model() != "gemini-4-neon" {
		t.Fatalf("Model() = %q, want gemini-4-neon", d.Model())
	}
	var gotModel, gotEffort string
	for _, ev := range evs {
		if u, ok := ev.Update.(acp.SessionUpdateConfigOptionUpdate); ok {
			gotModel, _ = protocol.ModelOf(u)
			gotEffort, _ = protocol.EffortOf(u)
		}
	}
	if gotModel != "gemini-4-neon" || gotEffort != "xhigh" {
		t.Fatalf("config update = (%q, %q), want (gemini-4-neon, xhigh)", gotModel, gotEffort)
	}
}
