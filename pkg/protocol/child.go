package protocol

import (
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

// ChildKind tells what a child of the super agent is.
type ChildKind string

const (
	ChildTask     ChildKind = "task"
	ChildWorkflow ChildKind = "workflow"
)

const ACPChildKey = metaPrefix + "child"

type Child struct {
	State string    `json:"state,omitzero"`
	Kind  ChildKind `json:"kind"`
	// Code is the display code of a task, for example "T-12".
	Code string `json:"code,omitzero"`
	// Question is the question of a workflow that waits for an answer.
	Question string `json:"question,omitzero"`
}

// ChildUpdate reports the state of the child id.
func ChildUpdate(id, title string, c Child, state acp.StateUpdate) acp.SessionUpdate {
	return acp.SessionUpdateSubagentUpdate{
		SessionID: acp.SessionID(id),
		Title:     optional.Of(title),
		State:     optional.Of(state),
		Meta:      optional.Of(meta(ACPChildKey, c)),
	}
}

// ChildOf returns the child that u reports, and false if u is not about a
// child of the super agent.
func ChildOf(u acp.SessionUpdateSubagentUpdate) (Child, bool) {
	return readMeta[Child](u.Meta.Or(nil), ACPChildKey)
}

// ChildState returns s, the state of a task or a workflow, as an ACP state.
// failure is the error of a failed child. A state that did not end is
// running, except a workflow that waits for an answer.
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
