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

// TaskModel returns the runtime, model, and effort for the given task session,
// including whether either value overrides the target's default config.
func (s *State) TaskModel(j protocol.Task) RuntimeModel {
	rt := s.TaskRuntime(j)
	var defModel, defEffort string
	if b, ok := s.TaskBot(j); ok {
		defModel, defEffort = b.Model, Effort(b)
	}
	return s.modelFor(rt, defModel, defEffort, s.key("task", j.ID, j.SessionID))
}

// TaskModels returns the probed models for the task's runtime on its machine.
func (s *State) TaskModels(j protocol.Task) []protocol.ModelInfo {
	rt := s.TaskRuntime(j)
	if rt == "" {
		return nil
	}
	if m, ok := s.TaskMachine(j); ok {
		return s.RuntimeModels(m.ID, m.Name, rt)
	}
	return s.RuntimeModels(j.MachineID, j.Machine, rt)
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

// CanConfigureTask reports whether the user can change model or effort for j.
func (s *State) CanConfigureTask(j protocol.Task) bool {
	if j.ID == "" || j.State == protocol.TaskCancelled {
		return false
	}
	rt := s.TaskRuntime(j)
	if !rt.SupportsSessionConfig() {
		return false
	}
	return s.TaskAccess(j).CanPrompt
}

// modelFor merges session-reported config with the target's default config.
func (s *State) modelFor(runtime protocol.Kind, defModel, defEffort, sessionID string) RuntimeModel {
	m := RuntimeModel{
		Runtime:       runtime,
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

func Effort(b protocol.Bot) string {
	if b.Effort != "" {
		return b.Effort
	}
	if v, ok := b.Options["effort"].(string); ok && v != "" {
		return v
	}
	if v, ok := b.Options["thinking"].(string); ok && v != "" {
		return v
	}
	return ""
}
