package remote

import (
	"cmp"

	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

type RuntimeModel struct {
	Runtime ir.Kind
	Model   string
	Effort  string
}

// ChatModel returns the runtime and model that the next message of the
// chat runs on: the ones of the current Super Agent.
func (s *State) ChatModel(ch protocol.Chat) RuntimeModel {
	ag, ok := s.SuperAgent()
	if !ok {
		return RuntimeModel{}
	}
	return s.modelFor(ag, ch.SessionID)
}

func (s *State) TaskModel(j protocol.Task) RuntimeModel {
	ag, _ := s.taskAgent(j)
	return s.modelFor(ag, j.SessionID)
}

// modelFor prefers the model that the session reports. A session of a
// different runtime belongs to a former agent, so its model does not apply.
func (s *State) modelFor(ag protocol.Agent, sessionID string) RuntimeModel {
	m := RuntimeModel{Runtime: ag.Runtime, Model: ag.Model, Effort: Effort(ag)}
	if ses := s.touch(sessionID); ses != nil && (m.Runtime == "" || ses.kind == "" || ses.kind == m.Runtime) {
		m.Runtime = cmp.Or(m.Runtime, ses.kind)
		m.Model = cmp.Or(ses.model, m.Model)
	}
	return m
}

func Effort(a protocol.Agent) string {
	if a.Effort != "" {
		return a.Effort
	}
	if v, ok := a.Options["effort"].(string); ok && v != "" {
		return v
	}
	if v, ok := a.Options["thinking"].(string); ok && v != "" {
		return v
	}
	return ""
}
