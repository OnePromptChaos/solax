package pi

import (
	"slices"
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/pkg/ir"
)

func TestGoldenToolAndText(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(ir.KindPi, "tool_and_text.jsonl"))
	agenttest.CheckTurns(t, evs)
	last := evs[len(evs)-1]
	if last.Type != ir.TurnCompleted || last.Turn.Status != ir.TurnOK {
		t.Fatalf("last event = %+v, want a completed turn", last)
	}
	var tool, text bool
	for _, e := range evs {
		if e.Type != ir.ItemCompleted {
			continue
		}
		switch e.Item.Kind {
		case ir.ItemToolCall:
			tool = e.Item.Tool.Class == ir.ToolShell && e.Item.Tool.Output != ""
		case ir.ItemAgentMessage:
			text = text || e.Item.Text == "hello"
		}
	}
	if !tool || !text {
		t.Fatalf("shell tool with output = %v, final text \"hello\" = %v", tool, text)
	}
}

func TestGoldenErrorRetry(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(ir.KindPi, "error_retry.jsonl"))
	agenttest.CheckTurns(t, evs)
	last := evs[len(evs)-1]
	if last.Type != ir.TurnCompleted || last.Turn.Status != ir.TurnFailed || last.Turn.Error.Message != "Connection error." {
		t.Fatalf("last event = %+v, want a failed turn", last.Turn)
	}
	var retries int
	for i, e := range evs {
		if e.Type == ir.TurnStarted && i != 0 {
			t.Fatal("a retry opened a second turn")
		}
		if e.Type == ir.NoticeEmitted && e.Notice.Code == "retry" {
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
	done := map[string]ir.Item{}
	for _, rec := range recs {
		evs, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatalf("Decode(%s): %v", rec, err)
		}
		for _, e := range evs {
			if e.Type == ir.ItemCompleted {
				done[e.Item.ID] = *e.Item
			}
		}
	}
	read, ok := done["r1"]
	if !ok || read.Tool.Output != "# Title" || read.Tool.ExitCode != nil {
		t.Errorf("read: completed=%t item=%+v; want output \"# Title\" and no exit code", ok, read.Tool)
	}
	bash, ok := done["b1"]
	if !ok || bash.Tool.ExitCode == nil || *bash.Tool.ExitCode != 1 || bash.Status != ir.StatusFailed {
		t.Errorf("bash: completed=%t item=%+v; want exit code 1, failed", ok, bash)
	}
}

type step struct {
	typ   ir.EventType
	turn  string
	item  string
	state string
}

func steps(evs []ir.Event) []step {
	out := make([]step, 0, len(evs))
	for _, e := range evs {
		s := step{typ: e.Type, turn: e.TurnID}
		switch {
		case e.Item != nil:
			s.item, s.state = e.Item.ID, string(e.Item.Status)
		case e.Type == ir.TurnStarted:
			s.state = string(e.Turn.Cause)
		case e.Type == ir.TurnCompleted:
			s.state = string(e.Turn.Status)
		}
		out = append(out, s)
	}
	return out
}

func decodeAll(t *testing.T, d *Decoder, recs ...string) []ir.Event {
	t.Helper()
	var evs []ir.Event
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
		{ir.TurnStarted, "turn-1", "", string(ir.CauseInput)},
		{ir.ItemStarted, "turn-1", "turn-1:compact-1", string(ir.StatusInProgress)},
		{ir.ItemCompleted, "turn-1", "turn-1:compact-1", string(ir.StatusCompleted)},
		{ir.ItemCompleted, "turn-1", "turn-1:m0:0", string(ir.StatusCompleted)},
		{ir.ItemCompleted, "turn-1", "turn-1:compact-2", string(ir.StatusFailed)},
		{ir.TurnCompleted, "turn-1", "", string(ir.TurnOK)},
		{ir.ItemStarted, "", "compact-3", string(ir.StatusInProgress)},
		{ir.ItemCompleted, "", "compact-3", string(ir.StatusInterrupted)},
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
		{ir.TurnStarted, "turn-1", "", string(ir.CauseInput)},
		{ir.ItemStarted, "turn-1", "turn-1:compact-1", string(ir.StatusInProgress)},
		{ir.ItemCompleted, "turn-1", "turn-1:compact-1", string(ir.StatusCompleted)},
		{ir.TurnCompleted, "turn-1", "", string(ir.TurnFailed)},
		{ir.TurnStarted, "turn-2", "", string(ir.CauseAuto)},
		{ir.TurnCompleted, "turn-2", "", string(ir.TurnOK)},
	}
	if got := steps(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	if e := evs[3]; e.Turn.Error == nil || e.Turn.Error.Message != "pi: prompt: boom" {
		t.Fatalf("refused turn = %+v, want the RPC error", e.Turn)
	}
}
