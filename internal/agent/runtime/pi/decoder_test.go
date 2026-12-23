package pi

import (
	"slices"
	"strconv"
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestGoldenToolAndText(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	evs := agenttest.Replay(t, d, agenttest.Transcript(protocol.KindPi, "tool_and_text.jsonl"))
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

func TestGoldenErrorRetry(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	evs := agenttest.Replay(t, d, agenttest.Transcript(protocol.KindPi, "error_retry.jsonl"))
	agenttest.CheckTurns(t, evs)
	end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateError)
	if !ok || end.Error.Message != "Connection error." {
		t.Fatalf("last event = %+v, want an error with \"Connection error.\"", evs[len(evs)-1])
	}
	var retries int
	for i, e := range evs {
		if _, ok := protocol.StateOf(e.Update).(acp.StateUpdateRunning); ok && i != 0 {
			t.Fatal("a retry opened a second turn")
		}
		if n, ok := e.Update.(acp.SessionUpdateNotice); ok && protocol.NoticeCode(n) == "retry" {
			retries++
		}
	}
	if retries != 3 {
		t.Fatalf("retry notices = %d, want 3", retries)
	}
}

func TestToolEndAnyStructuredContent(t *testing.T) {
	evs := decodeAll(t, NewDecoder(),
		`{"type":"tool_execution_start","toolCallId":"r1","toolName":"read","args":{"path":"README.md"}}`,
		`{"type":"tool_execution_start","toolCallId":"b1","toolName":"bash","args":{"command":"false"}}`,
		`{"type":"tool_execution_end","toolCallId":"r1","toolName":"read","result":{"content":[{"type":"text","text":"# Title"}],"structuredContent":"# Title"},"isError":false}`,
		`{"type":"tool_execution_end","toolCallId":"b1","toolName":"bash","result":{"content":[{"type":"text","text":""}],"structuredContent":{"exit_code":1}},"isError":true}`,
	)
	read, ok := agenttest.Call(evs, "r1")
	if !ok || protocol.ToolText(read.Content.Or(nil)) != "# Title" || protocol.ToolMetaOf(read).ExitCode != nil {
		t.Errorf("read: found=%t call=%+v; want output \"# Title\" and no exit code", ok, read)
	}
	bash, ok := agenttest.Call(evs, "b1")
	exit := protocol.ToolMetaOf(bash).ExitCode
	if !ok || exit == nil || *exit != 1 || bash.Status.Or("") != acp.ToolCallStatusFailed {
		t.Errorf("bash: found=%t call=%+v; want exit code 1, failed", ok, bash)
	}
}

func decodeAll(t *testing.T, d *Decoder, recs ...string) []protocol.Event {
	t.Helper()
	var evs []protocol.Event
	for _, rec := range recs {
		out, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatalf("Decode(%s): %v", rec, err)
		}
		evs = append(evs, out...)
	}
	return evs
}

func TestCompactionTurns(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	evs := decodeAll(t, d,
		`{"type":"compaction_start","reason":"threshold"}`,
		`{"type":"compaction_end","reason":"threshold","aborted":false}`,
		`{"type":"agent_start"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"stopReason":"stop"}}`,
		`{"type":"compaction_end","reason":"overflow","aborted":false,"errorMessage":"Context overflow recovery failed after one compact-and-retry attempt."}`,
		`{"type":"agent_settled","aborted":false}`,
		`{"type":"compaction_start","reason":"manual"}`,
		`{"type":"compaction_end","reason":"manual","aborted":true}`,
	)
	agenttest.CheckTurns(t, evs)
	want := []string{
		"turn-1 running input",
		"turn-1 compaction_update turn-1:compact-1 in_progress",
		"turn-1 compaction_update turn-1:compact-1 completed",
		"turn-1 agent_message turn-1:m0:0",
		"turn-1 compaction_update turn-1:compact-2 failed",
		"turn-1 end_turn",
		"compaction_update compact-3 in_progress",
		"compaction_update compact-3 cancelled",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestRefusedPrompt(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	evs := decodeAll(t, d,
		`{"type":"compaction_start","reason":"threshold"}`,
		`{"type":"compaction_end","reason":"threshold","aborted":false}`,
	)
	evs = append(evs, d.Refused("pi: prompt: boom")...)
	d.NoteInput()
	evs = append(evs, d.Refused("pi: prompt: no model")...)
	evs = append(evs, decodeAll(t, d, `{"type":"agent_start"}`)...)
	d.NoteInput()
	if out := d.Refused("pi: prompt: busy"); out != nil {
		t.Fatalf("Refused during a run = %+v, want no events", out)
	}
	evs = append(evs, decodeAll(t, d, `{"type":"agent_settled","aborted":false}`)...)
	agenttest.CheckTurns(t, evs)
	want := []string{
		"turn-1 running input",
		"turn-1 compaction_update turn-1:compact-1 in_progress",
		"turn-1 compaction_update turn-1:compact-1 completed",
		"turn-1 error",
		"turn-2 running auto",
		"turn-2 end_turn",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
	if end, ok := agenttest.End(evs[3]).(acp.IdleStateUpdateError); !ok || end.Error.Message != "pi: prompt: boom" {
		t.Fatalf("refused turn = %+v, want the RPC error", evs[3])
	}
}

func TestInlineThoughtSplitsLeadText(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	start := `{"type":"message_start","message":{"role":"assistant","content":[]}}`
	textStart := `{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":0}}`
	delta := func(s string) string {
		return `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":` + strconv.Quote(s) + `}}`
	}
	end := func(text string) string {
		return `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":` + strconv.Quote(text) + `}],"stopReason":"stop"}}`
	}
	turnEnd := func(text string) string {
		return `{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":` + strconv.Quote(text) + `}],"stopReason":"stop"}}`
	}
	first := "The user asks.\n</think>\n\nHi there"
	second := "Check `a.go`.</think>Done."
	third := "No tag here."
	evs := decodeAll(t, d,
		`{"type":"agent_start"}`,
		start, textStart, delta("The user asks.\n</th"), delta("ink>\n"), delta("\nHi"), delta(" there"), end(first),
		start, textStart, delta("Check `a.go`."), delta("</think>Done."), end(second),
		start, textStart, delta("No tag "), delta("here."), end(third), turnEnd(third),
		`{"type":"agent_settled","aborted":false}`,
	)
	agenttest.CheckTurns(t, evs)

	type ev struct{ line, text string }
	var got []ev
	for i, line := range agenttest.Lines(evs) {
		switch evs[i].Update.(type) {
		case acp.SessionUpdateAgentMessage, acp.SessionUpdateAgentThought,
			acp.SessionUpdateAgentMessageChunk, acp.SessionUpdateAgentThoughtChunk:
			got = append(got, ev{line, agenttest.Text(evs[i].Update)})
		}
	}
	const (
		m1 = "turn-1:m1:0"
		m2 = "turn-1:m2:0"
		m3 = "turn-1:m3:0"
	)
	want := []ev{
		{"turn-1 agent_message " + m1 + " start", ""},
		{"turn-1 agent_message_chunk " + m1, "The user asks.\n</th"},
		{"turn-1 agent_message " + m1, ""},
		{"turn-1 agent_thought " + m1, "The user asks."},
		{"turn-1 agent_message " + m1 + ":answer start", ""},
		{"turn-1 agent_message_chunk " + m1 + ":answer", "Hi"},
		{"turn-1 agent_message_chunk " + m1 + ":answer", " there"},
		{"turn-1 agent_message " + m1 + ":answer", "Hi there"},
		{"turn-1 agent_thought " + m2 + " start", ""},
		{"turn-1 agent_thought_chunk " + m2, "Check `a.go`."},
		{"turn-1 agent_thought " + m2, "Check `a.go`."},
		{"turn-1 agent_message " + m2 + ":answer start", ""},
		{"turn-1 agent_message_chunk " + m2 + ":answer", "Done."},
		{"turn-1 agent_message " + m2 + ":answer", "Done."},
		{"turn-1 agent_thought " + m3 + " start", ""},
		{"turn-1 agent_thought_chunk " + m3, "No tag "},
		{"turn-1 agent_thought_chunk " + m3, "here."},
		{"turn-1 agent_thought " + m3, ""},
		{"turn-1 agent_message " + m3, "No tag here."},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events:\n%q\nwant:\n%q", got, want)
	}
	// Verify that retracted provisional updates explicitly clear content with null.
	var clearedMsg, clearedThought bool
	for _, e := range evs {
		switch u := e.Update.(type) {
		case acp.SessionUpdateAgentMessage:
			if string(u.MessageID) == m1 && u.Content.IsNull() {
				clearedMsg = true
			}
		case acp.SessionUpdateAgentThought:
			if string(u.MessageID) == m3 && u.Content.IsNull() {
				clearedThought = true
			}
		}
	}
	if !clearedMsg || !clearedThought {
		t.Fatalf("clearedMsg=%v clearedThought=%v, want both true", clearedMsg, clearedThought)
	}
	last, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
	if answer, _ := protocol.Answer(last); !ok || answer != third {
		t.Fatalf("last event = %+v, want end_turn with answer %q", evs[len(evs)-1], third)
	}
}

func TestInlineThoughtTurnAnswer(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	text := strconv.Quote("Plan it.</think>\n\nThe answer.")
	evs := decodeAll(t, d,
		`{"type":"agent_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":`+text+`}],"stopReason":"stop"}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":`+text+`}],"stopReason":"stop"}}`,
		`{"type":"agent_settled","aborted":false}`,
	)
	agenttest.CheckTurns(t, evs)
	var texts []string
	for _, e := range evs {
		switch e.Update.(type) {
		case acp.SessionUpdateAgentMessage, acp.SessionUpdateAgentThought:
			texts = append(texts, e.Update.Tag()+"="+agenttest.Text(e.Update))
		}
	}
	if want := []string{"agent_thought=Plan it.", "agent_message=The answer."}; !slices.Equal(texts, want) {
		t.Fatalf("messages = %q, want %q", texts, want)
	}
	end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
	if answer, _ := protocol.Answer(end); !ok || answer != "The answer." {
		t.Fatalf("last event = %+v, want end_turn with answer %q", evs[len(evs)-1], "The answer.")
	}
}

func TestThinkingAndTextEndCompleteBlocksBeforeMessageEnd(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	evs := decodeAll(t, d,
		`{"type":"agent_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"Let me check."}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_end","contentIndex":0,"content":"Let me check."}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":1}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"All good."}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":1,"content":"All good."}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Let me check."},{"type":"text","text":"All good."}],"stopReason":"stop"}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Let me check."},{"type":"text","text":"All good."}],"stopReason":"stop"}}`,
		`{"type":"agent_settled","aborted":false}`,
	)
	agenttest.CheckTurns(t, evs)
	want := []string{
		"turn-1 running input",
		"turn-1 agent_thought turn-1:m1:0 start",
		"turn-1 agent_thought_chunk turn-1:m1:0",
		"turn-1 agent_thought turn-1:m1:0",
		"turn-1 agent_message turn-1:m1:1 start",
		"turn-1 agent_message_chunk turn-1:m1:1",
		"turn-1 agent_message turn-1:m1:1",
		"turn-1 end_turn",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestInlineThoughtWithTextEndDoesNotDuplicate(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	full := "Plan it.</think>\n\nThe answer."
	evs := decodeAll(t, d,
		`{"type":"agent_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":0}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":`+strconv.Quote("Plan it.</think>\n\n")+`}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"The answer."}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":`+strconv.Quote(full)+`}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":`+strconv.Quote(full)+`}],"stopReason":"stop"}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":`+strconv.Quote(full)+`}],"stopReason":"stop"}}`,
		`{"type":"agent_settled","aborted":false}`,
	)
	agenttest.CheckTurns(t, evs)
	want := []string{
		"turn-1 running input",
		"turn-1 agent_thought turn-1:m1:0",
		"turn-1 agent_message turn-1:m1:0:answer start",
		"turn-1 agent_message_chunk turn-1:m1:0:answer",
		"turn-1 agent_message turn-1:m1:0:answer",
		"turn-1 end_turn",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestExplicitThinkTagNeverLeaksToAgentMessage(t *testing.T) {
	d := NewDecoder()
	d.NoteInput()
	start := `{"type":"message_start","message":{"role":"assistant","content":[]}}`
	textStart := func(idx int) string {
		return `{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":` + strconv.Itoa(idx) + `}}`
	}
	delta := func(idx int, s string) string {
		return `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":` + strconv.Itoa(idx) + `,"delta":` + strconv.Quote(s) + `}}`
	}
	textEnd := func(idx int, s string) string {
		return `{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":` + strconv.Itoa(idx) + `,"content":` + strconv.Quote(s) + `}}`
	}

	m1Full := " \n<think>\nPlan step 1.\n</think>\n\nHello!"
	m2Full := "Plain reply without thinking."
	m3Full := "<think>\nSecond block thought.</think>\nAfter tool."
	m4Full := "<think>\nTruncated thought without close"

	evs := decodeAll(t, d,
		`{"type":"agent_start"}`,
		// First message in session: explicit <think> split across chunks must NEVER emit agent_message for thinking.
		start, textStart(0), delta(0, " \n<th"), delta(0, "ink>\nPlan"), delta(0, " step 1.\n</th"), delta(0, "ink>\n\nHel"), delta(0, "lo!"), textEnd(0, m1Full),
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":`+strconv.Quote(m1Full)+`}],"stopReason":"stop"}}`,
		// Second message: explicit <think> must NOT make subsequent normal messages stream as thought.
		start, textStart(0), delta(0, "Plain reply "), delta(0, "without thinking."), textEnd(0, m2Full),
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":`+strconv.Quote(m2Full)+`}],"stopReason":"stop"}}`,
		// Third message: explicit <think> at contentIndex > 0 must also split cleanly.
		start, textStart(1), delta(1, "<think>\nSecond block "), delta(1, "thought.</think>\nAfter tool."), textEnd(1, m3Full),
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":""},{"type":"text","text":`+strconv.Quote(m3Full)+`}],"stopReason":"stop"}}`,
		// Fourth message: unclosed explicit <think> must remain agent_thought, never agent_message or turn answer.
		start, textStart(0), delta(0, "<think>\nTruncated "), delta(0, "thought without close"), textEnd(0, m4Full),
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":`+strconv.Quote(m4Full)+`}],"stopReason":"length"}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":`+strconv.Quote(m4Full)+`}],"stopReason":"length"}}`,
		`{"type":"agent_settled","aborted":false}`,
	)
	agenttest.CheckTurns(t, evs)

	for _, e := range evs {
		switch u := e.Update.(type) {
		case acp.SessionUpdateAgentMessage, acp.SessionUpdateAgentMessageChunk:
			txt := agenttest.Text(u)
			if txt == "Plan" || txt == "Truncated " || len(txt) > 0 && (txt[0] == '<' || txt == "Plan step 1.") {
				t.Fatalf("thinking leaked into agent message event: %+v", e)
			}
		case acp.SessionUpdateAgentThoughtChunk:
			if txt := agenttest.Text(u); txt == "Plain reply " {
				t.Fatalf("normal reply misrouted to agent_thought_chunk: %+v", e)
			}
		}
	}
	end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
	if answer, _ := protocol.Answer(end); !ok || answer != "" {
		t.Fatalf("end_turn answer for truncated <think> = %q (ok=%v), want empty", answer, ok)
	}
}

func TestSessionInfoChangedTitle(t *testing.T) {
	d := NewDecoder()
	evs := decodeAll(t, d,
		`{"type":"session_info_changed","name":"   "}`,
		`{"type":"session_info_changed","name":"Refactor RPC router"}`,
		`{"type":"session_info_changed","name":"Refactor RPC router"}`,
		`{"type":"session_info_changed","name":"Refactor   RPC\trouter v2"}`,
	)
	if len(evs) != 2 {
		t.Fatalf("events = %+v, want 2 title updates", evs)
	}
	if got := evs[0].Update.(acp.SessionUpdateSessionInfoUpdate).Title.Or(""); got != "Refactor RPC router" {
		t.Fatalf("first title = %q", got)
	}
	if got := evs[1].Update.(acp.SessionUpdateSessionInfoUpdate).Title.Or(""); got != "Refactor RPC router v2" {
		t.Fatalf("second title = %q", got)
	}
}
