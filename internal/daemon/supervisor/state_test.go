package supervisor

import (
	"reflect"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMachineTransitions(t *testing.T) {
	m := newStateMachine()
	started := protocol.Lifecycle{Kind: protocol.LifecycleStarted}.Update()
	running := protocol.Running(protocol.CauseInput)
	steps := []struct {
		name string
		u    acp.SessionUpdate
		in   protocol.SessionState
		out  protocol.SessionState
		ok   bool
	}{
		{"start", started, protocol.SessionStarting, protocol.SessionIdle, true},
		{"update", protocol.Lifecycle{Kind: protocol.LifecycleUpdated}.Update(), protocol.SessionIdle, protocol.SessionIdle, true},
		{"reset", protocol.Lifecycle{Kind: protocol.LifecycleReset}.Update(), protocol.SessionIdle, protocol.SessionIdle, true},
		{"start again", started, protocol.SessionIdle, protocol.SessionIdle, false},
		{"run", running, protocol.SessionIdle, protocol.SessionBusy, true},
		{"run twice", running, protocol.SessionBusy, protocol.SessionBusy, false},
		{"message", protocol.AgentMessage("m1", "hi"), protocol.SessionBusy, protocol.SessionBusy, true},
		{"end", protocol.EndTurn("hi", nil), protocol.SessionBusy, protocol.SessionIdle, true},
		{"end twice", protocol.Cancelled(nil), protocol.SessionIdle, protocol.SessionIdle, false},
		{"exit", protocol.Lifecycle{Kind: protocol.LifecycleExited}.Update(), protocol.SessionIdle, protocol.SessionExited, true},
		{"run after exit", running, protocol.SessionExited, protocol.SessionExited, false},
	}
	for _, s := range steps {
		if got := m.State(); got != s.in {
			t.Fatalf("%s: state = %q, want %q", s.name, got, s.in)
		}
		got, err := m.Apply(protocol.NewEvent("t1", s.u))
		if s.ok && err != nil {
			t.Fatalf("%s: unexpected error %v", s.name, err)
		}
		if !s.ok && err == nil {
			t.Fatalf("%s: want an error", s.name)
		}
		if err == nil && got != s.out {
			t.Fatalf("%s: state = %q, want %q", s.name, got, s.out)
		}
	}
}

func TestQueueDedup(t *testing.T) {
	q := newInputQueue()
	for _, in := range []protocol.Input{
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a", "bat_1")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a", "bat_1")},
		{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("b", "bat_2")},
	} {
		q.Push(in)
	}
	if !q.Seen("bat_1") || q.Seen("bat_x") {
		t.Fatal("Seen is wrong")
	}
	for _, want := range []string{"a", "b"} {
		if in, ok := q.Next(); !ok || in.Text() != want {
			t.Fatalf("next = %+v, %t, want %s", in, ok, want)
		}
	}
	if extra, ok := q.Next(); ok {
		t.Fatalf("unexpected input = %+v", extra)
	}
}

func TestQueueConcurrent(t *testing.T) {
	q := newInputQueue()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 100 {
			q.Push(protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("", string(rune('a'+i%26)))})
			q.Next()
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
	q := newInputQueue()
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
		q.Push(in)
	}
	var got []string
	for in, ok := q.Next(); ok; in, ok = q.Next() {
		got = append(got, in.Ref())
	}
	want := []string{"r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("message IDs = %v, want %v", got, want)
	}
}
