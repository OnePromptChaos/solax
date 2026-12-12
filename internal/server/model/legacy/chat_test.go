package legacy

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestChildUpdate(t *testing.T) {
	type child struct {
		protocol.Child
		id, title, state string
	}
	for _, tc := range []struct {
		text string
		want child
	}{
		{"[task tsk_9] agent coder: done", child{protocol.Child{Kind: protocol.ChildTask}, "tsk_9", "coder", "end_turn"}},
		{"[task tsk_9 T-12] agent coder: failed", child{protocol.Child{Kind: protocol.ChildTask, Code: "T-12"}, "tsk_9", "coder", "error"}},
		{"[task tsk_9] agent coder: cancelled by the user", child{protocol.Child{Kind: protocol.ChildTask}, "tsk_9", "coder", "cancelled"}},
		{"[workflow wfl_1] fix: tests: done", child{protocol.Child{Kind: protocol.ChildWorkflow}, "wfl_1", "fix: tests", "end_turn"}},
		{"[workflow wfl_1] demo: asks: Ship it? Yes: or no", child{protocol.Child{Kind: protocol.ChildWorkflow, Question: "Ship it? Yes: or no"}, "wfl_1", "demo", "requires_action"}},
	} {
		u, ok := ChildUpdate(tc.text)
		sub, _ := u.As[acp.SessionUpdateSubagentUpdate]()
		c, _ := protocol.ChildOf(sub)
		state := sub.State.Or(acp.StateUpdate{})
		tag := state.Tag()
		if idle, isIdle := state.Variant().(acp.StateUpdateIdle); isIdle {
			tag = idle.Value.Tag()
		}
		got := child{c, string(sub.SessionID), sub.Title.Or(""), tag}
		if !ok || got != tc.want {
			t.Errorf("ChildUpdate(%q) = %+v, %v; want %+v", tc.text, got, ok, tc.want)
		}
	}
	for _, text := range []string{"hello", "[task tsk_9]", "[job j1] agent coder: done", "[task tsk_9] coder done", "[task tsk_9] agent coder: running"} {
		if _, ok := ChildUpdate(text); ok {
			t.Errorf("ChildUpdate(%q) reads a child", text)
		}
	}
}
