package session

import (
	"reflect"
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMachineTransitions(t *testing.T) {
	m := NewMachine()
	steps := []struct {
		typ protocol.EventType
		req string
		in  protocol.SessionState
		out protocol.SessionState
		ok  bool
	}{
		{protocol.SessionStarted, "", protocol.SessionStarting, protocol.SessionIdle, true},
		{protocol.SessionUpdated, "", protocol.SessionIdle, protocol.SessionIdle, true},
		{protocol.SessionReset, "", protocol.SessionIdle, protocol.SessionIdle, true},
		{protocol.CommandCompleted, "", protocol.SessionIdle, protocol.SessionIdle, true},
		{protocol.TurnStarted, "", protocol.SessionIdle, protocol.SessionBusy, true},
		{protocol.TurnStarted, "", protocol.SessionBusy, protocol.SessionBusy, false},
		{protocol.RequestOpened, "r1", protocol.SessionBusy, protocol.SessionWaiting, true},
		{protocol.TurnCompleted, "", protocol.SessionWaiting, protocol.SessionIdle, true},
		{protocol.TurnStarted, "", protocol.SessionIdle, protocol.SessionBusy, true},
		{protocol.TurnCompleted, "", protocol.SessionBusy, protocol.SessionIdle, true},
		{protocol.SessionExitedEvent, "", protocol.SessionIdle, protocol.SessionExited, true},
		{protocol.TurnStarted, "", protocol.SessionExited, protocol.SessionExited, false},
	}
	for i, s := range steps {
		if got := m.State(); got != s.in {
			t.Fatalf("step %d: state = %q, want %q", i, got, s.in)
		}
		e := protocol.Event{TurnID: "t1"}
		switch s.typ {
		case protocol.TurnStarted:
			e.Update = protocol.Running(protocol.CauseInput)
		case protocol.TurnCompleted:
			e.Update = protocol.Idle(protocol.Turn{Status: protocol.TurnOK})
		case protocol.RequestOpened, protocol.RequestResolved:
			e.Update = protocol.RequestState(s.typ, protocol.Request{ID: s.req})
		default:
			e.Update = protocol.Lifecycle(s.typ, protocol.SessionInfo{})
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
	for _, in := range []protocol.Input{
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a", "bat_1")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a", "bat_1")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("b", "bat_2")},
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
			_ = q.Push(protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("", string(rune('a'+i%26)))})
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
	for _, in := range []protocol.Input{
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a", "r1")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("b", "r2")},
		{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/new", "r3")},
		{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/compact", "r4")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("c", "r5")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt(" /compact keep tests", "r6")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("d", "r7")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("/ not a command", "r8")},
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
