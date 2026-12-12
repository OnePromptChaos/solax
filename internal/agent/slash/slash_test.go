package slash

import (
	"context"
	"errors"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestDispatchAliasFallbackAndUnsupported(t *testing.T) {
	cmds := []command.Command{
		{Name: "clear", Aliases: []string{"new", "reset"}, Scope: command.ScopeSuper},
		{Name: "skill:demo", Source: command.SourceSkill},
		Terminal("doctor", "Check installation"),
	}
	var gotCall Call
	var seen []string
	em := proc.NewEmitter("ses_1")
	defer em.Close()

	rt := Router{
		Kind:     protocol.KindClaude,
		Commands: func() []command.Command { return cmds },
		Handlers: map[string]Handler{
			"clear": func(_ context.Context, call Call) (agent.Accepted, error) {
				gotCall = call
				return agent.Accepted{Handled: true}, nil
			},
		},
		Fallback: func(_ context.Context, call Call) (agent.Accepted, error) {
			gotCall = call
			return agent.Accepted{}, nil
		},
	}
	mark := func(ref string) {
		if ref != "" {
			seen = append(seen, ref)
		}
	}

	if _, err := rt.Dispatch(context.Background(), "i0", protocol.Input{PromptRequest: protocol.Prompt("not slash", "")}, em, mark); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("non-slash err = %v, want ErrInvalid", err)
	}

	acc, err := rt.Dispatch(context.Background(), "i1", protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("  /NEW  ", "r1")}, em, mark)
	if err != nil || !acc.Handled {
		t.Fatalf("alias dispatch = (%+v, %v), want handled", acc, err)
	}
	if gotCall.Name != "clear" || gotCall.CanonicalText() != "/clear" || !gotCall.Matched {
		t.Fatalf("alias call = %+v, canonical = %q", gotCall, gotCall.CanonicalText())
	}

	acc, err = rt.Dispatch(context.Background(), "i2", protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/skill:demo focus on tests", "r2")}, em, mark)
	if err != nil || acc.Handled {
		t.Fatalf("fallback dispatch = (%+v, %v)", acc, err)
	}
	if gotCall.Name != "skill:demo" || gotCall.Args != "focus on tests" || gotCall.CanonicalText() != "/skill:demo focus on tests" {
		t.Fatalf("fallback call = %+v, canonical = %q", gotCall, gotCall.CanonicalText())
	}

	acc, err = rt.Dispatch(context.Background(), "i3", protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/DOCTOR", "r3")}, em, mark)
	if err != nil || !acc.Handled {
		t.Fatalf("unsupported dispatch = (%+v, %v), want handled", acc, err)
	}
	e0, e1, e2, e3 := <-em.Events(), <-em.Events(), <-em.Events(), <-em.Events()
	if _, ok := protocol.StateOf(e0.Update).(acp.StateUpdateRunning); !ok || e0.TurnID != "i3" {
		t.Fatalf("event 0 = %+v, want the start of turn i3", e0)
	}
	if u, ok := e1.Update.As[acp.SessionUpdateUserMessage](); !ok || protocol.Text(u.Content.Or(nil)) != "/DOCTOR" {
		t.Fatalf("event 1 = %+v, want user message /DOCTOR", e1)
	}
	if n, ok := e2.Update.As[acp.SessionUpdateNotice](); !ok || protocol.NoticeCode(n) != "command_unsupported" || n.Severity != acp.NoticeSeverityError {
		t.Fatalf("event 2 = %+v, want command_unsupported error notice", e2)
	}
	if _, ok := protocol.StateOf(e3.Update).(acp.StateUpdateIdle); !ok || e3.TurnID != "i3" {
		t.Fatalf("event 3 = %+v, want the end of turn i3", e3)
	}
	if len(seen) != 3 || seen[0] != "r1" || seen[1] != "r2" || seen[2] != "r3" {
		t.Fatalf("seen = %q, want [r1 r2 r3]", seen)
	}
}
