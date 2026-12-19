package remote

import (
	"context"
	"slices"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *State) Agents() []protocol.Agent { return s.data.agents }

func (s *State) AgentByID(id string) (protocol.Agent, bool) {
	for _, a := range s.data.agents {
		if a.ID == id && id != "" {
			return a, true
		}
	}
	return protocol.Agent{}, false
}

func (s *State) AgentByName(name string) (protocol.Agent, bool) {
	var match protocol.Agent
	for _, a := range s.data.agents {
		if a.Name != name {
			continue
		}
		if match.Name != "" {
			return protocol.Agent{}, false
		}
		match = a
	}
	return match, match.Name != ""
}

func (s *State) TaskAgent(j protocol.Task) (protocol.Agent, bool) {
	if j.AgentID != "" {
		return s.AgentByID(j.AgentID)
	}
	return s.AgentByName(j.Agent)
}

func (s *State) AgentLabel(a protocol.Agent) string {
	label := a.Name
	for _, other := range s.data.agents {
		if other.ID != a.ID && other.Name == a.Name {
			if other.Machine == a.Machine {
				return a.Name + " · " + a.MachineID
			}
			label = a.Name + " · " + a.Machine
		}
	}
	return label
}

func (s *State) Projects() []protocol.Project { return s.data.projects }

func (s *State) Machines() []protocol.Machine { return s.data.machines }

func (s *State) SuperAgent() (protocol.Agent, bool) {
	i := slices.IndexFunc(s.data.agents, func(a protocol.Agent) bool { return a.Role == "super" })
	if i < 0 {
		return protocol.Agent{}, false
	}
	return s.data.agents[i], true
}

func (s *State) UpsertAgent(a protocol.Agent) {
	d := &s.data
	if i := slices.IndexFunc(d.agents, func(x protocol.Agent) bool { return x.ID == a.ID }); i >= 0 {
		d.agents[i] = a
	} else {
		d.agents = append(d.agents, a)
	}
	s.normalizeChats()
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

func (s *State) ReloadSetup() {
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		agents, err := c.Agents(ctx)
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
			d.agents, d.projects, d.machines = agents, projects, machines
			s.normalizeChats()
		}, err
	}, nil)
}
