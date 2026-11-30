package remote

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSetupPush(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{{ID: "a1", Name: "coder"}}
	})
	s, l, _ := connected(t, sv)
	if _, ok := s.SuperAgent(); ok {
		t.Fatal("found a Super Agent that is not there")
	}

	sv.with(func() {
		sv.snap.Agents = append(sv.snap.Agents, protocol.Agent{ID: "a2", Name: "solax", Role: "super"})
		sv.snap.Projects = []protocol.Project{{ID: "p1"}}
		sv.snap.Machines = []protocol.Machine{{ID: "m1"}}
	})
	for _, event := range []string{"agents.changed", "projects.changed", "machines.changed"} {
		s.apply(protocol.Push{Event: event})
	}
	l.until("setup reload", func() bool { return len(s.Agents()) == 2 })
	if a, ok := s.SuperAgent(); !ok || a.ID != "a2" || len(s.Projects()) != 1 || len(s.Machines()) != 1 {
		t.Fatalf("setup = %+v %+v %+v", s.Agents(), s.Projects(), s.Machines())
	}

	s.UpsertAgent(protocol.Agent{ID: "a1", Name: "coder", Instructions: "Be brief."})
	s.UpsertAgent(protocol.Agent{ID: "a3", Name: "writer"})
	if ag := s.Agents(); len(ag) != 3 || ag[0].Instructions != "Be brief." || ag[2].ID != "a3" {
		t.Fatalf("agents = %+v", ag)
	}

	s.UpsertProject(protocol.Project{ID: "p1", Name: "solax"})
	s.UpsertProject(protocol.Project{ID: "p2", Name: "app"})
	if ps := s.Projects(); len(ps) != 2 || ps[0].Name != "solax" || ps[1].ID != "p2" {
		t.Fatalf("projects = %+v", ps)
	}
}
