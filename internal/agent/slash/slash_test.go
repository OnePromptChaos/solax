package slash

import (
	"context"
	"errors"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/ir"
)

func TestDispatchAliasFallbackAndUnsupported(t *testing.T) {
	cmds := []ir.Command{
		{Name: "clear", Aliases: []string{"new", "reset"}, Scope: ir.CommandScopeSuper},
		{Name: "skill:demo", Source: ir.CommandSkill},
		Terminal("doctor", "Check installation"),
	}
	var gotCall Call
	var seen []string
	em := proc.NewEmitter("ses_1")
	defer em.Close()

	rt := Router{
		Kind:     ir.KindClaude,
		Commands: func() []ir.Command { return cmds },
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

	if _, err := rt.Dispatch(context.Background(), "i0", ir.Input{PromptRequest: ir.Prompt("not slash", "")}, em, mark); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("non-slash err = %v, want ErrInvalid", err)
	}

	acc, err := rt.Dispatch(context.Background(), "i1", ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("  /NEW  ", "r1")}, em, mark)
	if err != nil || !acc.Handled {
		t.Fatalf("alias dispatch = (%+v, %v), want handled", acc, err)
	}
	if gotCall.Name != "clear" || gotCall.CanonicalText() != "/clear" || !gotCall.Matched {
		t.Fatalf("alias call = %+v, canonical = %q", gotCall, gotCall.CanonicalText())
	}

	acc, err = rt.Dispatch(context.Background(), "i2", ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/skill:demo focus on tests", "r2")}, em, mark)
	if err != nil || acc.Handled {
		t.Fatalf("fallback dispatch = (%+v, %v)", acc, err)
	}
	if gotCall.Name != "skill:demo" || gotCall.Args != "focus on tests" || gotCall.CanonicalText() != "/skill:demo focus on tests" {
		t.Fatalf("fallback call = %+v, canonical = %q", gotCall, gotCall.CanonicalText())
	}

	acc, err = rt.Dispatch(context.Background(), "i3", ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/DOCTOR", "r3")}, em, mark)
	if err != nil || !acc.Handled {
		t.Fatalf("unsupported dispatch = (%+v, %v), want handled", acc, err)
	}
	e1, e2, e3 := <-em.Events(), <-em.Events(), <-em.Events()
	if e1.Type() != ir.ItemCompleted || e1.Item().Kind != ir.ItemUserMessage || e1.Item().Text != "/DOCTOR" {
		t.Fatalf("event 1 = %+v, want user message /DOCTOR", e1)
	}
	if e2.Type() != ir.NoticeEmitted || e2.Notice().Code != "command_unsupported" || e2.Notice().Level != "error" {
		t.Fatalf("event 2 = %+v, want command_unsupported error notice", e2)
	}
	if e3.Type() != ir.CommandCompleted {
		t.Fatalf("event 3 = %+v, want CommandCompleted", e3)
	}
	if len(seen) != 3 || seen[0] != "r1" || seen[1] != "r2" || seen[2] != "r3" {
		t.Fatalf("seen = %q, want [r1 r2 r3]", seen)
	}
}
