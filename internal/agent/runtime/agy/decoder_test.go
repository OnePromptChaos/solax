package agy

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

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
	var gotAnswer string
	var gotTool *protocol.ToolCall
	var gotUsage *protocol.Usage
	for _, e := range all {
		switch e.Type() {
		case protocol.ItemCompleted:
			if e.Item() != nil && e.Item().Kind == protocol.ItemToolCall {
				gotTool = e.Item().Tool
			}
		case protocol.TurnCompleted:
			if e.Turn() == nil || e.Turn().Answer == nil {
				t.Fatalf("turn = %+v", e.Turn())
			}
			gotAnswer = *e.Turn().Answer
			gotUsage = e.Turn().Usage
		}
	}
	if gotAnswer != "apple" {
		t.Errorf("answer = %q, want apple", gotAnswer)
	}
	if gotTool == nil || gotTool.Class != protocol.ToolShell || gotTool.Output != "apple\n" {
		t.Errorf("tool = %+v", gotTool)
	}
	if gotUsage == nil || gotUsage.Input != 100 || gotUsage.Output != 20 || gotUsage.CacheRead != 40 {
		t.Errorf("turn 1 usage = %+v", gotUsage)
	}

	dec.NoteInput("in-2", "repeat")
	turn2 := []string{
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":3,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":4,"state":"DONE","step_type":"agent_response","text_delta":"apple\n"}}`,
		`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"apple\n","num_turns":2,"usage":{"input_tokens":150,"output_tokens":35,"cache_read_tokens":130,"total_tokens":185}}}`,
	}
	var u2 *protocol.Usage
	for _, l := range turn2 {
		evs, err := dec.Decode([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if e.Type() == protocol.TurnCompleted && e.Turn() != nil {
				u2 = e.Turn().Usage
			}
		}
	}
	if u2 == nil || u2.Input != 50 || u2.Output != 15 || u2.CacheRead != 90 {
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
	var done *protocol.Turn
	for _, e := range evs {
		if e.Type() == protocol.TurnCompleted {
			done = e.Turn()
		}
	}
	if done == nil || done.Status != protocol.TurnFailed || done.Error == nil || done.Error.Message != "authentication required" {
		t.Fatalf("failed turn = %+v", done)
	}
}
