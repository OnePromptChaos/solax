package transcript

import (
	"cmp"
	"time"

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
	subagent bool
}

func childSessionID(m acp.SessionUpdateSessionMessage, children map[acp.SessionID]acp.SessionUpdateSubagentUpdate) (acp.SessionID, acp.SessionUpdateSubagentUpdate, bool) {
	sid := m.SenderSessionID.Or("")
	if sub, ok := children[sid]; ok {
		return sid, sub, true
	}
	sid = m.RecipientSessionID.Or("")
	if sub, ok := children[sid]; ok {
		return sid, sub, true
	}
	return "", acp.SessionUpdateSubagentUpdate{}, false
}

func childEvent(m acp.SessionUpdateSessionMessage, children map[acp.SessionID]acp.SessionUpdateSubagentUpdate) (chatEvent, bool) {
	_, sub, ok := childSessionID(m, children)
	if !ok {
		return chatEvent{}, false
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

func subagentEvent(sub acp.SessionUpdateSubagentUpdate) (chatEvent, time.Time, bool) {
	obj, ok, err := sub.Meta.Or(nil).Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || obj.ID == "" || (obj.Kind != "task" && obj.Kind != "workflow") {
		return chatEvent{}, time.Time{}, false
	}
	state := childState(sub.State.Or(nil))
	if state == "" {
		state = obj.State
	}
	return chatEvent{
		kind:     protocol.ChildKind(obj.Kind),
		id:       obj.ID,
		code:     obj.Code,
		name:     cmp.Or(sub.Title.Or(""), obj.Code, obj.ID),
		state:    state,
		subagent: true,
	}, obj.CreatedAt, true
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
