package remote

import (
	"cmp"
	"context"
	"slices"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *State) Bots() []protocol.Bot { return s.data.bots }

func (s *State) BotByID(id string) (protocol.Bot, bool) {
	for _, b := range s.data.bots {
		if b.ID == id && id != "" {
			return b, true
		}
	}
	return protocol.Bot{}, false
}

func (s *State) BotByName(name string) (protocol.Bot, bool) {
	var match protocol.Bot
	for _, b := range s.data.bots {
		if b.Name != name {
			continue
		}
		if match.Name != "" {
			return protocol.Bot{}, false
		}
		match = b
	}
	return match, match.Name != ""
}

func (s *State) TaskBot(j protocol.Task) (protocol.Bot, bool) {
	if j.TargetKind == protocol.TargetDirect && j.BotID == "" && j.Bot == "" {
		return protocol.Bot{}, false
	}
	if j.BotID != "" {
		return s.BotByID(j.BotID)
	}
	if j.Bot != "" {
		return s.BotByName(j.Bot)
	}
	return protocol.Bot{}, false
}

func (s *State) TaskRuntime(j protocol.Task) protocol.Kind {
	if j.Runtime != "" {
		return j.Runtime
	}
	if b, ok := s.TaskBot(j); ok {
		return b.Runtime
	}
	return ""
}

func (s *State) TaskMachine(j protocol.Task) (protocol.Machine, bool) {
	machineID, machineName := j.MachineID, j.Machine
	if b, ok := s.TaskBot(j); ok {
		machineID = cmp.Or(machineID, b.MachineID)
		machineName = cmp.Or(machineName, b.Machine)
	}
	if machineID == "" && j.ProjectID != "" {
		for _, pr := range s.data.projects {
			if pr.ID == j.ProjectID {
				machineID = cmp.Or(machineID, pr.MachineID)
				machineName = cmp.Or(machineName, pr.Machine)
				break
			}
		}
	}
	for _, m := range s.data.machines {
		if machineID != "" && m.ID == machineID {
			return m, true
		}
	}
	for _, m := range s.data.machines {
		if machineName != "" && m.Name == machineName {
			return m, true
		}
	}
	return protocol.Machine{}, false
}

func (s *State) TaskTargetLabel(j protocol.Task) string {
	if b, ok := s.TaskBot(j); ok {
		return s.BotLabel(b)
	}
	return j.TargetLabel()
}

func (s *State) BotLabel(b protocol.Bot) string {
	label := b.Name
	for _, other := range s.data.bots {
		if other.ID != b.ID && other.Name == b.Name {
			if other.Machine == b.Machine {
				return b.Name + " · " + b.MachineID
			}
			label = b.Name + " · " + b.Machine
		}
	}
	return label
}

func (s *State) Projects() []protocol.Project { return s.data.projects }

func (s *State) ProjectLabel(pr protocol.Project) string {
	label := pr.Name
	for _, other := range s.data.projects {
		if other.ID != pr.ID && other.Name == pr.Name {
			if other.Machine == pr.Machine {
				return pr.Name + " · " + pr.ID
			}
			label = pr.Name + " · " + pr.Machine
		}
	}
	return label
}

func (s *State) Machines() []protocol.Machine { return s.data.machines }

func (s *State) PendingMachines() int {
	n := 0
	for _, m := range s.data.machines {
		if m.State == protocol.MachinePending {
			n++
		}
	}
	return n
}

func (s *State) UpsertBot(b protocol.Bot) {
	d := &s.data
	if i := slices.IndexFunc(d.bots, func(x protocol.Bot) bool { return x.ID == b.ID }); i >= 0 {
		d.bots[i] = b
	} else {
		d.bots = append(d.bots, b)
	}
	s.notify()
}

func (s *State) UpsertProject(p protocol.Project) {
	d := &s.data
	if i := slices.IndexFunc(d.projects, func(x protocol.Project) bool { return x.ID == p.ID }); i >= 0 {
		d.projects[i] = p
		s.notify()
		return
	}
	d.projects = append(d.projects, p)
	s.notify()
}

func (s *State) SetMachineRuntimes(machineID string, runtimes []protocol.RuntimeProbe) {
	i := slices.IndexFunc(s.data.machines, func(m protocol.Machine) bool { return m.ID == machineID })
	if i < 0 {
		return
	}
	s.data.machines[i].Runtimes = slices.Clone(runtimes)
	s.notify()
}

func (s *State) ReloadSetup() {
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		bots, err := c.Bots(ctx)
		if err != nil {
			return nil, err
		}
		projects, err := c.Projects(ctx)
		if err != nil {
			return nil, err
		}
		machines, err := c.Machines(ctx)
		return func() {
			d := &s.data
			d.bots, d.projects, d.machines = bots, projects, machines
		}, err
	}, nil)
}
