package remote

import (
	"cmp"

	"github.com/austiecodes/solax/pkg/protocol"
)

type RuntimeModel struct {
	Runtime        protocol.Kind
	Model          string
	Effort         string
	DefaultModel   string
	DefaultEffort  string
	ModelOverride  bool
	EffortOverride bool
}

// ChatModel returns the runtime, model, and effort for the given chat session,
// including whether either value overrides the Super Agent's default config.
func (s *State) ChatModel(ch protocol.Chat) RuntimeModel {
	ag, ok := s.SuperAgent()
	if !ok {
		return RuntimeModel{}
	}
	s.ChatSession(ch)
	return s.modelFor(ag, s.key("chat", ch.ID, ch.SessionID))
}

// TaskModel returns the runtime, model, and effort for the given task session,
// including whether either value overrides the task agent's default config.
func (s *State) TaskModel(j protocol.Task) RuntimeModel {
	ag, _ := s.TaskAgent(j)
	return s.modelFor(ag, s.key("task", j.ID, j.SessionID))
}

// ChatModels returns the probed models for the Super Agent's runtime on its machine.
func (s *State) ChatModels(_ protocol.Chat) []protocol.ModelInfo {
	ag, ok := s.SuperAgent()
	if !ok {
		return nil
	}
	return s.RuntimeModels(ag.MachineID, ag.Machine, ag.Runtime)
}

// TaskModels returns the probed models for the task agent's runtime on its machine.
func (s *State) TaskModels(j protocol.Task) []protocol.ModelInfo {
	ag, ok := s.TaskAgent(j)
	if !ok {
		return nil
	}
	return s.RuntimeModels(ag.MachineID, ag.Machine, ag.Runtime)
}

// RuntimeModels returns the probed model catalog for kind on the named machine.
func (s *State) RuntimeModels(machineID, machineName string, kind protocol.Kind) []protocol.ModelInfo {
	if kind == "" {
		return nil
	}
	for _, m := range s.data.machines {
		if (machineID != "" && m.ID == machineID) || (machineID == "" && machineName != "" && m.Name == machineName) {
			for _, pr := range m.Runtimes {
				if pr.Kind == kind {
					return pr.Models
				}
			}
			return nil
		}
	}
	if machineName != "" {
		for _, m := range s.data.machines {
			if m.Name == machineName {
				for _, pr := range m.Runtimes {
					if pr.Kind == kind {
						return pr.Models
					}
				}
				return nil
			}
		}
	}
	return nil
}

// CanConfigureChat reports whether the user can change model or effort for ch.
func (s *State) CanConfigureChat(ch protocol.Chat) bool {
	ag, ok := s.SuperAgent()
	return ok && ch.ID != "" && ag.Runtime.SupportsSessionConfig()
}

// CanConfigureTask reports whether the user can change model or effort for j.
func (s *State) CanConfigureTask(j protocol.Task) bool {
	if j.ID == "" || j.State == protocol.TaskCancelled {
		return false
	}
	ag, ok := s.TaskAgent(j)
	if !ok || !ag.Runtime.SupportsSessionConfig() {
		return false
	}
	return s.TaskAccess(j).CanPrompt
}

// modelFor merges session-reported config with the agent's default config.
// A session of a different runtime belongs to a former agent and is ignored.
func (s *State) modelFor(ag protocol.Agent, sessionID string) RuntimeModel {
	defModel, defEffort := ag.Model, Effort(ag)
	m := RuntimeModel{
		Runtime:       ag.Runtime,
		Model:         defModel,
		Effort:        defEffort,
		DefaultModel:  defModel,
		DefaultEffort: defEffort,
	}
	if ses := s.data.sessions[sessionID]; ses != nil && (m.Runtime == "" || ses.kind == "" || ses.kind == m.Runtime) {
		m.Runtime = cmp.Or(m.Runtime, ses.kind)
		switch {
		case ses.modelOverride:
			m.Model, m.ModelOverride = ses.model, true
		case ses.hasModel:
			if !ses.modelMeta || ses.modelDefault == defModel {
				m.Model = cmp.Or(ses.model, defModel)
			} else if defModel != "" {
				m.Model = defModel
			} else {
				m.Model = ses.model
			}
		}
		switch {
		case ses.effortOverride:
			m.Effort, m.EffortOverride = ses.effort, true
		case ses.hasEffort:
			if !ses.effortMeta || ses.effortDefault == defEffort {
				m.Effort = cmp.Or(ses.effort, defEffort)
			} else if defEffort != "" {
				m.Effort = defEffort
			} else {
				m.Effort = ses.effort
			}
		}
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
