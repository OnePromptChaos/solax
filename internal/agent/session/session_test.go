package session

import (
	"reflect"
	"testing"

	"github.com/austiecodes/solax/pkg/ir"
)

func TestMachineTransitions(t *testing.T) {
	m := NewMachine()
	steps := []struct {
		typ ir.EventType
		req string
		in  ir.SessionState
		out ir.SessionState
		ok  bool
	}{
		{ir.SessionStarted, "", ir.SessionStarting, ir.SessionIdle, true},
		{ir.SessionUpdated, "", ir.SessionIdle, ir.SessionIdle, true},
		{ir.SessionReset, "", ir.SessionIdle, ir.SessionIdle, true},
		{ir.CommandCompleted, "", ir.SessionIdle, ir.SessionIdle, true},
		{ir.TurnStarted, "", ir.SessionIdle, ir.SessionBusy, true},
		{ir.TurnStarted, "", ir.SessionBusy, ir.SessionBusy, false},
		{ir.RequestOpened, "r1", ir.SessionBusy, ir.SessionWaiting, true},
		{ir.TurnCompleted, "", ir.SessionWaiting, ir.SessionIdle, true},
		{ir.TurnStarted, "", ir.SessionIdle, ir.SessionBusy, true},
		{ir.TurnCompleted, "", ir.SessionBusy, ir.SessionIdle, true},
		{ir.SessionExitedEvent, "", ir.SessionIdle, ir.SessionExited, true},
		{ir.TurnStarted, "", ir.SessionExited, ir.SessionExited, false},
	}
	for i, s := range steps {
		if got := m.State(); got != s.in {
			t.Fatalf("step %d: state = %q, want %q", i, got, s.in)
		}
		e := ir.Event{TurnID: "t1"}
		switch s.typ {
		case ir.TurnStarted:
			e.Update = ir.Running(ir.CauseInput)
		case ir.TurnCompleted:
			e.Update = ir.Idle(ir.Turn{Status: ir.TurnOK})
		case ir.RequestOpened, ir.RequestResolved:
			e.Update = ir.RequestState(s.typ, ir.Request{ID: s.req})
		default:
			e.Update = ir.Lifecycle(s.typ, ir.SessionInfo{})
		}
		got, err := m.Apply(e)
		if s.ok && err != nil {
			t.Fatalf("step %d (%s): unexpected error %v", i, s.typ, err)
		}
		if !s.ok && err == nil {
			t.Fatalf("step %d (%s): want an error", i, s.typ)
		}
		if err == nil && got != s.out {
			t.Fatalf("step %d (%s): state = %q, want %q", i, s.typ, got, s.out)
		}
	}
}

func TestQueueDedup(t *testing.T) {
	q := NewQueue()
	for _, in := range []ir.Input{
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("a", "bat_1")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("a", "bat_1")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("b", "bat_2")},
	} {
		if err := q.Push(in); err != nil {
			t.Fatal(err)
		}
	}
	if !q.Seen("bat_1") || q.Seen("bat_x") {
		t.Fatal("Seen is wrong")
	}
	out := q.Next()
	if len(out) != 2 || out[0].Text() != "a" || out[1].Text() != "b" {
		t.Fatalf("Next = %+v, want [a b]", out)
	}
	if out := q.Next(); out != nil {
		t.Fatalf("second Next = %+v, want nil", out)
	}
}

func TestQueueConcurrent(t *testing.T) {
	q := NewQueue()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 100 {
			_ = q.Push(ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("", string(rune('a'+i%26)))})
			_ = q.Next()
		}
	}()
	for range 100 {
		_ = q.Seen("bat_1")
	}
	<-done
	if q.Len() != 0 {
		t.Fatalf("%d inputs left after the last Next", q.Len())
	}
	if !q.Seen("z") || q.Seen("bat_1") {
		t.Fatalf("seen map is inconsistent: z=%t bat_1=%t", q.Seen("z"), q.Seen("bat_1"))
	}
}

func TestQueueNextBoundaries(t *testing.T) {
	q := NewQueue()
	for _, in := range []ir.Input{
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("a", "r1")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("b", "r2")},
		{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/new", "r3")},
		{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/compact", "r4")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("c", "r5")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt(" /compact keep tests", "r6")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("d", "r7")},
		{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("/ not a command", "r8")},
	} {
		_ = q.Push(in)
	}
	var got [][]string
	for out := q.Next(); out != nil; out = q.Next() {
		var refs []string
		for _, in := range out {
			refs = append(refs, in.Ref())
		}
		got = append(got, refs)
	}
	want := [][]string{{"r1", "r2"}, {"r3"}, {"r4"}, {"r5"}, {"r6"}, {"r7", "r8"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("batches = %v, want %v", got, want)
	}
}
