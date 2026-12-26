package desktop

import (
	"context"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSlowWatcherOnlyDisconnectsItself(t *testing.T) {
	s := New(nil, nil)
	defer s.Close()
	subscribe := func(owner string, size int) *connection {
		ctx, stop := context.WithCancel(t.Context())
		c := &connection{actor: model.Actor{OwnerID: owner}, ctx: ctx, stop: stop, updates: make(chan change, size)}
		s.conns[c] = struct{}{}
		return c
	}
	slow, fast, other := subscribe("a", 1), subscribe("a", 2), subscribe("b", 1)
	for range 2 {
		task := protocol.Task{ID: "t"}
		s.Publish(t.Context(), "a", service.Event{Name: service.PushTask, Task: &task})
	}
	if slow.ctx.Err() == nil || fast.ctx.Err() != nil || len(fast.updates) != 2 || len(other.updates) != 0 {
		t.Fatal("unexpected watcher delivery or disconnection")
	}
}

func TestReplayFinishesInterruptedTools(t *testing.T) {
	tool := func(id acp.ToolCallID, status acp.ToolCallStatus) protocol.Event {
		return protocol.NewEvent("", acp.SessionUpdateToolCallUpdate{ToolCallID: id, Status: optional.Of(status)})
	}
	events := []protocol.Event{
		tool("1", acp.ToolCallStatusInProgress), tool("2", acp.ToolCallStatusPending),
		tool("2", acp.ToolCallStatusCompleted), protocol.NewEvent("", protocol.Failed("failed", nil)),
		tool("3", acp.ToolCallStatusInProgress), protocol.NewEvent("", protocol.EndTurn("", nil)),
		tool("4", acp.ToolCallStatusInProgress),
	}
	finishReplayedTools(events)
	for i, want := range map[int]acp.ToolCallStatus{0: acp.ToolCallStatusCancelled, 1: acp.ToolCallStatusPending, 2: acp.ToolCallStatusCompleted, 4: acp.ToolCallStatusCompleted, 6: acp.ToolCallStatusInProgress} {
		if got := events[i].Update.(acp.SessionUpdateToolCallUpdate).Status.Or(""); got != want {
			t.Errorf("event %d: got %s, want %s", i, got, want)
		}
	}
}
