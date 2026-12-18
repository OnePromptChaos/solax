package transcript

import (
	"cmp"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type chatEvent struct {
	kind     protocol.ChildKind
	id       string
	code     string
	name     string
	state    string
	question string
	detail   string
}

func childEvent(m acp.SessionUpdateSessionMessage, children map[acp.SessionID]acp.SessionUpdateSubagentUpdate) (chatEvent, bool) {
	sub, ok := children[m.SenderSessionID.Or("")]
	if !ok {
		sub = children[m.RecipientSessionID.Or("")]
	}
	obj, ok, err := sub.Meta.Or(nil).Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || obj.ID == "" || (obj.Kind != "task" && obj.Kind != "workflow") {
		return chatEvent{}, false
	}
	report, _, _ := m.Meta.Or(nil).Get[protocol.Child](protocol.ACPChildKey)
	ev := chatEvent{
		kind: protocol.ChildKind(obj.Kind), id: obj.ID, code: cmp.Or(report.Code, obj.Code),
		name: cmp.Or(sub.Title.Or(""), obj.Code, obj.ID), question: report.Question, state: report.State,
	}
	if ev.state == "" {
		ev.state = childState(sub.State.Or(nil))
	}
	return ev, true
}

func childState(state acp.StateUpdate) string {
	switch s := state.(type) {
	case acp.StateUpdateRunning:
		return "running"
	case acp.StateUpdateRequiresAction:
		return "waiting"
	case acp.StateUpdateIdle:
		switch s.Value.(type) {
		case acp.IdleStateUpdateEndTurn:
			return "done"
		case acp.IdleStateUpdateCancelled:
			return "cancelled"
		default:
			return "failed"
		}
	}
	return ""
}
