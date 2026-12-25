package remote

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSetupPush(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Bots = []protocol.Bot{{ID: "b1", Name: "coder"}}
	})
	s, l, _ := connected(t, sv)
	if len(s.Chats()) != 0 {
		t.Fatal("bot setup created a chat")
	}

	sv.with(func() {
		sv.snap.Bots = append(sv.snap.Bots, protocol.Bot{ID: "b2", Name: "reviewer"})
		sv.snap.Projects = []protocol.Project{{ID: "p1"}}
		sv.snap.Machines = []protocol.Machine{{ID: "m1"}}
	})
	for _, event := range []string{"bots.changed", "projects.changed", "machines.changed"} {
		s.apply(protocol.Push{Event: event})
	}
	l.until("setup reload", func() bool { return len(s.Bots()) == 2 })
	if b, ok := s.BotByID("b2"); !ok || b.Name != "reviewer" || len(s.Chats()) != 0 || len(s.Projects()) != 1 || len(s.Machines()) != 1 {
		t.Fatalf("setup = %+v %+v %+v", s.Bots(), s.Projects(), s.Machines())
	}

	s.UpsertBot(protocol.Bot{ID: "b1", Name: "coder", Instructions: "Be brief."})
	s.UpsertBot(protocol.Bot{ID: "b3", Name: "writer"})
	if bs := s.Bots(); len(bs) != 3 || bs[0].Instructions != "Be brief." || bs[2].ID != "b3" {
		t.Fatalf("bots = %+v", bs)
	}

	s.UpsertProject(protocol.Project{ID: "p1", Name: "solax"})
	s.UpsertProject(protocol.Project{ID: "p2", Name: "app"})
	if ps := s.Projects(); len(ps) != 2 || ps[0].Name != "solax" || ps[1].ID != "p2" {
		t.Fatalf("projects = %+v", ps)
	}
}

func TestArchiveSurvivesBotRemoval(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Bots = []protocol.Bot{
			{ID: "b1", Name: "solax", Runtime: protocol.KindClaude, SessionID: "ses_1"},
			{ID: "b2", Name: "helper", Runtime: protocol.KindCodex, Model: "gpt-5.5"},
		}
		sv.snap.Chats = []protocol.Chat{{ID: "c1", SessionID: "ses_1"}}
		sv.events["chat/c1"] = []protocol.Event{
			ev(1, protocol.ModelOption("claude-opus-5-5")),
			ev(2, protocol.Lifecycle{Kind: protocol.LifecycleStarted, Ref: &protocol.SessionRef{Kind: protocol.KindClaude}}.Update()),
		}
	})
	s, l, _ := connected(t, sv)
	chat, _ := s.Chat("c1")
	l.until("archive metadata", func() bool { return s.ChatSession(chat).Model == "claude-opus-5-5" })
	sv.with(func() { sv.snap.Bots = nil })
	s.apply(protocol.Push{Event: "bots.changed"})
	l.until("removal", func() bool { return len(s.Bots()) == 0 })
	if got, ok := s.Chat("c1"); !ok || s.ChatSession(got).Model != "claude-opus-5-5" {
		t.Fatalf("archive lost its original session after removing bots: %+v", got)
	}
}

func TestProjectLabel(t *testing.T) {
	s := New(func(fn func()) { fn() })
	p1 := protocol.Project{ID: "prj_1", Name: "solax", MachineID: "m1", Machine: "mac"}
	p2 := protocol.Project{ID: "prj_2", Name: "solax", MachineID: "m2", Machine: "dgx"}
	p3 := protocol.Project{ID: "prj_3", Name: "unique", MachineID: "m1", Machine: "mac"}
	s.Seed(Snapshot{Projects: []protocol.Project{p1, p2, p3}})

	if got := s.ProjectLabel(p3); got != "unique" {
		t.Fatalf("ProjectLabel(unique) = %q, want unique", got)
	}
	if got := s.ProjectLabel(p1); got != "solax · mac" {
		t.Fatalf("ProjectLabel(p1) = %q, want solax · mac", got)
	}
	if got := s.ProjectLabel(p2); got != "solax · dgx" {
		t.Fatalf("ProjectLabel(p2) = %q, want solax · dgx", got)
	}
}
