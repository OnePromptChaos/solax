package supervisor

import (
	"testing"

	"github.com/austiecodes/solax/internal/agent/session"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/ir"
)

func TestRoute(t *testing.T) {
	caps := func(modes ...ir.InputMode) ir.Caps {
		c := ir.Caps{Native: map[ir.InputMode]bool{ir.ModePrompt: true, ir.ModeCommand: true}}
		for _, m := range modes {
			c.Native[m] = true
		}
		return c
	}
	starting := func() *session.Machine { return session.NewMachine() }
	idle := func() *session.Machine {
		m := session.NewMachine()
		m.Apply(ir.NewEvent("", ir.Lifecycle(ir.SessionStarted, ir.SessionInfo{})))
		return m
	}
	busy := func() *session.Machine {
		m := idle()
		m.Apply(ir.NewEvent("t1", ir.Running("")))
		return m
	}
	cases := []struct {
		name      string
		state     *session.Machine
		await     awaiting
		queued    int
		caps      ir.Caps
		in        ir.InputMode
		want      ir.InputMode
		wantQueue bool
	}{
		{"idle follow-up starts a turn", idle(), awaitNothing, 0, caps(), ir.ModeFollowUp, ir.ModePrompt, false},
		{"idle steer starts a turn", idle(), awaitNothing, 0, caps(ir.ModeSteer), ir.ModeSteer, ir.ModePrompt, false},
		{"busy native steer", busy(), awaitNothing, 0, caps(ir.ModeSteer), ir.ModeSteer, ir.ModeSteer, false},
		{"busy steer without native steer waits", busy(), awaitNothing, 0, caps(ir.ModeFollowUp), ir.ModeSteer, ir.ModeFollowUp, true},
		{"busy native follow-up", busy(), awaitNothing, 0, caps(ir.ModeFollowUp), ir.ModeFollowUp, ir.ModeFollowUp, false},
		{"busy follow-up without native waits", busy(), awaitNothing, 0, caps(), ir.ModeFollowUp, ir.ModeFollowUp, true},
		{"prompt waiting for its turn holds a follow-up", idle(), awaitTurn, 0, caps(), ir.ModePrompt, ir.ModeFollowUp, true},
		{"prompt waiting for its turn takes a native follow-up", idle(), awaitTurn, 0, caps(ir.ModeFollowUp), ir.ModeFollowUp, ir.ModeFollowUp, false},
		{"starting session waits even with native steer", starting(), awaitNothing, 0, caps(ir.ModeSteer), ir.ModeSteer, ir.ModeFollowUp, true},
		{"idle command runs immediately", idle(), awaitNothing, 0, caps(), ir.ModeCommand, ir.ModeCommand, false},
		{"busy command waits", busy(), awaitNothing, 0, caps(), ir.ModeCommand, ir.ModeCommand, true},
		{"command waits for a prompt's turn", idle(), awaitTurn, 0, caps(), ir.ModeCommand, ir.ModeCommand, true},
		{"command waits for a running command", idle(), awaitCommand, 0, caps(), ir.ModeCommand, ir.ModeCommand, true},
		{"running command holds a native follow-up", idle(), awaitCommand, 0, caps(ir.ModeFollowUp), ir.ModeFollowUp, ir.ModeFollowUp, true},
		{"running command holds a native steer", idle(), awaitCommand, 0, caps(ir.ModeSteer), ir.ModeSteer, ir.ModeFollowUp, true},
		{"queued input holds a native follow-up", busy(), awaitNothing, 1, caps(ir.ModeFollowUp), ir.ModeFollowUp, ir.ModeFollowUp, true},
		{"queued input does not hold a native steer", busy(), awaitNothing, 1, caps(ir.ModeSteer), ir.ModeSteer, ir.ModeSteer, false},
		{"queued input holds an idle follow-up", idle(), awaitNothing, 1, caps(ir.ModeFollowUp), ir.ModeFollowUp, ir.ModeFollowUp, true},
		{"queued input holds an idle command", idle(), awaitNothing, 1, caps(), ir.ModeCommand, ir.ModeCommand, true},
		{"interrupt goes as it is", busy(), awaitCommand, 1, caps(), ir.ModeInterrupt, ir.ModeInterrupt, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &running{state: c.state, await: c.await, caps: c.caps, queue: session.NewQueue()}
			for range c.queued {
				_ = r.queue.Push(ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("queued", "")})
			}
			got, queue := r.route(c.in)
			if got != c.want || queue != c.wantQueue {
				t.Fatalf("route(%q) = (%q, %v), want (%q, %v)", c.in, got, queue, c.want, c.wantQueue)
			}
		})
	}
}

func TestPermit(t *testing.T) {
	cmds := []ir.Command{
		{Name: "clear", Aliases: []string{"reset", "new"}, Scope: ir.CommandScopeSuper},
		{Name: "compact"},
	}
	cases := []struct {
		name  string
		super bool
		in    ir.Input
		ok    bool
	}{
		{"worker runs a shared command", false, ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/compact keep tests", "")}, true},
		{"worker cannot run a super command", false, ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/clear", "")}, false},
		{"worker cannot run a super command by alias", false, ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/NEW", "")}, false},
		{"worker cannot send a super command as text", false, ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("  /reset now", "")}, false},
		{"worker sends text", false, ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("clear the cache", "")}, true},
		{"worker runs an unknown command", false, ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/deploy", "")}, true},
		{"super runs a super command", true, ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/clear", "")}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &running{super: c.super, cmds: cmds}
			if err := r.permit(c.in); (err == nil) != c.ok {
				t.Fatalf("permit(%q) = %v, want ok=%v", c.in.Text(), err, c.ok)
			}
		})
	}
}

func TestClassify(t *testing.T) {
	cmds := []ir.Command{{Name: "compact", Aliases: []string{"cmp"}}, {Name: "skill:demo"}}
	withCommands := ir.Caps{Native: map[ir.InputMode]bool{ir.ModePrompt: true, ir.ModeCommand: true}}
	cases := []struct {
		name string
		caps ir.Caps
		in   ir.Input
		want ir.InputMode
	}{
		{"known command as follow-up", withCommands, ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("/compact keep tests", "")}, ir.ModeCommand},
		{"alias as steer", withCommands, ir.Input{Mode: ir.ModeSteer, PromptRequest: ir.Prompt("/CMP", "")}, ir.ModeCommand},
		{"skill as prompt", withCommands, ir.Input{Mode: ir.ModePrompt, PromptRequest: ir.Prompt("/skill:demo run it", "")}, ir.ModeCommand},
		{"unknown name stays text", withCommands, ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("/tmp is full", "")}, ir.ModeFollowUp},
		{"plain text stays text", withCommands, ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("compact this", "")}, ir.ModeFollowUp},
		{"note stays a note", withCommands, ir.Input{Mode: ir.ModeNote, PromptRequest: ir.Prompt("/compact", "")}, ir.ModeNote},
		{"runtime without commands", ir.Caps{Native: map[ir.InputMode]bool{ir.ModePrompt: true}}, ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("/compact", "")}, ir.ModeFollowUp},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &running{caps: c.caps, cmds: cmds}
			if got := r.classify(c.in); got.Mode != c.want || got.Text() != c.in.Text() {
				t.Fatalf("classify(%s %q) = %s %q, want %s", c.in.Mode, c.in.Text(), got.Mode, got.Text(), c.want)
			}
		})
	}
}

func TestObserveIgnoresStaleEvents(t *testing.T) {
	r := &running{await: awaitTurn, since: 10}
	for _, e := range []ir.Event{{Seq: 9, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Running("")}}, {Seq: 10, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Idle(ir.Turn{})}}, {Seq: 11, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Lifecycle(ir.CommandCompleted, ir.SessionInfo{})}}} {
		r.observe(e)
		if r.await != awaitTurn {
			t.Fatalf("after %s seq %d: await = %d, want the turn wait kept", e.Type(), e.Seq, r.await)
		}
	}
	if r.observe(ir.Event{Seq: 11, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Running("")}}); r.await != awaitNothing {
		t.Fatalf("after a new turn: await = %d, want nothing", r.await)
	}
	r.await, r.since = awaitCommand, 20
	for _, e := range []ir.Event{{Seq: 20, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Lifecycle(ir.CommandCompleted, ir.SessionInfo{})}}, {Seq: 19, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Idle(ir.Turn{})}}} {
		r.observe(e)
		if r.await != awaitCommand {
			t.Fatalf("after %s seq %d: await = %d, want the command wait kept", e.Type(), e.Seq, r.await)
		}
	}
	if r.observe(ir.Event{Seq: 21, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Lifecycle(ir.CommandCompleted, ir.SessionInfo{})}}); r.await != awaitNothing {
		t.Fatalf("after the command completed: await = %d, want nothing", r.await)
	}
}
