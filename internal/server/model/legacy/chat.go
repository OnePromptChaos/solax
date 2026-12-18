package legacy

import (
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

// ChildUpdate returns a system chat message of an earlier version as the
// ACP update of the current version. Earlier versions reported the state of
// a task or a workflow only as text, for example
// "[task tsk_1 T-12] agent coder: done" or
// "[workflow wfl_1] release: asks: Ship it?". ok is false for other text.
func ChildUpdate(text string) (u acp.SessionUpdate, ok bool) {
	rest, ok := strings.CutPrefix(text, "[")
	if !ok {
		return u, false
	}
	kind, rest, ok := strings.Cut(rest, " ")
	if !ok || (kind != "task" && kind != "workflow") {
		return u, false
	}
	ref, rest, ok := strings.Cut(rest, "] ")
	id, code, _ := strings.Cut(ref, " ")
	if !ok || id == "" {
		return u, false
	}
	c := protocol.Child{Kind: protocol.ChildKind(kind), Code: code}
	if kind == "task" {
		if rest, ok = strings.CutPrefix(rest, "agent "); !ok {
			return u, false
		}
	} else if title, question, ok := strings.Cut(rest, ": asks: "); ok {
		c.Question = question
		return protocol.ChildUpdate(id, title, c, protocol.ChildState(protocol.WorkflowWaiting, "")), true
	}
	i := strings.LastIndex(rest, ": ")
	if i < 0 {
		return u, false
	}
	title, state := rest[:i], rest[i+2:]
	if strings.HasPrefix(state, "cancelled") {
		state = "cancelled"
	}
	switch state {
	case "done", "failed", "cancelled":
		return protocol.ChildUpdate(id, title, c, protocol.ChildState(protocol.TaskState(state), "")), true
	}
	return u, false
}
