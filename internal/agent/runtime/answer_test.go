package runtime

import (
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/agent/runtime/agy"
	"github.com/austiecodes/solax/internal/agent/runtime/claude"
	"github.com/austiecodes/solax/internal/agent/runtime/codex"
	"github.com/austiecodes/solax/internal/agent/runtime/pi"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestTurnAnswer(t *testing.T) {
	const codexStart = `{"method":"turn/started","params":{"turn":{"id":"t"}}}`
	const codexDone = `{"method":"turn/completed","params":{"turn":{"id":"t","status":"completed","items":[]}}}`
	cases := []struct {
		name    string
		decoder agenttest.Decoder
		records []string
		want    string
	}{
		{"pi tool step", pi.NewDecoder(), []string{
			`{"type":"agent_start"}`,
			`{"type":"turn_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"checking"},{"type":"toolCall"}]}}`,
			`{"type":"agent_settled"}`,
		}, ""},
		{"pi final text blocks", pi.NewDecoder(), []string{
			`{"type":"agent_start"}`,
			`{"type":"turn_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"checking"}]}}`,
			`{"type":"turn_start"}`,
			`{"type":"turn_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"first"},{"type":"thinking","thinking":"private"},{"type":"text","text":"second"}]}}`,
			`{"type":"agent_settled"}`,
		}, "first\nsecond"},
		{"claude empty result", claude.NewDecoder(), []string{
			`{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"checking"},{"type":"tool_use","id":"c","name":"Read"}]}}`,
			`{"type":"result","subtype":"success","result":""}`,
		}, ""},
		{"claude split tool clears text", claude.NewDecoder(), []string{
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"checking"}]}}`,
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"c","name":"Read"}]}}`,
			`{"type":"result","subtype":"success","result":""}`,
		}, ""},
		{"claude fallback final text", claude.NewDecoder(), []string{
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"checking"},{"type":"tool_use","id":"c","name":"Read"}]}}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"ok"}]}}`,
			`{"type":"assistant","message":{"id":"m2","content":[{"type":"thinking","thinking":"private"}]}}`,
			`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"first"}]}}`,
			`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"second"}]}}`,
			`{"type":"result","subtype":"success","result":""}`,
		}, "first\nsecond"},
		{"claude thinking only after tool", claude.NewDecoder(), []string{
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"checking"},{"type":"tool_use","id":"c","name":"Read"}]}}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"ok"}]}}`,
			`{"type":"assistant","message":{"id":"m2","content":[{"type":"thinking","thinking":"private"}]}}`,
			`{"type":"result","subtype":"success","result":""}`,
		}, ""},
		{"claude ignores subagent text", claude.NewDecoder(), []string{
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"c","name":"Agent"}]}}`,
			`{"type":"assistant","parent_tool_use_id":"c","message":{"id":"sub1","content":[{"type":"text","text":"subagent answer"}]}}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"ok"}]}}`,
			`{"type":"result","subtype":"success","result":""}`,
		}, ""},
		{"claude tool stop", claude.NewDecoder(), []string{
			`{"type":"result","subtype":"success","stop_reason":"tool_use","result":"checking"}`,
		}, ""},
		{"codex commentary", codex.NewDecoder(), []string{
			codexStart,
			`{"method":"item/completed","params":{"turnId":"t","item":{"type":"agentMessage","id":"m","phase":"commentary","text":"checking"}}}`,
			codexDone,
		}, ""},
		{"codex unphased text before tool", codex.NewDecoder(), []string{
			codexStart,
			`{"method":"item/completed","params":{"turnId":"t","item":{"type":"agentMessage","id":"m","text":"checking"}}}`,
			`{"method":"item/completed","params":{"turnId":"t","item":{"type":"commandExecution","id":"c"}}}`,
			codexDone,
		}, ""},
		{"codex unphased terminal text", codex.NewDecoder(), []string{
			codexStart,
			`{"method":"item/completed","params":{"turnId":"t","item":{"type":"agentMessage","id":"m","text":"done"}}}`,
			codexDone,
		}, "done"},
		{"agy result trims trailing newline", agy.NewDecoder(), []string{
			`{"event":"init","conversation_id":"c1","init":{"cwd":"/tmp"}}`,
			`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":0,"state":"DONE","step_type":"user_input"}}`,
			`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"done\n"}}`,
			`{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"done\n"}}`,
		}, "done"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var answers []string
			for _, record := range tc.records {
				events, err := tc.decoder.Decode([]byte(record))
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range events {
					idle, ok := protocol.StateOf(e.Update).(acp.StateUpdateIdle)
					if !ok {
						continue
					}
					end, ok := idle.Value.As[acp.IdleStateUpdateEndTurn]()
					if !ok {
						t.Fatalf("turn ended with %s, want end_turn", idle.Value.Tag())
					}
					answer, ok := protocol.Answer(end)
					if !ok {
						t.Fatal("end_turn has no answer")
					}
					answers = append(answers, answer)
				}
			}
			if len(answers) != 1 || answers[0] != tc.want {
				t.Errorf("answers = %q, want [%q]", answers, tc.want)
			}
		})
	}
}
