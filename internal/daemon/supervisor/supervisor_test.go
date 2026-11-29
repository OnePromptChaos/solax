package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

type sink struct {
	mu  sync.Mutex
	evs []ir.Event
}

func (s *sink) Send(_ context.Context, env protocol.Envelope) error {
	if env.Type != protocol.TypeSessionEvent {
		return nil
	}
	var se protocol.SessionEvent
	_ = json.Unmarshal(env.Payload, &se)
	s.mu.Lock()
	s.evs = append(s.evs, se.Event)
	s.mu.Unlock()
	return nil
}

func (s *sink) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.evs {
		if e.Type == ir.ItemCompleted && e.Item.Kind == ir.ItemAgentMessage {
			out = append(out, e.Item.Text)
		}
	}
	return out
}

func cmd(typ protocol.MessageType, v any) protocol.Envelope {
	b, _ := json.Marshal(v)
	return protocol.Envelope{Type: typ, Payload: b}
}

func wait(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
	}
}

func TestDeliverModes(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: ir.KindClaude, TurnDelay: 100 * time.Millisecond,
		Reply: func(_ agent.SessionSpec, text string) string { return "re: " + text }}
	sk := &sink{}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, MaxSlots: 1, Send: sk.Send})

	ens := protocol.SessionEnsure{SessionID: "ses_1", Agent: "a", Runtime: ir.KindClaude, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}}
	if ack := s.Handle(ctx, cmd(protocol.TypeSessionEnsure, ens)); !ack.OK {
		t.Fatal(ack.Error)
	}
	if ack := s.Handle(ctx, cmd(protocol.TypeSessionEnsure, ens)); !ack.OK {
		t.Fatal(ack.Error)
	}
	wait(t, func() bool { return s.States()["ses_1"] == ir.SessionIdle })

	deliver := func(ref, text string) protocol.Ack {
		return s.Handle(ctx, cmd(protocol.TypeSessionDeliver, protocol.SessionDeliver{
			SessionID: "ses_1", Input: ir.Input{Mode: ir.ModeFollowUp, Text: text, Ref: ref}}))
	}
	if ack := deliver("in_1", "one"); !ack.OK {
		t.Fatal(ack.Error)
	}
	for _, in := range [][2]string{{"in_2", "two"}, {"in_3", "three"}, {"in_2", "two"}} {
		if ack := deliver(in[0], in[1]); !ack.OK {
			t.Fatal(ack.Error)
		}
	}
	wait(t, func() bool { return len(sk.messages()) == 2 })
	got := sk.messages()
	if got[0] != "re: one" || !strings.Contains(got[1], "two") || !strings.Contains(got[1], "three") || strings.Count(got[1], "two") != 1 {
		t.Fatalf("agent messages = %q", got)
	}
	if ack := deliver("in_1", "one"); !ack.OK {
		t.Fatal(ack.Error)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(sk.messages()); n != 2 {
		t.Fatalf("redelivery ran another turn: %d messages", n)
	}

	ack := s.Handle(ctx, cmd(protocol.TypeSessionDeliver, protocol.SessionDeliver{SessionID: "ses_9"}))
	if ack.OK || !strings.Contains(ack.Error, ErrUnknownSession.Error()) {
		t.Fatalf("unknown session ack = %+v", ack)
	}
	if err := s.Shutdown(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestEvictIdle(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: ir.KindClaude, TurnDelay: time.Second}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, MaxSlots: 2, Send: (&sink{}).Send})
	ensure := func(id string, role protocol.SessionRole) protocol.Ack {
		return s.Handle(ctx, cmd(protocol.TypeSessionEnsure, protocol.SessionEnsure{SessionID: id, Role: role, Runtime: ir.KindClaude}))
	}
	if !ensure("super", protocol.RoleSuper).OK || !ensure("w1", protocol.RoleWorker).OK {
		t.Fatal("start failed")
	}
	wait(t, func() bool { return s.States()["w1"] == ir.SessionIdle && s.States()["super"] == ir.SessionIdle })
	if ack := ensure("w2", protocol.RoleWorker); !ack.OK {
		t.Fatalf("w2: %s", ack.Error)
	}
	st := s.States()
	if _, ok := st["w1"]; ok {
		t.Fatalf("idle worker w1 was not evicted: %v", st)
	}
	if _, ok := st["super"]; !ok {
		t.Fatal("the Super Agent session was evicted")
	}
	_ = s.Handle(ctx, cmd(protocol.TypeSessionDeliver, protocol.SessionDeliver{SessionID: "w2", Input: ir.Input{Mode: ir.ModeFollowUp, Text: "x"}}))
	if ack := ensure("w3", protocol.RoleWorker); ack.OK {
		t.Fatal("w3 started although no session was idle")
	}
}

func TestEventSeqContinues(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: ir.KindClaude, Reply: func(_ agent.SessionSpec, text string) string { return "re: " + text }}
	ctx := context.Background()
	run := func(s *Supervisor, sk *sink, lastSeq uint64, text string) {
		t.Helper()
		ens := protocol.SessionEnsure{SessionID: "ses_1", Agent: "a", Runtime: ir.KindClaude, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}, LastSeq: lastSeq}
		if ack := s.Handle(ctx, cmd(protocol.TypeSessionEnsure, ens)); !ack.OK {
			t.Fatal(ack.Error)
		}
		n := len(sk.messages())
		if ack := s.Handle(ctx, cmd(protocol.TypeSessionDeliver, protocol.SessionDeliver{
			SessionID: "ses_1", Input: ir.Input{Mode: ir.ModeFollowUp, Text: text, Ref: text}})); !ack.OK {
			t.Fatal(ack.Error)
		}
		wait(t, func() bool { return len(sk.messages()) > n })
	}
	seqs := func(sk *sink) []uint64 {
		sk.mu.Lock()
		defer sk.mu.Unlock()
		var out []uint64
		for _, e := range sk.evs {
			out = append(out, e.Seq)
		}
		return out
	}
	increasing := func(got []uint64, after uint64) {
		t.Helper()
		for _, s := range got {
			if s <= after {
				t.Fatalf("seqs %v: %d is not after %d", got, s, after)
			}
			after = s
		}
	}

	sk := &sink{}
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, MaxSlots: 1, Send: sk.Send})
	run(s, sk, 50, "one")
	first := seqs(sk)
	increasing(first, 50)

	if err := s.Shutdown(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	wait(t, func() bool { return len(s.States()) == 0 })
	run(s, sk, 50, "two")
	increasing(seqs(sk), 50)
}

func TestSystemPrompt(t *testing.T) {
	for _, tc := range []struct{ role, instr, want string }{
		{"# Role: Solax agent\n\nDo the task.\n", "  Review Go code.\n", "# Role: Solax agent\n\nDo the task.\n\n# Instructions\n\nReview Go code."},
		{"# Role\n", "", "# Role"},
		{"", "Review Go code.", "Review Go code."},
		{"", "", ""},
	} {
		if got := systemPrompt(tc.role, tc.instr); got != tc.want {
			t.Errorf("systemPrompt(%q, %q) = %q, want %q", tc.role, tc.instr, got, tc.want)
		}
	}
}

func TestPluginOnlyForSuper(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: ir.KindClaude}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, MaxSlots: 2, Send: (&sink{}).Send,
		Plugin: func(k ir.Kind) string { return "/assets/plugins/" + string(k) }})
	for _, e := range []protocol.SessionEnsure{
		{SessionID: "ses_s", Agent: "router", Runtime: ir.KindClaude, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}, Role: protocol.RoleSuper},
		{SessionID: "ses_w", Agent: "coder", Runtime: ir.KindClaude, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}, Role: protocol.RoleWorker},
	} {
		if ack := s.Handle(ctx, cmd(protocol.TypeSessionEnsure, e)); !ack.OK {
			t.Fatal(ack.Error)
		}
	}
	got := map[string]string{}
	for _, spec := range fake.Starts() {
		got[spec.SessionID] = spec.Plugin
	}
	if got["ses_s"] != "/assets/plugins/claude" || got["ses_w"] != "" {
		t.Fatalf("plugins = %v", got)
	}
	_ = s.Shutdown(ctx)
}
