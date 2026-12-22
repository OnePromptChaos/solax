package protocol

import (
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

type ChildKind string

const (
	ChildTask     ChildKind = "task"
	ChildWorkflow ChildKind = "workflow"
)

const ACPChildKey = metaPrefix + "child"

type Child struct {
	State    string    `json:"state,omitzero"`
	Kind     ChildKind `json:"kind"`
	Code     string    `json:"code,omitzero"`
	Question string    `json:"question,omitzero"`
}

func ChildUpdate(id, title string, c Child, state acp.StateUpdate) acp.SessionUpdate {
	return acp.SessionUpdateSubagentUpdate{
		SessionID: acp.SessionID(id),
		Title:     optional.Of(title),
		State:     optional.Of(state),
		Meta:      optional.Of(meta(ACPChildKey, c)),
	}
}

func ChildOf(u acp.SessionUpdateSubagentUpdate) (Child, bool) {
	return readMeta[Child](u.Meta.Or(nil), ACPChildKey)
}

func ChildState[S TaskState | WorkflowState](s S, failure string) acp.StateUpdate {
	var end acp.IdleStateUpdate
	switch string(s) {
	case "done":
		end = acp.IdleStateUpdateEndTurn{}
	case "failed":
		failed := acp.IdleStateUpdateError{}
		if failure != "" {
			failed.Error = &acp.Error{Code: acp.ErrorCodeInternalError, Message: failure}
		}
		end = failed
	case "cancelled":
		end = acp.IdleStateUpdateCancelled{}
	case "waiting", "pending":
		return acp.StateUpdateRequiresAction{}
	default:
		return acp.StateUpdateRunning{}
	}
	return acp.StateUpdateIdle{Value: end}
}
