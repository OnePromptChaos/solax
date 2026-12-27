package remote

import (
	"cmp"

	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *State) TaskWorkspace(j protocol.Task) (machineID, root string, online bool) {
	if j.ID == "" && j.ProjectID == "" && j.Project == "" {
		return "", "", false
	}
	machine, hasMachine := s.TaskMachine(j)
	machineOnline := func(id string, fallback bool) bool {
		if id != "" {
			for _, m := range s.data.machines {
				if m.ID == id {
					return m.Online && (m.State == "" || m.State == protocol.MachineApproved)
				}
			}
		}
		if hasMachine && (id == "" || machine.ID == id) {
			return machine.Online && (machine.State == "" || machine.State == protocol.MachineApproved)
		}
		return fallback
	}
	if j.ProjectID != "" {
		for _, pr := range s.data.projects {
			if pr.ID == j.ProjectID {
				mid := cmp.Or(pr.MachineID, j.MachineID, machine.ID)
				if pr.Path != "" {
					return mid, pr.Path, pr.Online
				}
				machineID = mid
				online = pr.Online
				break
			}
		}
	}
	if root == "" && j.Project != "" {
		hintMachine := cmp.Or(machineID, j.MachineID, machine.ID)
		var matched protocol.Project
		matches := 0
		for _, pr := range s.data.projects {
			if pr.Name != j.Project {
				continue
			}
			if hintMachine != "" && pr.MachineID != "" && pr.MachineID != hintMachine {
				continue
			}
			if hintMachine == "" && j.Machine != "" && pr.Machine != "" && pr.Machine != j.Machine {
				continue
			}
			matched = pr
			matches++
		}
		if matches == 1 || (matches > 1 && hintMachine != "") {
			mid := cmp.Or(matched.MachineID, hintMachine)
			if matched.Path != "" {
				return mid, matched.Path, matched.Online
			}
			machineID = cmp.Or(machineID, mid)
			online = matched.Online
		}
	}
	if j.ID != "" {
		publicID := s.publicID("task", j.ID)
		rootID := s.taskRoot(j)
		cwd := cmp.Or(string(s.data.cwds[publicID]), string(s.data.cwds[rootID]))
		if cwd != "" {
			mid := cmp.Or(machineID, j.MachineID, machine.ID)
			return mid, cwd, machineOnline(mid, online)
		}
	}
	return "", "", false
}

func (s *State) TaskModel(j protocol.Task) protocol.RuntimeModel {
	rt := s.TaskRuntime(j)
	var defModel, defEffort string
	if b, ok := s.TaskBot(j); ok {
		defModel, defEffort = b.Model, b.Effort
	}
	return s.modelFor(rt, defModel, defEffort, s.key("task", j.ID, j.SessionID), s.TaskModels(j))
}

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

func (s *State) modelFor(runtime protocol.Kind, defModel, defEffort, sessionID string, models []protocol.ModelInfo) protocol.RuntimeModel {
	m := protocol.RuntimeModel{
		Runtime:      runtime,
		Model:        defModel,
		DefaultModel: defModel,
	}
	ses := s.data.sessions[sessionID]
	hasSes := ses != nil && (m.Runtime == "" || ses.kind == "" || ses.kind == m.Runtime)
	if hasSes {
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
	}
	reconciledDef, _ := protocol.ReconcileEffort(models, m.Model, defEffort)
	m.Effort = reconciledDef
	m.DefaultEffort = reconciledDef
	if hasSes {
		switch {
		case ses.effortNoChoices:
			m.Effort, m.DefaultEffort, m.EffortOverride = "", "", false
		case ses.effortOverride:
			m.Effort, m.EffortOverride = ses.effort, true
		case ses.hasEffort:
			if !ses.effortMeta {
				m.Effort = cmp.Or(ses.effort, reconciledDef)
			} else if ses.effortDefault == reconciledDef || ses.effortDefault == defEffort {
				m.Effort = ses.effort
			} else if reconciledDef != "" {
				m.Effort = reconciledDef
			} else {
				m.Effort = ses.effort
			}
		}
	}
	if len(models) > 0 {
		if eff, changed := protocol.ReconcileEffort(models, m.Model, m.Effort); changed {
			m.Effort = eff
			if eff == "" {
				m.EffortOverride = false
			}
		}
	}
	return m
}
