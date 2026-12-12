package supervisor

import (
	"testing"

	"github.com/austiecodes/solax/internal/agent/session"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRoute(t *testing.T) {
	caps := func(modes ...protocol.InputMode) protocol.Caps {
		c := protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeCommand: true}}
		for _, m := range modes {
			c.Native[m] = true
		}
		return c
	}
	starting := func() *session.Machine { return session.NewMachine() }
	idle := func() *session.Machine {
		m := session.NewMachine()
		m.Apply(protocol.NewEvent("", protocol.Lifecycle(protocol.SessionStarted, protocol.SessionInfo{})))
		return m
	}
	busy := func() *session.Machine {
		m := idle()
		m.Apply(protocol.NewEvent("t1", protocol.Running("")))
		return m
	}
	cases := []struct {
		name      string
		state     *session.Machine
		await     awaiting
		queued    int
		caps      protocol.Caps
		in        protocol.InputMode
		want      protocol.InputMode
		wantQueue bool
	}{
		{"idle follow-up starts a turn", idle(), awaitNothing, 0, caps(), protocol.ModeFollowUp, protocol.ModePrompt, false},
		{"idle steer starts a turn", idle(), awaitNothing, 0, caps(protocol.ModeSteer), protocol.ModeSteer, protocol.ModePrompt, false},
		{"busy native steer", busy(), awaitNothing, 0, caps(protocol.ModeSteer), protocol.ModeSteer, protocol.ModeSteer, false},
		{"busy steer without native steer waits", busy(), awaitNothing, 0, caps(protocol.ModeFollowUp), protocol.ModeSteer, protocol.ModeFollowUp, true},
		{"busy native follow-up", busy(), awaitNothing, 0, caps(protocol.ModeFollowUp), protocol.ModeFollowUp, protocol.ModeFollowUp, false},
		{"busy follow-up without native waits", busy(), awaitNothing, 0, caps(), protocol.ModeFollowUp, protocol.ModeFollowUp, true},
		{"prompt waiting for its turn holds a follow-up", idle(), awaitTurn, 0, caps(), protocol.ModePrompt, protocol.ModeFollowUp, true},
		{"prompt waiting for its turn takes a native follow-up", idle(), awaitTurn, 0, caps(protocol.ModeFollowUp), protocol.ModeFollowUp, protocol.ModeFollowUp, false},
		{"starting session waits even with native steer", starting(), awaitNothing, 0, caps(protocol.ModeSteer), protocol.ModeSteer, protocol.ModeFollowUp, true},
		{"idle command runs immediately", idle(), awaitNothing, 0, caps(), protocol.ModeCommand, protocol.ModeCommand, false},
		{"busy command waits", busy(), awaitNothing, 0, caps(), protocol.ModeCommand, protocol.ModeCommand, true},
		{"command waits for a prompt's turn", idle(), awaitTurn, 0, caps(), protocol.ModeCommand, protocol.ModeCommand, true},
		{"command waits for a running command", idle(), awaitCommand, 0, caps(), protocol.ModeCommand, protocol.ModeCommand, true},
		{"running command holds a native follow-up", idle(), awaitCommand, 0, caps(protocol.ModeFollowUp), protocol.ModeFollowUp, protocol.ModeFollowUp, true},
		{"running command holds a native steer", idle(), awaitCommand, 0, caps(protocol.ModeSteer), protocol.ModeSteer, protocol.ModeFollowUp, true},
		{"queued input holds a native follow-up", busy(), awaitNothing, 1, caps(protocol.ModeFollowUp), protocol.ModeFollowUp, protocol.ModeFollowUp, true},
		{"queued input does not hold a native steer", busy(), awaitNothing, 1, caps(protocol.ModeSteer), protocol.ModeSteer, protocol.ModeSteer, false},
		{"queued input holds an idle follow-up", idle(), awaitNothing, 1, caps(protocol.ModeFollowUp), protocol.ModeFollowUp, protocol.ModeFollowUp, true},
		{"queued input holds an idle command", idle(), awaitNothing, 1, caps(), protocol.ModeCommand, protocol.ModeCommand, true},
		{"interrupt goes as it is", busy(), awaitCommand, 1, caps(), protocol.ModeInterrupt, protocol.ModeInterrupt, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &running{state: c.state, await: c.await, caps: c.caps, queue: session.NewQueue()}
			for range c.queued {
				_ = r.queue.Push(protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("queued", "")})
			}
			got, queue := r.route(c.in)
			if got != c.want || queue != c.wantQueue {
				t.Fatalf("route(%q) = (%q, %v), want (%q, %v)", c.in, got, queue, c.want, c.wantQueue)
			}
		})
	}
}

func TestPermit(t *testing.T) {
	cmds := []command.Command{
		{Name: "clear", Aliases: []string{"reset", "new"}, Scope: command.ScopeSuper},
		{Name: "compact"},
	}
	cases := []struct {
		name  string
		super bool
		in    protocol.Input
		ok    bool
	}{
		{"worker runs a shared command", false, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/compact keep tests", "")}, true},
		{"worker cannot run a super command", false, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "")}, false},
		{"worker cannot run a super command by alias", false, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/NEW", "")}, false},
		{"worker cannot send a super command as text", false, protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("  /reset now", "")}, false},
		{"worker sends text", false, protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("clear the cache", "")}, true},
		{"worker runs an unknown command", false, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/deploy", "")}, true},
		{"super runs a super command", true, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "")}, true},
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
	cmds := []command.Command{{Name: "compact", Aliases: []string{"cmp"}}, {Name: "skill:demo"}}
	withCommands := protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeCommand: true}}
	cases := []struct {
		name string
		caps protocol.Caps
		in   protocol.Input
		want protocol.InputMode
	}{
		{"known command as follow-up", withCommands, protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("/compact keep tests", "")}, protocol.ModeCommand},
		{"alias as steer", withCommands, protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("/CMP", "")}, protocol.ModeCommand},
		{"skill as prompt", withCommands, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("/skill:demo run it", "")}, protocol.ModeCommand},
		{"unknown name stays text", withCommands, protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("/tmp is full", "")}, protocol.ModeFollowUp},
		{"plain text stays text", withCommands, protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("compact this", "")}, protocol.ModeFollowUp},
		{"note stays a note", withCommands, protocol.Input{Mode: protocol.ModeNote, PromptRequest: protocol.Prompt("/compact", "")}, protocol.ModeNote},
		{"runtime without commands", protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true}}, protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("/compact", "")}, protocol.ModeFollowUp},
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
	for _, e := range []protocol.Event{{Seq: 9, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Running("")}}, {Seq: 10, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Idle(protocol.Turn{})}}, {Seq: 11, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.CommandCompleted, protocol.SessionInfo{})}}} {
		r.observe(e)
		if r.await != awaitTurn {
			t.Fatalf("after %s seq %d: await = %d, want the turn wait kept", e.Type(), e.Seq, r.await)
		}
	}
	if r.observe(protocol.Event{Seq: 11, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Running("")}}); r.await != awaitNothing {
		t.Fatalf("after a new turn: await = %d, want nothing", r.await)
	}
	r.await, r.since = awaitCommand, 20
	for _, e := range []protocol.Event{{Seq: 20, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.CommandCompleted, protocol.SessionInfo{})}}, {Seq: 19, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Idle(protocol.Turn{})}}} {
		r.observe(e)
		if r.await != awaitCommand {
			t.Fatalf("after %s seq %d: await = %d, want the command wait kept", e.Type(), e.Seq, r.await)
		}
	}
	if r.observe(protocol.Event{Seq: 21, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.CommandCompleted, protocol.SessionInfo{})}}); r.await != awaitNothing {
		t.Fatalf("after the command completed: await = %d, want nothing", r.await)
	}
}
