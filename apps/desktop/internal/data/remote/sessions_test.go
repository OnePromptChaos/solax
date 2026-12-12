package remote

import (
	"fmt"
	"slices"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func ev(seq uint64, typ protocol.EventType) protocol.Event {
	e := protocol.Event{Seq: seq}
	switch typ {
	case protocol.TurnStarted:
		e.Update = protocol.Running(protocol.CauseInput)
	case protocol.TurnCompleted:
		e.Update = protocol.Idle(protocol.Turn{Status: protocol.TurnOK})
	case protocol.ItemStarted:
		e.Update = protocol.StartItem(protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage})
	default:
		e.Update = protocol.Lifecycle(typ, protocol.SessionInfo{})
	}
	return e
}

func done(seq uint64, item string) protocol.Event {
	return protocol.Event{Seq: seq, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.FinishItem(protocol.Item{ID: item, Kind: protocol.ItemAgentMessage})}}
}

func note(id string, e protocol.Event) protocol.SessionEventNote {
	return protocol.SessionEventNote{SessionID: id, Event: e}
}

func seqs(evs []protocol.Event) []uint64 {
	out := make([]uint64, len(evs))
	for i, e := range evs {
		out[i] = e.Seq
	}
	return out
}

func TestSessionPushes(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{{ID: "a0", Role: "super", SessionID: "ses_s"}}
		sv.events["ses_1"] = []protocol.Event{ev(1, protocol.TurnStarted), ev(2, protocol.ItemStarted)}
		sv.events["ses_s"] = []protocol.Event{ev(1, protocol.TurnStarted), ev(2, protocol.ItemStarted)}
	})
	s, l, _ := connected(t, sv)

	s.sessionEvent(note("ses_x", ev(1, protocol.TurnStarted)))
	s.sessionEvent(note("ses_x", protocol.MessageChunk("", "a1", "Hi")))
	if s.data.sessions["ses_x"] != nil {
		t.Fatal("a push for an unopened session made an entry")
	}

	release := sv.hold("/v1/sessions/ses_1/events")
	s.Session("ses_1")
	s.Session("ses_1")
	s.sessionEvent(note("ses_1", ev(2, protocol.ItemStarted)))
	s.sessionEvent(note("ses_1", ev(3, protocol.ItemStarted)))
	s.sessionEvent(note("ses_1", protocol.MessageChunk("", "a1", "Hel")))
	s.sessionEvent(note("ses_1", protocol.MessageChunk("", "a1", "lo")))
	release()
	l.until("session load", func() bool { return s.data.sessions["ses_1"].loaded })
	ses := s.Session("ses_1")
	if got := seqs(ses.Events); !slices.Equal(got, []uint64{1, 2, 3}) || ses.Live["a1"].Text != "Hello" {
		t.Fatalf("events %v live %+v", got, ses.Live)
	}
	if n := sv.count("/v1/sessions/ses_1/events"); n != 1 {
		t.Fatalf("loads = %d, want 1", n)
	}

	s.sessionEvent(note("ses_s", ev(3, protocol.ItemStarted)))
	if x := s.data.sessions["ses_s"]; x == nil || len(x.events) != 1 || x.loaded {
		t.Fatal("a push for the Super Agent session did not wait in a new entry")
	}
	s.Session("ses_s")
	l.until("Super Agent session", func() bool { return s.data.sessions["ses_s"].loaded })
	if got := seqs(s.Session("ses_s").Events); !slices.Equal(got, []uint64{1, 2, 3}) {
		t.Fatalf("Super Agent events = %v", got)
	}
}

func TestSessionLiveEndsWithTurn(t *testing.T) {
	ses := &session{live: map[string]Live{}}
	ses.add(ev(1, protocol.TurnStarted))
	ses.add(protocol.ThoughtChunk("", "r1", "hm"))
	ses.add(ev(2, protocol.TurnCompleted))
	if len(ses.live) != 0 {
		t.Fatalf("live after turn end = %+v, want empty", ses.live)
	}

	ses.add(ev(3, protocol.TurnStarted))
	ses.add(protocol.MessageChunk("", "a1", "Hi"))
	ses.add(ev(2, protocol.TurnCompleted))
	if ses.live["a1"].Text != "Hi" {
		t.Fatalf("a stale turn end cleared live %+v", ses.live)
	}

	ses.add(ev(4, protocol.SessionExitedEvent))
	if len(ses.live) != 0 {
		t.Fatalf("live after session exit = %+v, want empty", ses.live)
	}
}

func TestSuperAndTaskCommands(t *testing.T) {
	s := New(func(fn func()) { fn() })
	probeCmds := []command.Command{
		{Name: "new", Scope: command.ScopeSuper},
		{Name: "compact"},
		{Name: "vim", Unsupported: command.UnsupportedTerminal},
	}
	s.data.machines = []protocol.Machine{{
		ID: "mac_1", Name: "mac",
		Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, OK: true, Commands: probeCmds}},
	}}
	s.data.agents = []protocol.Agent{
		{ID: "a_sup", Name: "solax", Role: "super", Runtime: protocol.KindClaude, MachineID: "mac_1"},
		{ID: "a_wrk", Name: "coder", Runtime: protocol.KindClaude, MachineID: "mac_1"},
	}

	if got := s.SuperCommands(""); len(got) != 3 || got[0].Name != "new" {
		t.Fatalf("SuperCommands from probe = %+v, want 3 commands", got)
	}
	task := protocol.Task{ID: "tsk_1", AgentID: "a_wrk", Agent: "coder", SessionID: "ses_w"}
	if got := s.TaskCommands(task); len(got) != 2 || got[0].Name != "compact" || got[1].Name != "vim" {
		t.Fatalf("TaskCommands from probe = %+v, want compact and vim without super command", got)
	}

	ses := s.addSession("ses_w")
	ses.loaded = true
	ses.add(protocol.Event{Seq: 1, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionUpdated, protocol.SessionInfo{
		Commands: []command.Command{
			{Name: "new", Scope: command.ScopeSuper},
			{Name: "compact"},
			{Name: "skill:demo", Source: command.SourceSkill},
		},
	})}})
	if got := s.TaskCommands(task); len(got) != 2 || got[1].Name != "skill:demo" {
		t.Fatalf("TaskCommands from live session = %+v, want compact and skill:demo", got)
	}
}

func TestChatAndTaskModel(t *testing.T) {
	s := New(func(fn func()) { fn() })
	s.data.agents = []protocol.Agent{
		{ID: "a_sup", Name: "solax", Role: "super", Runtime: protocol.KindClaude, Model: "opus", Effort: "high", SessionID: "ses_s"},
		{ID: "a_wrk", Name: "coder", Runtime: protocol.KindPi, Options: map[string]any{"thinking": "low"}},
	}
	chat := protocol.Chat{ID: "c1", SessionID: "ses_s"}

	want := RuntimeModel{Runtime: protocol.KindClaude, Model: "opus", Effort: "high"}
	if got := s.ChatModel(chat); got != want {
		t.Fatalf("ChatModel before the session reports = %+v, want %+v", got, want)
	}

	sup := s.addSession("ses_s")
	sup.loaded = true
	sup.add(protocol.Event{Seq: 1, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionStarted, protocol.SessionInfo{Model: "claude-opus-5-5"})}})
	sup.add(protocol.Event{Seq: 2, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionUpdated, protocol.SessionInfo{})}})
	want.Model = "claude-opus-5-5"
	if got := s.ChatModel(chat); got != want {
		t.Fatalf("ChatModel after the session reports = %+v, want %+v", got, want)
	}

	sup.setEvents([]protocol.Event{
		{Seq: 1, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionStarted, protocol.SessionInfo{Ref: protocol.SessionRef{Kind: protocol.KindClaude}, Model: "claude-opus-5-5"})}},
		{Seq: 2, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionReset, protocol.SessionInfo{Ref: protocol.SessionRef{Kind: protocol.KindClaude}, Model: "claude-sonnet-5-5"})}},
		{Seq: 3, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.Lifecycle(protocol.SessionUpdated, protocol.SessionInfo{})}},
	})
	if got := s.Session("ses_s").Model; got != "claude-sonnet-5-5" {
		t.Fatalf("reloaded session model = %q, want the latest one", got)
	}

	task := protocol.Task{ID: "tsk_1", AgentID: "a_wrk", Agent: "coder", SessionID: "ses_w"}
	if got, want := s.TaskModel(task), (RuntimeModel{Runtime: protocol.KindPi, Effort: "low"}); got != want {
		t.Fatalf("TaskModel = %+v, want %+v", got, want)
	}
	gone := protocol.Task{ID: "tsk_2", Agent: "removed", SessionID: "ses_s"}
	if got, want := s.TaskModel(gone), (RuntimeModel{Runtime: protocol.KindClaude, Model: "claude-sonnet-5-5"}); got != want {
		t.Fatalf("TaskModel of a removed agent = %+v, want %+v", got, want)
	}
}

func TestSessionReload(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.events["ses_1"] = []protocol.Event{ev(1, protocol.TurnStarted), ev(2, protocol.ItemStarted)}
	})
	s, l, _ := connected(t, sv)
	add := func(evs ...protocol.Event) {
		sv.with(func() { sv.events["ses_1"] = append(sv.events["ses_1"], evs...) })
	}
	reload := func(what string) Session {
		t.Helper()
		s.Reload()
		l.until("resync", func() bool { return !s.data.syncing })
		s.Session("ses_1")
		l.until(what, func() bool { return !s.data.sessions["ses_1"].loading })
		return s.Session("ses_1")
	}

	s.Session("ses_1")
	l.until("load", func() bool { return s.data.sessions["ses_1"].loaded })
	s.sessionEvent(note("ses_1", protocol.MessageChunk("", "a1", "Hi")))
	s.sessionEvent(note("ses_1", protocol.ThoughtChunk("", "r1", "hmm")))

	add(done(3, "a1"))
	ses := reload("item completed")
	if got := seqs(ses.Events); !slices.Equal(got, []uint64{1, 2, 3}) || len(ses.Live) != 1 || ses.Live["r1"].Text != "hmm" {
		t.Fatalf("events %v live %+v", got, ses.Live)
	}

	add(ev(4, protocol.TurnCompleted), ev(5, protocol.TurnStarted))
	ses = reload("new turn")
	if len(ses.Live) != 1 {
		t.Fatalf("a new turn dropped live text: %+v", ses.Live)
	}

	add(ev(6, protocol.TurnCompleted))
	ses = reload("turn end")
	if got := seqs(ses.Events); !slices.Equal(got, []uint64{1, 2, 3, 4, 5, 6}) || len(ses.Live) != 0 {
		t.Fatalf("events %v live %+v", got, ses.Live)
	}

	sv.with(func() { sv.afters = nil })
	add(ev(7, protocol.TurnStarted), ev(8, protocol.ItemStarted))
	s.Reload()
	s.push(push(t, "session.event", note("ses_1", ev(8, protocol.ItemStarted))))
	l.until("resync", func() bool { return !s.data.syncing })
	if got := seqs(s.data.sessions["ses_1"].events); !slices.Equal(got, []uint64{1, 2, 3, 4, 5, 6, 8}) {
		t.Fatalf("events before the reload = %v", got)
	}
	s.Session("ses_1")
	l.until("gap", func() bool { return !s.data.sessions["ses_1"].loading })
	if got := seqs(s.Session("ses_1").Events); !slices.Equal(got, []uint64{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Fatalf("events after the reload = %v", got)
	}
	sv.with(func() {
		if !slices.Equal(sv.afters, []string{"6"}) {
			t.Errorf("after = %q, want [6]", sv.afters)
		}
	})
}

func TestSessionCap(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{{ID: "a0", Role: "super", SessionID: "sup"}}
		sv.snap.Tasks = []protocol.Task{{ID: "t1", State: "running", SessionID: "act"}}
	})
	s, l, _ := connected(t, sv)
	release := sv.hold("/v1/sessions/slow/events")
	defer release()

	ids := []string{"sup", "act", "slow"}
	for i := range maxSessions - len(ids) {
		ids = append(ids, fmt.Sprintf("s%d", i))
	}
	for _, id := range ids {
		s.Session(id)
	}
	loading := func() int {
		n := 0
		for _, ses := range s.data.sessions {
			if ses.loading {
				n++
			}
		}
		return n
	}
	l.until("loads", func() bool { return loading() == 1 })

	has := func(id string) bool { return s.data.sessions[id] != nil }
	s.Session("n1")
	if !has("sup") || !has("act") || !has("slow") || has("s0") || !has("n1") || len(s.data.sessions) != maxSessions {
		t.Fatalf("after the first eviction: %d sessions, s0 %v", len(s.data.sessions), has("s0"))
	}
	s.Session("s1")
	s.Session("n2")
	if !has("s1") || has("s2") || !has("n2") {
		t.Fatalf("eviction did not follow recency: s1 %v s2 %v", has("s1"), has("s2"))
	}
}

func TestSessionInputsSyncAndMessageDelete(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{
			{ID: "a_sup", Name: "solax", Role: "super", Runtime: protocol.KindCodex, MachineID: "mac_1", SessionID: "ses_s"},
			{ID: "a_wrk", Name: "coder", Runtime: protocol.KindClaude, MachineID: "mac_1"},
		}
		sv.snap.Machines = []protocol.Machine{{
			ID: "mac_1", Name: "mac",
			Runtimes: []protocol.RuntimeProbe{
				{Kind: protocol.KindCodex, OK: true, Caps: protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeSteer: true}}},
				{Kind: protocol.KindClaude, OK: true, Caps: protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeFollowUp: true}}},
			},
		}}
		sv.snap.Messages = []protocol.Message{
			{ID: "m1", Seq: 1, Author: protocol.Author{Kind: "human"}, Text: "hi"},
			{ID: "m2", Seq: 2, Author: protocol.Author{Kind: "human"}, Text: "queued"},
		}
		sv.inputs["ses_1"] = []protocol.PendingInput{
			{ID: "in_1", SessionID: "ses_1", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "super", Text: "focus BiuBot"},
		}
	})
	s, l, _ := connected(t, sv)

	ch, _ := s.DefaultChat()
	if !s.SuperCanSteer(ch.SessionID) {
		t.Fatal("SuperCanSteer = false, want true for codex")
	}
	if s.TaskCanSteer(protocol.Task{ID: "t1", AgentID: "a_wrk", SessionID: "ses_1"}) {
		t.Fatal("TaskCanSteer = true, want false for claude probe without steer")
	}

	s.Session("ses_1")
	l.until("session inputs loaded", func() bool { return s.data.sessions["ses_1"].loaded })
	if got := s.Session("ses_1").Inputs; len(got) != 1 || got[0].ID != "in_1" || got[0].Author != "super" {
		t.Fatalf("loaded inputs = %+v, want in_1 from super", got)
	}

	s.apply(push(t, "session.inputs", protocol.SessionInputsNote{
		SessionID: "ses_1",
		Inputs:    []protocol.PendingInput{{ID: "in_1", SessionID: "ses_1", Mode: protocol.ModeSteer, State: protocol.InputSteering, Author: "super", Text: "focus BiuBot"}},
	}))
	if got := s.Session("ses_1").Inputs; len(got) != 1 || got[0].State != protocol.InputSteering {
		t.Fatalf("pushed inputs = %+v, want steering", got)
	}

	s.MessagesInChat("")
	l.until("messages loaded", func() bool { return len(s.MessagesInChat("")) == 2 })
	s.apply(push(t, "super.message.deleted", protocol.MessageDeleted{ID: "m2"}))
	if msgs := s.MessagesInChat(""); len(msgs) != 1 || msgs[0].ID != "m1" {
		t.Fatalf("messages after delete = %+v, want only m1", msgs)
	}
}

func TestPlaceholderBusySyncOnLoad(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.noChats = true
		sv.snap.Agents = []protocol.Agent{{ID: "a_sup", Name: "solax", Role: "super", SessionID: "ses_s"}}
		sv.events["ses_s"] = []protocol.Event{ev(1, protocol.TurnStarted), ev(2, protocol.ItemStarted)}
	})
	s, l, _ := connected(t, sv)
	busy := func() bool { ch, _ := s.DefaultChat(); return ch.Busy }
	if busy() {
		t.Fatal("placeholder chat busy before session load")
	}

	s.Session("ses_s")
	l.until("super session loaded", func() bool { return s.data.sessions["ses_s"].loaded })
	if !busy() {
		t.Fatal("placeholder chat idle after loading an active turn, want busy")
	}

	sv.with(func() { sv.events["ses_s"] = append(sv.events["ses_s"], ev(3, protocol.TurnCompleted)) })
	s.Reload()
	l.until("resync", func() bool { return !s.data.syncing })
	s.Session("ses_s")
	l.until("super session reloaded", func() bool { return !s.data.sessions["ses_s"].loading })
	if busy() {
		t.Fatal("placeholder chat busy after TurnCompleted reload, want idle")
	}
}

func TestChatMessagesLoadPerChat(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{{ID: "a_sup", Name: "solax", Role: "super"}}
		sv.snap.Chats = []protocol.Chat{{ID: "c1", SessionID: "ses_1"}, {ID: "c2", SessionID: "ses_2"}}
		sv.snap.Messages = []protocol.Message{
			{ID: "m1", ChatID: "c1", Seq: 1}, {ID: "m2", ChatID: "c2", Seq: 2}, {ID: "m3", ChatID: "c1", Seq: 3},
		}
	})
	s, l, _ := connected(t, sv)
	if len(s.data.logs) != 0 {
		t.Fatalf("messages loaded before a chat was opened: %v", s.data.logs)
	}
	s.apply(push(t, "super.message", protocol.Message{ID: "m4", ChatID: "c1", Seq: 4}))
	s.MessagesInChat("c1")
	l.until("chat c1 loaded", func() bool { return s.data.logs["c1"].loaded })
	ids := func(chat string) []string {
		var out []string
		for _, m := range s.MessagesInChat(chat) {
			out = append(out, m.ID)
		}
		return out
	}
	if got := ids("c1"); !slices.Equal(got, []string{"m1", "m3", "m4"}) {
		t.Fatalf("chat c1 = %v, want [m1 m3 m4]", got)
	}
	if s.data.logs["c2"] != nil {
		t.Fatal("opening chat c1 loaded chat c2")
	}
	s.MessagesInChat("c2")
	l.until("chat c2 loaded", func() bool { return s.data.logs["c2"].loaded })
	if got := ids("c2"); !slices.Equal(got, []string{"m2"}) {
		t.Fatalf("chat c2 = %v, want [m2]", got)
	}

	sv.with(func() {
		sv.snap.Messages = []protocol.Message{{ID: "m1", ChatID: "c1", Seq: 1}, {ID: "m4", ChatID: "c1", Seq: 4}}
	})
	s.data.markDirty()
	release := sv.hold("/v1/super/messages")
	s.MessagesInChat("c1")
	s.apply(push(t, "super.message", protocol.Message{ID: "m5", ChatID: "c1", Seq: 5}))
	release()
	l.until("chat c1 reloaded", func() bool { return s.data.logs["c1"].inSync() })
	if got := ids("c1"); !slices.Equal(got, []string{"m1", "m4", "m5"}) {
		t.Fatalf("chat c1 after reload = %v, want [m1 m4 m5]: the page replaces old messages and keeps newer pushes", got)
	}
}

func TestServerWithoutChats(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.noChats = true
		sv.snap.Agents = []protocol.Agent{{ID: "a_sup", Name: "solax", Role: "super", SessionID: "ses_s"}}
	})
	s, _, _ := connected(t, sv)
	if !s.Loaded() || s.Conn().Err != nil {
		t.Fatalf("loaded %v conn %+v, want a loaded server without chats", s.Loaded(), s.Conn())
	}
	if ch, ok := s.DefaultChat(); !ok || ch.ID != "" || ch.SessionID != "ses_s" {
		t.Fatalf("placeholder chat = %+v, %v", ch, ok)
	}
	s.UpsertChat(protocol.Chat{ID: "c1", SessionID: "ses_s"})
	if chats := s.Chats(); len(chats) != 1 || chats[0].ID != "c1" {
		t.Fatalf("chats = %+v, want only c1 after a real chat", chats)
	}
}

func TestCreateChatOnce(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{{ID: "a_sup", Role: "super", SessionID: "ses_s"}}
	})
	s, l, _ := connected(t, sv)
	before := sv.count("/v1/super/chats")
	release := sv.hold("/v1/super/chats")
	var created []string
	s.CreateChat(func(c protocol.Chat) { created = append(created, c.ID) })
	s.CreateChat(func(c protocol.Chat) { created = append(created, c.ID) })
	release()
	l.until("chat created", func() bool { return !s.CreatingChat() })
	if n := sv.count("/v1/super/chats") - before; n != 1 || !slices.Equal(created, []string{"c_new"}) {
		t.Fatalf("requests %d, created %v; want one chat", n, created)
	}
	if chats := s.Chats(); len(chats) != 1 || chats[0].ID != "c_new" {
		t.Fatalf("chats = %+v, want only c_new", chats)
	}
}
