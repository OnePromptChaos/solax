package transcript

import (
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

// chatEvent is a task or a workflow of the super agent that a system message
// of the chat reports.
type chatEvent struct {
	kind     protocol.ChildKind
	id       string
	code     string
	name     string
	state    string
	question string
}

// childEvent returns the chat event in u, the update of a system message,
// and false if u does not report a child of the super agent.
func childEvent(u acp.SessionUpdate) (chatEvent, bool) {
	sub, ok := u.As[acp.SessionUpdateSubagentUpdate]()
	if !ok {
		return chatEvent{}, false
	}
	c, ok := protocol.ChildOf(sub)
	if !ok {
		return chatEvent{}, false
	}
	ev := chatEvent{kind: c.Kind, id: string(sub.SessionID), code: c.Code, name: sub.Title.Or(""), question: c.Question, state: "running"}
	switch s := sub.State.Or(acp.StateUpdate{}).Variant().(type) {
	case acp.StateUpdateRequiresAction:
		ev.state = "waiting"
	case acp.StateUpdateIdle:
		switch s.Value.Variant().(type) {
		case acp.IdleStateUpdateEndTurn:
			ev.state = "done"
		case acp.IdleStateUpdateCancelled:
			ev.state = "cancelled"
		default:
			ev.state = "failed"
		}
	}
	return ev, true
}
