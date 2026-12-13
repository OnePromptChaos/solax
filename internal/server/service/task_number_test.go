package service_test

import (
	"context"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestTaskNumberDispatchAndLookup(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a', agentDef{Name: "coder", Runtime: protocol.KindClaude})

	j1, err := dispatchTask(ctx, e.human, "coder", "", "first task")
	if err != nil {
		t.Fatal(err)
	}
	j2, err := dispatchTask(ctx, e.human, "coder", "", "second task")
	if err != nil {
		t.Fatal(err)
	}
	if j1.Number != 1 || j1.Code() != "T-1" {
		t.Fatalf("j1 = (%d, %q), want (1, T-1)", j1.Number, j1.Code())
	}
	if j2.Number != 2 || j2.Code() != "T-2" {
		t.Fatalf("j2 = (%d, %q), want (2, T-2)", j2.Number, j2.Code())
	}

	for _, ref := range []string{"T-1", "t-1", "#1", "1", j1.ID} {
		got, err := service.Task(ctx, e.human, ref)
		if err != nil {
			t.Fatalf("Task(%q): %v", ref, err)
		}
		if got.ID != j1.ID || got.Number != 1 {
			t.Fatalf("Task(%q) = (%s, %d), want (%s, 1)", ref, got.ID, got.Number, j1.ID)
		}
	}

	target, err := service.Task(ctx, e.human, "T-2")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.CloseACPRuntime(ctx, e.human, protocol.PublicSessionID("task", target.ID)); err != nil {
		t.Fatal(err)
	}
	cancelled, err := service.Task(ctx, e.human, "T-2")
	if err != nil {
		t.Fatalf("CancelTask(T-2): %v", err)
	}
	if cancelled.ID != j2.ID || cancelled.State != model.TaskCancelled {
		t.Fatalf("CancelTask(T-2) = (%s, %s), want (%s, cancelled)", cancelled.ID, cancelled.State, j2.ID)
	}
}
