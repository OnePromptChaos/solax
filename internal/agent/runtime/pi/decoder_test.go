package pi

import (
	"slices"
	"strconv"
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestGoldenToolAndText(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(protocol.KindPi, "tool_and_text.jsonl"))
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

func TestGoldenErrorRetry(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(protocol.KindPi, "error_retry.jsonl"))
	agenttest.CheckTurns(t, evs)
	last := evs[len(evs)-1]
	if last.Type() != protocol.TurnCompleted || last.Turn().Status != protocol.TurnFailed || last.Turn().Error.Message != "Connection error." {
		t.Fatalf("last event = %+v, want a failed turn", last.Turn())
	}
	var retries int
	for i, e := range evs {
		if e.Type() == protocol.TurnStarted && i != 0 {
			t.Fatal("a retry opened a second turn")
		}
		if e.Type() == protocol.NoticeEmitted && e.Notice().Code == "retry" {
			retries++
		}
	}
	if retries != 3 {
		t.Fatalf("retry notices = %d, want 3", retries)
	}
}

func TestToolEndAnyStructuredContent(t *testing.T) {
	d := NewDecoder()
	recs := []string{
		`{"type":"agent_start"}`,
		`{"type":"tool_execution_start","toolCallId":"r1","toolName":"read","args":{"path":"README.md"}}`,
		`{"type":"tool_execution_start","toolCallId":"b1","toolName":"bash","args":{"command":"false"}}`,
		`{"type":"tool_execution_end","toolCallId":"r1","toolName":"read","result":{"content":[{"type":"text","text":"# Title"}],"structuredContent":"# Title"},"isError":false}`,
		`{"type":"tool_execution_end","toolCallId":"b1","toolName":"bash","result":{"content":[{"type":"text","text":""}],"structuredContent":{"exit_code":1}},"isError":true}`,
	}
	done := map[string]protocol.Item{}
	for _, rec := range recs {
		evs, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatalf("Decode(%s): %v", rec, err)
		}
		for _, e := range evs {
			if e.Type() == protocol.ItemCompleted {
				done[e.Item().ID] = *e.Item()
			}
		}
	}
	read, ok := done["r1"]
	if !ok || read.Tool.Output != "# Title" || read.Tool.ExitCode != nil {
		t.Errorf("read: completed=%t item=%+v; want output \"# Title\" and no exit code", ok, read.Tool)
	}
	bash, ok := done["b1"]
	if !ok || bash.Tool.ExitCode == nil || *bash.Tool.ExitCode != 1 || bash.Status != protocol.StatusFailed {
		t.Errorf("bash: completed=%t item=%+v; want exit code 1, failed", ok, bash)
	}
}

type step struct {
	typ   protocol.EventType
	turn  string
	item  string
	state string
}

func steps(evs []protocol.Event) []step {
	out := make([]step, 0, len(evs))
	for _, e := range evs {
		s := step{typ: e.Type(), turn: e.TurnID}
		switch {
		case e.Item() != nil:
			s.item, s.state = e.Item().ID, string(e.Item().Status)
		case e.Type() == protocol.TurnStarted:
			s.state = string(e.Turn().Cause)
		case e.Type() == protocol.TurnCompleted:
			s.state = string(e.Turn().Status)
		}
		out = append(out, s)
	}
	return out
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
	want := []step{
		{protocol.TurnStarted, "turn-1", "", string(protocol.CauseInput)},
		{protocol.ItemStarted, "turn-1", "turn-1:compact-1", string(protocol.StatusInProgress)},
		{protocol.ItemCompleted, "turn-1", "turn-1:compact-1", string(protocol.StatusCompleted)},
		{protocol.ItemCompleted, "turn-1", "turn-1:m0:0", string(protocol.StatusCompleted)},
		{protocol.ItemCompleted, "turn-1", "turn-1:compact-2", string(protocol.StatusFailed)},
		{protocol.TurnCompleted, "turn-1", "", string(protocol.TurnOK)},
		{protocol.ItemStarted, "", "compact-3", string(protocol.StatusInProgress)},
		{protocol.ItemCompleted, "", "compact-3", string(protocol.StatusInterrupted)},
	}
	if got := steps(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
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
	want := []step{
		{protocol.TurnStarted, "turn-1", "", string(protocol.CauseInput)},
		{protocol.ItemStarted, "turn-1", "turn-1:compact-1", string(protocol.StatusInProgress)},
		{protocol.ItemCompleted, "turn-1", "turn-1:compact-1", string(protocol.StatusCompleted)},
		{protocol.TurnCompleted, "turn-1", "", string(protocol.TurnFailed)},
		{protocol.TurnStarted, "turn-2", "", string(protocol.CauseAuto)},
		{protocol.TurnCompleted, "turn-2", "", string(protocol.TurnOK)},
	}
	if got := steps(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	if e := evs[3]; e.Turn().Error == nil || e.Turn().Error.Message != "pi: prompt: boom" {
		t.Fatalf("refused turn = %+v, want the RPC error", e.Turn())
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

	type ev struct {
		typ  protocol.EventType
		id   string
		kind string
		text string
	}
	var got []ev
	for _, e := range evs {
		switch {
		case e.Item() != nil:
			got = append(got, ev{e.Type(), e.Item().ID, string(e.Item().Kind), e.Item().Text})
		case e.Type() == protocol.ItemDelta:
			d, ok := e.TextDelta()
			if !ok {
				t.Fatal("expected text delta")
			}
			got = append(got, ev{e.Type(), d.ItemID, d.Kind, d.Text})
		}
	}
	const (
		m1 = "turn-1:m1:0"
		m2 = "turn-1:m2:0"
		m3 = "turn-1:m3:0"
	)
	msg, rsn := string(protocol.ItemAgentMessage), string(protocol.ItemReasoning)
	want := []ev{
		{protocol.ItemStarted, m1, msg, ""},
		{protocol.ItemDelta, m1, "text", "The user asks.\n</th"},
		{protocol.ItemCompleted, m1, rsn, "The user asks."},
		{protocol.ItemStarted, m1 + ":answer", msg, ""},
		{protocol.ItemDelta, m1 + ":answer", "text", "Hi"},
		{protocol.ItemDelta, m1 + ":answer", "text", " there"},
		{protocol.ItemCompleted, m1 + ":answer", msg, "Hi there"},
		{protocol.ItemStarted, m2, rsn, ""},
		{protocol.ItemDelta, m2, "reasoning", "Check `a.go`."},
		{protocol.ItemCompleted, m2, rsn, "Check `a.go`."},
		{protocol.ItemStarted, m2 + ":answer", msg, ""},
		{protocol.ItemDelta, m2 + ":answer", "text", "Done."},
		{protocol.ItemCompleted, m2 + ":answer", msg, "Done."},
		{protocol.ItemStarted, m3, rsn, ""},
		{protocol.ItemDelta, m3, "reasoning", "No tag "},
		{protocol.ItemDelta, m3, "reasoning", "here."},
		{protocol.ItemCompleted, m3, msg, "No tag here."},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events:\n%+v\nwant:\n%+v", got, want)
	}
	if last := evs[len(evs)-1]; last.Type() != protocol.TurnCompleted || last.Turn().Answer == nil || *last.Turn().Answer != third {
		t.Fatalf("last event = %+v, want turn answer %q", last.Turn(), third)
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
	var items []string
	for _, e := range evs {
		if e.Type() == protocol.ItemCompleted {
			items = append(items, string(e.Item().Kind)+"="+e.Item().Text)
		}
	}
	if want := []string{"reasoning=Plan it.", "agent_message=The answer."}; !slices.Equal(items, want) {
		t.Fatalf("completed items = %q, want %q", items, want)
	}
	if last := evs[len(evs)-1]; last.Turn().Answer == nil || *last.Turn().Answer != "The answer." {
		t.Fatalf("turn answer = %v, want %q", last.Turn().Answer, "The answer.")
	}
}
