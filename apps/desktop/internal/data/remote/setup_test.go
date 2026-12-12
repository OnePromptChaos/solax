package remote

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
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

func TestChatModelFollowsAgentSwitch(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{
			{ID: "a1", Name: "solax", Role: "super", Runtime: protocol.KindClaude, SessionID: "ses_1"},
			{ID: "a2", Name: "helper", Runtime: protocol.KindCodex, Model: "gpt-5.5"},
		}
		sv.snap.Chats = []protocol.Chat{{ID: "c1", SessionID: "ses_1"}}
		sv.events["ses_1"] = []protocol.Event{
			{Seq: 1, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionStarted, protocol.SessionInfo{Ref: protocol.SessionRef{Kind: protocol.KindClaude}, Model: "claude-opus-5-5"})}},
		}
	})
	s, l, _ := connected(t, sv)
	chat, _ := s.Chat("c1")
	l.until("Super Agent session", func() bool { return s.ChatModel(chat).Model == "claude-opus-5-5" })

	sv.with(func() {
		sv.snap.Agents = []protocol.Agent{
			{ID: "a1", Name: "solax", Runtime: protocol.KindClaude},
			{ID: "a2", Name: "helper", Role: "super", Runtime: protocol.KindCodex, Model: "gpt-5.5"},
		}
	})
	s.apply(protocol.Push{Event: "agents.changed"})
	l.until("switch", func() bool { a, _ := s.SuperAgent(); return a.ID == "a2" })
	if got, want := s.ChatModel(chat), (RuntimeModel{Runtime: protocol.KindCodex, Model: "gpt-5.5"}); got != want {
		t.Fatalf("ChatModel after the switch = %+v, want %+v: the Claude session belongs to the former agent", got, want)
	}

	sv.with(func() { sv.snap.Agents = sv.snap.Agents[:1] })
	s.apply(protocol.Push{Event: "agents.changed"})
	l.until("removal", func() bool { return len(s.Agents()) == 1 })
	if got := s.ChatModel(chat); got != (RuntimeModel{}) {
		t.Fatalf("ChatModel with no Super Agent = %+v, want zero", got)
	}
}
