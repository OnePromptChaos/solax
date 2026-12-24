package supervisor

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/agent/runtime/claude"
	"github.com/austiecodes/solax/internal/assets"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type sink struct {
	mu  sync.Mutex
	evs []protocol.Event
}

func (s *sink) Send(_ context.Context, e protocol.Event) error {
	s.mu.Lock()
	s.evs = append(s.evs, e)
	s.mu.Unlock()
	return nil
}

func (s *sink) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.evs {
		if u, ok := e.Update.(acp.SessionUpdateAgentMessage); ok && !u.Content.IsZero() {
			out = append(out, agenttest.Text(e.Update))
		}
	}
	return out
}

func testInput(sessionID string, mode protocol.InputMode, text, ref string) protocol.Input {
	in := protocol.Input{Mode: mode, PromptRequest: protocol.Prompt(text, ref)}
	in.SessionID = acp.SessionID(sessionID)
	return in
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
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, TurnDelay: 100 * time.Millisecond,
		Reply: func(_ agent.SessionSpec, text string) string { return "re: " + text }}
	sk := &sink{}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, Send: sk.Send})

	ens := protocol.SessionStart{SessionID: "ses_1", Bot: "a", Runtime: protocol.KindClaude, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}}
	if err := s.ensure(ctx, ens); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure(ctx, ens); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return s.States()["ses_1"] == protocol.SessionIdle })

	deliver := func(ref, text string) error {
		return s.deliver(ctx, testInput("ses_1", protocol.ModeFollowUp, text, ref))
	}
	if err := deliver("in_1", "one"); err != nil {
		t.Fatal(err)
	}
	for _, in := range [][2]string{{"in_2", "two"}, {"in_3", "three"}, {"in_2", "two"}} {
		if err := deliver(in[0], in[1]); err != nil {
			t.Fatal(err)
		}
	}
	wait(t, func() bool { return len(sk.messages()) == 3 })
	got := sk.messages()
	if !slices.Equal(got, []string{"re: one", "re: two", "re: three"}) {
		t.Fatalf("agent messages = %q", got)
	}
	if err := deliver("in_1", "one"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(sk.messages()); n != 3 {
		t.Fatalf("redelivery ran another turn: %d messages", n)
	}

	err := s.deliver(ctx, testInput("ses_9", protocol.ModeFollowUp, "x", ""))
	if !errors.Is(err, ErrUnknownSession) {
		t.Fatalf("unknown session err = %+v", err)
	}
	if err := s.Shutdown(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestEvictIdle(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, TurnDelay: time.Second}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, Send: (&sink{}).Send})
	t.Cleanup(func() { _ = s.Shutdown(ctx) })
	ensure := func(id, bot string, role protocol.SessionRole, maxConc int) error {
		return s.ensure(ctx, protocol.SessionStart{
			SessionID: id, Bot: bot, Role: role, Runtime: protocol.KindClaude, MaxConcurrent: maxConc,
		})
	}
	if ensure("super", "router", protocol.RoleInteractive, 1) != nil || ensure("w1", "coder", protocol.RoleWorker, 1) != nil || ensure("r1", "reviewer", protocol.RoleWorker, 1) != nil {
		t.Fatal("start failed")
	}
	wait(t, func() bool {
		st := s.States()
		return st["w1"] == protocol.SessionIdle && st["r1"] == protocol.SessionIdle && st["super"] == protocol.SessionIdle
	})
	if err := ensure("w2", "coder", protocol.RoleWorker, 1); err != nil {
		t.Fatalf("w2: %s", err)
	}
	st := s.States()
	if _, ok := st["w1"]; ok {
		t.Fatalf("idle worker w1 was not evicted: %v", st)
	}
	if _, ok := st["r1"]; !ok {
		t.Fatalf("other bot r1 was evicted: %v", st)
	}
	if _, ok := st["super"]; !ok {
		t.Fatal("another bot session was evicted")
	}
	_ = s.deliver(ctx, testInput("w2", protocol.ModeFollowUp, "x", ""))
	err := ensure("w3", "coder", protocol.RoleWorker, 1)
	if !errors.Is(err, ErrAgentBusy) {
		t.Fatalf("w3 err = %+v, want ErrAgentBusy", err)
	}
	if err := ensure("r2", "reviewer", protocol.RoleWorker, 1); err != nil {
		t.Fatalf("other bot r2 blocked by busy coder: %s", err)
	}
}

func TestEvictMultipleIdleOnLimitDrop(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, Send: (&sink{}).Send})
	t.Cleanup(func() { _ = s.Shutdown(ctx) })
	ensure := func(id string, maxConc int) error {
		return s.ensure(ctx, protocol.SessionStart{
			SessionID: id, Bot: "coder", Role: protocol.RoleWorker, Runtime: protocol.KindClaude, MaxConcurrent: maxConc,
		})
	}
	for _, id := range []string{"w1", "w2", "w3"} {
		if err := ensure(id, 3); err != nil {
			t.Fatalf("%s: %s", id, err)
		}
	}
	wait(t, func() bool {
		st := s.States()
		return st["w1"] == protocol.SessionIdle && st["w2"] == protocol.SessionIdle && st["w3"] == protocol.SessionIdle
	})
	if err := ensure("w4", 1); err != nil {
		t.Fatalf("w4 after limit drop to 1: %s", err)
	}
	st := s.States()
	if len(st) != 1 || st["w4"] == "" {
		t.Fatalf("states = %v, want only w4", st)
	}
}

func TestEventSeqContinues(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, Reply: func(_ agent.SessionSpec, text string) string { return "re: " + text }}
	ctx := context.Background()
	run := func(s *Supervisor, sk *sink, lastSeq uint64, text string) {
		t.Helper()
		ens := protocol.SessionStart{SessionID: "ses_1", Bot: "a", Runtime: protocol.KindClaude, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}, LastSeq: lastSeq}
		if err := s.ensure(ctx, ens); err != nil {
			t.Fatal(err)
		}
		n := len(sk.messages())
		if err := s.deliver(ctx, testInput("ses_1", protocol.ModeFollowUp, text, text)); err != nil {
			t.Fatal(err)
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
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, Send: sk.Send})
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

type claudeFork struct {
	*claude.Runtime
	fake *agenttest.FakeRuntime
}

func (d claudeFork) Start(ctx context.Context, spec agent.SessionSpec) (agent.Session, error) {
	return d.fake.Start(ctx, spec)
}

func TestSessionPlugins(t *testing.T) {
	dir := t.TempDir()
	if err := assets.Release(dir); err != nil {
		t.Fatal(err)
	}
	for _, kind := range append(slices.Clone(protocol.BuiltinKinds), "mycc") {
		t.Run(string(kind), func(t *testing.T) {
			fake := &agenttest.FakeRuntime{KindV: kind}
			var driver agent.Runtime = fake
			bundle := kind
			if kind == "mycc" {
				driver = claudeFork{claude.New(claude.Config{Kind: kind, InlinePrompt: true}), fake}
				bundle = protocol.KindClaude
			}
			s := New(t.Context(), Config{
				Runtimes: []agent.Runtime{driver}, Send: (&sink{}).Send,
				Plugin: func(k protocol.Kind) string { return assets.Plugin(dir, k) },
				Prompt: func(role protocol.SessionRole) (string, error) { return assets.Prompt(dir, role) },
			})
			defer s.Shutdown(t.Context())
			for i, role := range []protocol.SessionRole{protocol.RoleWorker, protocol.RoleInteractive} {
				e := protocol.SessionStart{
					SessionID: "ses_" + string(role), Bot: "coder", Runtime: kind, Role: role, MaxConcurrent: 3,
					Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"},
				}
				if err := s.ensure(t.Context(), e); err != nil {
					t.Fatal(err)
				}
				spec := fake.Starts()[i]
				if spec.Plugin == "" || spec.Plugin != assets.Plugin(dir, bundle) {
					t.Errorf("%s plugin = %q, want bundle %s", role, spec.Plugin, bundle)
				}
				want, err := assets.Prompt(dir, role)
				if err != nil || spec.Instructions != strings.TrimSpace(want) {
					t.Errorf("unexpected prompt for %s, err = %v", role, err)
				}
			}
		})
	}
}

func TestQueuedCommandNotMergedAndFlushesNext(t *testing.T) {
	fake := &agenttest.FakeRuntime{
		KindV:     protocol.KindPi,
		TurnDelay: 80 * time.Millisecond,
		Reply:     func(_ agent.SessionSpec, text string) string { return "re: " + text },
	}
	sk := &sink{}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, Send: sk.Send})
	ens := protocol.SessionStart{SessionID: "ses_1", Bot: "a", Runtime: protocol.KindPi, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}}
	if err := s.ensure(ctx, ens); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return s.States()["ses_1"] == protocol.SessionIdle })

	send := func(mode protocol.InputMode, ref, text string) {
		t.Helper()
		if err := s.deliver(ctx, testInput("ses_1", mode, text, ref)); err != nil {
			t.Fatal(err)
		}
	}
	send(protocol.ModeFollowUp, "in_1", "first")
	send(protocol.ModeCommand, "in_2", "/new")
	send(protocol.ModeFollowUp, "in_3", "second")

	wait(t, func() bool { return len(sk.messages()) == 2 })
	got := sk.messages()
	if got[0] != "re: first" || got[1] != "re: second" {
		t.Fatalf("messages = %q, want [re: first, re: second]", got)
	}
	sk.mu.Lock()
	var sawReset bool
	for _, e := range sk.evs {
		if protocol.LifecycleKind(e.Update.Tag()) == protocol.LifecycleReset {
			sawReset = true
		}
	}
	sk.mu.Unlock()
	if !sawReset {
		t.Fatal("missing session_reset event")
	}
	_ = s.Shutdown(ctx)
}

func startFake(t *testing.T, fake *agenttest.FakeRuntime, role protocol.SessionRole) (*Supervisor, *sink, func(protocol.InputMode, string, string) error) {
	t.Helper()
	return startFakeWith(t, fake, role, Config{})
}

func startFakeWith(t *testing.T, fake *agenttest.FakeRuntime, role protocol.SessionRole, cfg Config) (*Supervisor, *sink, func(protocol.InputMode, string, string) error) {
	t.Helper()
	sk := &sink{}
	ctx := context.Background()
	cfg.Runtimes, cfg.Send = []agent.Runtime{fake}, sk.Send
	s := New(ctx, cfg)
	t.Cleanup(func() { _ = s.Shutdown(ctx) })
	ens := protocol.SessionStart{SessionID: "ses_1", Bot: "a", Role: role, Runtime: fake.KindV, Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/x"}}
	if err := s.ensure(ctx, ens); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return s.States()["ses_1"] == protocol.SessionIdle })
	deliver := func(mode protocol.InputMode, ref, text string) error {
		return s.deliver(ctx, testInput("ses_1", mode, text, ref))
	}
	return s, sk, deliver
}

func mustDeliver(t *testing.T, deliver func(protocol.InputMode, string, string) error, mode protocol.InputMode, ref, text string) {
	t.Helper()
	if err := deliver(mode, ref, text); err != nil {
		t.Fatalf("deliver %s %q: %s", mode, text, err)
	}
}

func waitSent(t *testing.T, fake *agenttest.FakeRuntime, want ...string) {
	t.Helper()
	wait(t, func() bool { return len(fake.Sent()) >= len(want) })
	time.Sleep(50 * time.Millisecond)
	if got := fake.Sent(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sent = %q, want %q", got, want)
	}
}

func TestQueuedCommandKeepsItsPlace(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, FollowUp: true, TurnDelay: 100 * time.Millisecond}
	_, _, deliver := startFake(t, fake, protocol.RoleInteractive)
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_1", "p1")
	mustDeliver(t, deliver, protocol.ModeCommand, "in_2", "/clear")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_3", "after clear")
	waitSent(t, fake, "prompt:p1", "command:/clear", "prompt:after clear")
}

func TestRunningCommandHoldsInput(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi, FollowUp: true, Steer: true, TurnDelay: 100 * time.Millisecond}
	_, _, deliver := startFake(t, fake, protocol.RoleWorker)
	mustDeliver(t, deliver, protocol.ModeCommand, "in_1", "/compact")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "during compact")
	mustDeliver(t, deliver, protocol.ModeSteer, "in_3", "steer it")
	waitSent(t, fake, "command:/compact", "prompt:during compact", "prompt:steer it")
}

func TestHandledCommandDoesNotEndPromptWait(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi, FollowUp: true, StartDelay: 300 * time.Millisecond, TurnDelay: 50 * time.Millisecond}
	_, _, deliver := startFake(t, fake, protocol.RoleInteractive)
	mustDeliver(t, deliver, protocol.ModeCommand, "in_1", "/new")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "p1")
	time.Sleep(100 * time.Millisecond)
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_3", "p2")
	waitSent(t, fake, "command:/new", "prompt:p1", "follow_up:p2")
}

func TestFlushContinuesAfterFailure(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindCodex, TurnDelay: 100 * time.Millisecond,
		Reject: func(in protocol.Input) error {
			if in.Text() == "bad" {
				return errors.New("rejected by runtime")
			}
			return nil
		}}
	_, sk, deliver := startFake(t, fake, protocol.RoleInteractive)
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_1", "p1")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "bad")
	mustDeliver(t, deliver, protocol.ModeCommand, "in_3", "/new")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_4", "good")
	waitSent(t, fake, "prompt:p1", "command:/new", "prompt:good")
	sk.mu.Lock()
	defer sk.mu.Unlock()
	var notices []acp.SessionUpdateNotice
	for _, e := range sk.evs {
		if n, ok := e.Update.(acp.SessionUpdateNotice); ok && protocol.NoticeCode(n) == protocol.NoticeInputDropped {
			notices = append(notices, n)
			if e.SessionID != "ses_1" || e.At.IsZero() || e.Seq == 0 {
				t.Fatalf("drop notice event = %+v", e)
			}
		}
	}
	if len(notices) != 1 || notices[0].Severity != acp.NoticeSeverityError || !strings.Contains(notices[0].Title, `"bad"`) || !strings.Contains(notices[0].Title, "rejected by runtime") {
		t.Fatalf("drop notices = %+v", notices)
	}
}

func TestStaleTurnEventsKeepWaiting(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi, RefuseTurn: true, StartDelay: 50 * time.Millisecond, TurnDelay: 100 * time.Millisecond,
		Reject: func(in protocol.Input) error {
			if in.Text() == "/bad" {
				return errors.New("refused after compaction")
			}
			return nil
		}}
	_, sk, deliver := startFake(t, fake, protocol.RoleWorker)
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_1", "p1")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "/bad")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_3", "p2")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_4", "/later")
	waitSent(t, fake, "prompt:p1", "prompt:p2", "prompt:/later")
	wait(t, func() bool { return len(sk.messages()) == 3 })
	sk.mu.Lock()
	defer sk.mu.Unlock()
	var dropped []string
	for _, e := range sk.evs {
		if n, ok := e.Update.(acp.SessionUpdateNotice); ok && protocol.NoticeCode(n) == protocol.NoticeInputDropped {
			dropped = append(dropped, n.Title)
		}
	}
	if len(dropped) != 1 || !strings.Contains(dropped[0], `"/bad"`) {
		t.Fatalf("dropped = %q, want only /bad", dropped)
	}
}

func TestKnownSlashTextRunsAsCommand(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi, FollowUp: true, TurnDelay: 100 * time.Millisecond, Commands: []command.Command{{Name: "compact"}}}
	_, _, deliver := startFake(t, fake, protocol.RoleWorker)
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_1", "p1")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "/compact keep tests")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_3", "/unknown thing")
	waitSent(t, fake, "prompt:p1", "command:/compact keep tests", "prompt:/unknown thing")
}

func TestSuperOnlyCommands(t *testing.T) {
	cmds := []command.Command{{Name: "new", Scope: command.ScopeSuper}, {Name: "compact"}}
	for _, role := range []protocol.SessionRole{protocol.RoleWorker, protocol.RoleInteractive} {
		t.Run(string(role), func(t *testing.T) {
			fake := &agenttest.FakeRuntime{KindV: protocol.KindCodex, Commands: cmds}
			_, _, deliver := startFake(t, fake, role)
			wait(t, func() bool { return len(fake.Starts()) == 1 })
			time.Sleep(50 * time.Millisecond)
			err := deliver(protocol.ModeCommand, "in_1", "/new")
			text := deliver(protocol.ModeFollowUp, "in_2", "/new please")
			if !errors.Is(err, errs.ErrForbidden) || !errors.Is(text, errs.ErrForbidden) {
				t.Fatalf("worker results = %+v, %+v; want forbidden", err, text)
			}
			if sent := fake.Sent(); len(sent) != 0 {
				t.Fatalf("worker sent %q", sent)
			}
		})
	}
}

func (s *sink) count(match func(protocol.Event) bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.evs {
		if match(e) {
			n++
		}
	}
	return n
}

func TestSilentCommandStopsWaiting(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, FollowUp: true, TurnDelay: 20 * time.Millisecond,
		Silent: func(in protocol.Input) bool { return in.Text() == "/mute" }}
	_, sk, deliver := startFakeWith(t, fake, protocol.RoleInteractive, Config{AwaitLimit: 200 * time.Millisecond})
	mustDeliver(t, deliver, protocol.ModeCommand, "in_1", "/mute")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "after")
	time.Sleep(100 * time.Millisecond)
	if got := fake.Sent(); !reflect.DeepEqual(got, []string{"command:/mute"}) {
		t.Fatalf("sent before the limit = %q, want only the command", got)
	}
	waitSent(t, fake, "command:/mute", "prompt:after")
	if n := sk.count(agenttest.Noticed("no_reply")); n != 1 {
		t.Fatalf("no_reply notices = %d, want 1", n)
	}
	wait(t, func() bool { return sk.count(agenttest.TurnEnded) == 1 })
}

func TestActiveTurnKeepsWaiting(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindCodex, TurnDelay: 300 * time.Millisecond,
		Reply: func(_ agent.SessionSpec, text string) string { return "re: " + text }}
	_, sk, deliver := startFakeWith(t, fake, protocol.RoleInteractive, Config{AwaitLimit: 100 * time.Millisecond})
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_1", "slow")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "next")
	waitSent(t, fake, "prompt:slow", "prompt:next")
	if n := sk.count(agenttest.Noticed("no_reply")); n != 0 {
		t.Fatalf("no_reply notices = %d, want none while a turn runs", n)
	}
}

func TestQueuedInputWaitsForCommandTurn(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi, FollowUp: true, TurnDelay: 100 * time.Millisecond}
	_, sk, deliver := startFake(t, fake, protocol.RoleWorker)
	mustDeliver(t, deliver, protocol.ModeCommand, "in_1", "/compact")
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_2", "now add tests")
	waitSent(t, fake, "command:/compact", "prompt:now add tests")
	wait(t, func() bool { return sk.count(agenttest.TurnEnded) == 2 })
	sk.mu.Lock()
	defer sk.mu.Unlock()
	agenttest.CheckTurns(t, sk.evs)
	var ends []string
	for _, e := range sk.evs {
		if agenttest.TurnEnded(e) {
			ends = append(ends, e.TurnID)
		}
	}
	if ends[0] != "in_1" {
		t.Fatalf("turns ended in the order %q, want the /compact turn in_1 first", ends)
	}
}

func TestQueuedPromptsKeepTheirMessageIDs(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi, TurnDelay: 50 * time.Millisecond}
	_, sk, deliver := startFake(t, fake, protocol.RoleWorker)
	for _, id := range []string{"first", "second", "third", "second"} {
		mustDeliver(t, deliver, protocol.ModeFollowUp, id, id)
	}
	wait(t, func() bool { return len(sk.messages()) == 3 })
	sk.mu.Lock()
	defer sk.mu.Unlock()
	var ids []acp.MessageID
	for _, e := range sk.evs {
		if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok {
			ids = append(ids, u.MessageID)
		}
	}
	if !slices.Equal(ids, []acp.MessageID{"first", "second", "third"}) {
		t.Fatalf("user message IDs = %v", ids)
	}
}

func TestBlockedSendDoesNotStopOtherSessions(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	fake := &agenttest.FakeRuntime{KindV: protocol.KindCodex, TurnDelay: 20 * time.Millisecond,
		Reply: func(_ agent.SessionSpec, text string) string { return "re: " + text },
		Reject: func(in protocol.Input) error {
			if in.Text() == "block" {
				<-release
			}
			return nil
		}}
	sk := &sink{}
	ctx := context.Background()
	s := New(ctx, Config{Runtimes: []agent.Runtime{fake}, Send: sk.Send})
	t.Cleanup(func() { _ = s.Shutdown(ctx) })
	t.Cleanup(unblock)
	ensure := func(id, bot string, role protocol.SessionRole) error {
		return s.ensure(ctx, protocol.SessionStart{SessionID: id, Bot: bot, Role: role, Runtime: protocol.KindCodex})
	}
	deliver := func(id, ref, text string) error {
		return s.deliver(ctx, testInput(id, protocol.ModeFollowUp, text, ref))
	}
	if ensure("super", "router", protocol.RoleInteractive) != nil || ensure("w1", "coder", protocol.RoleWorker) != nil {
		t.Fatal("start failed")
	}
	wait(t, func() bool {
		st := s.States()
		return st["super"] == protocol.SessionIdle && st["w1"] == protocol.SessionIdle
	})
	go deliver("w1", "in_1", "block")
	time.Sleep(50 * time.Millisecond)
	go ensure("w2", "coder", protocol.RoleWorker)
	time.Sleep(50 * time.Millisecond)
	results := make(chan error, 1)
	go func() { results <- deliver("super", "in_2", "hello") }()
	select {
	case err := <-results:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("delivery to the Super session stopped while a worker send was blocked")
	}
	wait(t, func() bool { return slices.Contains(sk.messages(), "re: hello") })
}

func TestSteerConflictFallsBackToFollowUp(t *testing.T) {
	fake := &agenttest.FakeRuntime{
		KindV:     protocol.KindCodex,
		Steer:     true,
		TurnDelay: 80 * time.Millisecond,
		Reply:     func(_ agent.SessionSpec, text string) string { return "re: " + text },
		Reject: func(in protocol.Input) error {
			if in.Mode == protocol.ModeSteer {
				return errs.ErrConflict
			}
			return nil
		},
	}
	_, sk, deliver := startFake(t, fake, protocol.RoleWorker)
	mustDeliver(t, deliver, protocol.ModeFollowUp, "in_1", "first")
	wait(t, func() bool { return len(fake.Sent()) == 1 })
	time.Sleep(15 * time.Millisecond)
	mustDeliver(t, deliver, protocol.ModeSteer, "in_2", "late steer")
	wait(t, func() bool { return len(sk.messages()) == 2 })
	got := sk.messages()
	if got[0] != "re: first" || got[1] != "re: late steer" {
		t.Fatalf("messages = %q, want [re: first, re: late steer]", got)
	}
}

type stateSink struct {
	mu     sync.Mutex
	exited []string
}

func (s *stateSink) Send(_ context.Context, e protocol.Event) error {
	if l, ok := protocol.LifecycleOf(e.Update); ok && l.Kind == protocol.LifecycleExited {
		s.mu.Lock()
		s.exited = append(s.exited, string(e.SessionID))
		s.mu.Unlock()
	}
	return nil
}

func (s *stateSink) exitedIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.exited)
}

func startIdle(t *testing.T, s *Supervisor, id string) {
	t.Helper()
	ctx := context.Background()
	err := s.ensure(ctx, protocol.SessionStart{
		SessionID: id, Bot: "coder", Role: protocol.RoleWorker, Runtime: protocol.KindClaude, MaxConcurrent: 1,
	})
	if err != nil {
		t.Fatalf("%s: %s", id, err)
	}
	wait(t, func() bool { return s.States()[id] == protocol.SessionIdle })
}

func TestEvictReleasesSlotWhenCloseFails(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, StuckOnClose: true, CloseErr: errors.New("process did not exit")}
	sk := &stateSink{}
	s := New(context.Background(), Config{Runtimes: []agent.Runtime{fake}, Send: sk.Send})
	startIdle(t, s, "w1")
	startIdle(t, s, "w2")
	st := s.States()
	if _, ok := st["w1"]; ok || len(st) != 1 {
		t.Fatalf("states = %v, want only w2", st)
	}
	if got := sk.exitedIDs(); !slices.Equal(got, []string{"w1"}) {
		t.Fatalf("exited reports = %v, want [w1]", got)
	}
}

func TestReleasedSessionEventsAreDropped(t *testing.T) {
	sk := &sink{}
	s := New(context.Background(), Config{Send: sk.Send})
	old := &running{id: "w1"}
	cur := &running{id: "w1"}
	s.sessions["w1"] = cur
	s.publish(old, protocol.NewEvent("", protocol.Running("")))
	s.publish(cur, protocol.NewEvent("", protocol.EndTurn("", nil)))
	sk.mu.Lock()
	defer sk.mu.Unlock()
	if len(sk.evs) != 1 || !agenttest.TurnEnded(sk.evs[0]) || sk.evs[0].Seq != 1 {
		t.Fatalf("events = %+v, want only the current session's event with seq 1", sk.evs)
	}
}

func TestEvictStillClosingIsBusy(t *testing.T) {
	fake := &agenttest.FakeRuntime{KindV: protocol.KindClaude, StuckOnClose: true}
	s := New(context.Background(), Config{Runtimes: []agent.Runtime{fake}, Send: (&sink{}).Send})
	startIdle(t, s, "w1")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := s.ensure(ctx, protocol.SessionStart{
		SessionID: "w2", Bot: "coder", Role: protocol.RoleWorker, Runtime: protocol.KindClaude, MaxConcurrent: 1,
	})
	if !errors.Is(err, ErrAgentBusy) {
		t.Fatalf("w2 err = %+v, want ErrAgentBusy", err)
	}
}

func TestHandleSetConfigOption(t *testing.T) {
	var calls []string
	curModel, curEffort := "m1", "medium"
	fake := &agenttest.FakeRuntime{
		KindV: protocol.KindPi,
		SetConfig: func(sessionID, configID, value string) (agent.SessionConfig, error) {
			calls = append(calls, sessionID+":"+configID+"="+value)
			if value == "bad" {
				return agent.SessionConfig{}, fmt.Errorf("%w: bad value", errs.ErrInvalid)
			}
			if configID == "model" {
				curModel = value
			} else {
				curEffort = value
			}
			return agent.SessionConfig{Model: curModel, Effort: curEffort}, nil
		},
	}
	s := New(context.Background(), Config{Runtimes: []agent.Runtime{fake}, Send: (&sink{}).Send})
	ctx := context.Background()
	if err := s.ensure(ctx, protocol.SessionStart{
		SessionID: "ses_cfg", Bot: "coder", Role: protocol.RoleWorker, Runtime: protocol.KindPi,
		Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "/tmp"},
		Model: "m1", Effort: "medium", MaxConcurrent: 1,
	}); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return s.States()["ses_cfg"] == protocol.SessionIdle })

	// Verify startup preserved effort alongside model (r.observe merged instead of overwriting).
	r := s.get("ses_cfg")
	opts, _ := r.setup()
	if e, ok := protocol.EffortOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: opts}); !ok || e != "medium" {
		t.Fatalf("startup options lost effort: %+v", opts)
	}

	callSet := func(configID, value string) (any, *acprpc.Error) {
		raw, err := json.Marshal(acp.SetSessionConfigOptionRequestID{
			SessionID: "ses_cfg", ConfigID: acp.SessionConfigID(configID), Value: acp.SessionConfigValueID(value),
		})
		if err != nil {
			t.Fatal(err)
		}
		return s.Handle(ctx, acprpc.Message{ID: jsontext.Value("1"), Method: acp.AgentMethodsSessionSetConfigOption, Params: raw}, nil)
	}

	res, rpcErr := callSet("model", "m2")
	if rpcErr != nil {
		t.Fatalf("set model rpcErr = %+v", rpcErr)
	}
	setRes := res.(acp.SetSessionConfigOptionResponse)
	if m, ok := protocol.ModelOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: setRes.ConfigOptions}); !ok || m != "m2" {
		t.Fatalf("set model response = %+v", setRes)
	}
	if _, rpcErr := callSet("model", "bad"); rpcErr == nil || rpcErr.Code != acp.ErrorCodeInvalidParams {
		t.Fatalf("invalid model rpcErr = %+v, want InvalidParams", rpcErr)
	}
	if want := []string{"ses_cfg:model=m2", "ses_cfg:model=bad"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}

	// Resuming an already-running session with ConfigOptions reconciles live config.
	resumeRaw, err := json.Marshal(acp.ResumeSessionRequest{
		SessionID: "ses_cfg",
		Cwd:       acp.AbsolutePath(r.cwd),
		ConfigOptions: []acp.InitialSessionConfigOption{
			acp.InitialSessionConfigOptionID{ConfigID: protocol.ConfigModel, Value: "m3"},
			acp.InitialSessionConfigOptionID{ConfigID: protocol.ConfigEffort, Value: "high"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, rpcErr = s.Handle(ctx, acprpc.Message{ID: jsontext.Value("2"), Method: acp.AgentMethodsSessionResume, Params: resumeRaw}, func(acp.UpdateSessionNotification) error { return nil })
	if rpcErr != nil {
		t.Fatalf("resume with config rpcErr = %+v", rpcErr)
	}
	resumeRes := res.(acp.ResumeSessionResponse)
	if m, ok := protocol.ModelOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: resumeRes.ConfigOptions}); !ok || m != "m3" {
		t.Fatalf("resume model = %q (%v), want m3", m, ok)
	}
	if want := []string{"ses_cfg:model=m2", "ses_cfg:model=bad", "ses_cfg:model=m3", "ses_cfg:effort=high"}; !slices.Equal(calls, want) {
		t.Fatalf("calls after resume = %v, want %v", calls, want)
	}
}

func TestDirectRuntimeSlots(t *testing.T) {
	ctx := t.Context()
	s := New(ctx, Config{Runtimes: []agent.Runtime{
		&agenttest.FakeRuntime{KindV: protocol.KindClaude, TurnDelay: time.Second},
		&agenttest.FakeRuntime{KindV: protocol.KindPi},
	}, Send: (&sink{}).Send})
	defer s.Shutdown(ctx)
	start := func(id string, runtime protocol.Kind) error {
		return s.ensure(ctx, protocol.SessionStart{SessionID: id, TargetKind: protocol.TargetDirect, Runtime: runtime, Role: protocol.RoleWorker, MaxConcurrent: 1})
	}
	if err := start("one", "claude"); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return s.States()["one"] == protocol.SessionIdle })
	if err := start("two", "claude"); err != nil {
		t.Fatal(err)
	}
	if s.get("one") != nil {
		t.Fatal("the idle Claude session was not evicted")
	}
	wait(t, func() bool { return s.States()["two"] == protocol.SessionIdle })
	if err := s.deliver(ctx, testInput("two", protocol.ModePrompt, "work", "in_1")); err != nil {
		t.Fatal(err)
	}
	if err := start("three", "claude"); !errors.Is(err, ErrAgentBusy) {
		t.Fatalf("busy Claude slot: %v", err)
	}
	if err := start("other", "pi"); err != nil {
		t.Fatal(err)
	}
	if s.get("two") == nil || s.get("other") == nil {
		t.Fatalf("sessions = %v", s.States())
	}
}
