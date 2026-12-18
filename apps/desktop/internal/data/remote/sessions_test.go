package remote

import (
	"fmt"
	"slices"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

var (
	turnStart  = protocol.Running(protocol.CauseInput)
	turnEnd    = protocol.EndTurn("", nil)
	replyStart = protocol.MessageStart("a1")
	exit       = protocol.Lifecycle{Kind: protocol.LifecycleExited}.Update()
)

func ev(seq uint64, u acp.SessionUpdate) protocol.Event {
	e := protocol.NewEvent("", u)
	e.Seq = seq
	return e
}

func inSession(id string, e protocol.Event) protocol.Event {
	e.SessionID = acp.SessionID(id)
	return e
}

func chatEvent(id, msg string, seq uint64) protocol.Event {
	e := ev(seq, protocol.UserMessage(msg, "hi"))
	return inSession(protocol.PublicSessionID("chat", id), e)
}

func seqs(evs []protocol.Event) []uint64 {
	out := make([]uint64, len(evs))
	for i, e := range evs {
		out[i] = e.Seq
	}
	return out
}

func TestReplayAndLive(t *testing.T) {
	j := protocol.Task{ID: "t", SessionID: "runtime"}
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{j}
		sv.events["task/t"] = []protocol.Event{ev(1, protocol.UserMessage("u", "hi")), ev(2, replyStart)}
	})
	s, l, r := connected(t, sv)
	conn := sv.conn(t)
	release := sv.hold(acp.AgentMethodsSessionResume)
	defer release()
	s.TaskSession(j)
	s.TaskSession(j)
	if s.data.sessions["task/t"].loaded {
		t.Fatal("loaded before resume")
	}
	release()
	l.until("replay", func() bool { return s.data.sessions["task/t"].loaded })
	if n := sv.count(acp.AgentMethodsSessionResume); n != 1 {
		t.Fatalf("resume calls %d", n)
	}
	block := sv.hold("/v1/agents")
	defer block()
	s.Reload()
	for _, e := range []protocol.Event{
		ev(2, replyStart), ev(0, protocol.MessageChunk("a1", "Hel")), ev(0, protocol.MessageChunk("a1", "lo")), ev(3, protocol.AgentThought("a1", "thinking")),
	} {
		if err := conn.Notify(acp.ClientMethodsSessionUpdate, inSession("task/t", e)); err != nil {
			t.Fatal(err)
		}
	}
	l.until("held updates", func() bool { return len(s.data.held) == 4 })
	block()
	l.until("snapshot", func() bool { return !s.data.syncing })
	ses := s.TaskSession(j)
	if got := seqs(ses.Events); !slices.Equal(got, []uint64{1, 2, 3}) || ses.Live[1] != "Hello" {
		t.Fatalf("events %v live %+v", got, ses.Live)
	}
	if err := conn.Notify(acp.ClientMethodsSessionUpdate, inSession("task/t", ev(4, protocol.AgentMessage("a1", "Hello")))); err != nil {
		t.Fatal(err)
	}
	l.until("completion", func() bool { return len(s.TaskSession(j).Live) == 0 })
	if n := sv.count(acp.AgentMethodsSessionResume); n != 1 || len(r.errs) > 0 {
		t.Fatalf("extra resume or error: %d %v", n, r.errs)
	}
}

func TestSessionLiveEndsWithTurn(t *testing.T) {
	ses := &history{}
	ses.add(ev(1, turnStart))
	ses.add(ev(0, protocol.ThoughtChunk("r1", "hm")))
	ses.add(ev(2, turnEnd))
	if len(ses.live) != 0 {
		t.Fatalf("live after turn end = %+v, want empty", ses.live)
	}

	ses.add(ev(3, turnStart))
	ses.add(ev(0, protocol.MessageChunk("a1", "Hi")))
	ses.add(ev(2, turnEnd))
	if ses.streams()[len(ses.events)-1] != "Hi" {
		t.Fatalf("a stale turn end cleared live %+v", ses.live)
	}

	ses.add(ev(4, exit))
	if len(ses.live) != 0 {
		t.Fatalf("live after session exit = %+v, want empty", ses.live)
	}
}

func TestReplayDuringAStream(t *testing.T) {
	var before, after history
	before.add(ev(1, protocol.AgentMessage("a", "first")))
	before.add(ev(0, protocol.MessageChunk("b", "second")))
	after.keepLive(before)
	after.add(ev(1, protocol.AgentMessage("a", "first")))
	after.add(ev(0, acp.SessionUpdateReplayComplete{}))
	after.add(ev(0, turnStart))
	after.restoreStreams(before)
	if len(after.events) != 3 || after.streams()[2] != "second" {
		t.Fatalf("replay lost a live message: %+v", after)
	}
	after.add(ev(2, protocol.AgentMessage("b", "complete")))
	if len(after.events) != 3 || len(after.live) != 0 || protocol.Text(message(after.events[2].Update).Content.Or(nil)) != "complete" {
		t.Fatalf("the final message did not replace the stream: %+v", after)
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

	if got := s.SuperCommands(protocol.Chat{}); len(got) != 3 || got[0].Name != "new" {
		t.Fatalf("SuperCommands from probe = %+v, want 3 commands", got)
	}
	task := protocol.Task{ID: "tsk_1", AgentID: "a_wrk", Agent: "coder", SessionID: "ses_w"}
	if got := s.TaskCommands(task); len(got) != 2 || got[0].Name != "compact" || got[1].Name != "vim" {
		t.Fatalf("TaskCommands from probe = %+v, want compact and vim without super command", got)
	}

	ses := s.addSession("ses_w")
	ses.loaded = true
	ses.add(ev(1, command.Update([]command.Command{
		{Name: "new", Scope: command.ScopeSuper},
		{Name: "compact"},
		{Name: "skill:demo", Source: command.SourceSkill},
	})))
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

	want := RuntimeModel{Runtime: protocol.KindClaude, Model: "opus", Effort: "high", DefaultModel: "opus", DefaultEffort: "high"}
	if got := s.ChatModel(chat); got != want {
		t.Fatalf("ChatModel before the session reports = %+v, want %+v", got, want)
	}

	sup := s.addSession("ses_s")
	sup.loaded = true
	sup.add(ev(1, protocol.ModelOption("claude-opus-5-5")))
	sup.add(ev(2, protocol.Lifecycle{Kind: protocol.LifecycleStarted}.Update()))
	want.Model = "claude-opus-5-5"
	if got := s.ChatModel(chat); got != want {
		t.Fatalf("ChatModel after the session reports = %+v, want %+v", got, want)
	}

	sup.setEvents([]protocol.Event{
		ev(1, protocol.ModelOption("claude-opus-5-5")),
		ev(2, protocol.Lifecycle{Kind: protocol.LifecycleStarted, Ref: &protocol.SessionRef{Kind: protocol.KindClaude}}.Update()),
		ev(3, protocol.ModelOption("claude-sonnet-5-5")),
		ev(4, protocol.Lifecycle{Kind: protocol.LifecycleReset, Ref: &protocol.SessionRef{Kind: protocol.KindClaude}}.Update()),
	})
	if got := s.Session("ses_s").Model; got != "claude-sonnet-5-5" {
		t.Fatalf("reloaded session model = %q, want the latest one", got)
	}

	task := protocol.Task{ID: "tsk_1", AgentID: "a_wrk", Agent: "coder", SessionID: "ses_w"}
	if got, want := s.TaskModel(task), (RuntimeModel{Runtime: protocol.KindPi, Effort: "low", DefaultEffort: "low"}); got != want {
		t.Fatalf("TaskModel = %+v, want %+v", got, want)
	}
	gone := protocol.Task{ID: "tsk_2", Agent: "removed", SessionID: "ses_s"}
	if got, want := s.TaskModel(gone), (RuntimeModel{Runtime: protocol.KindClaude, Model: "claude-sonnet-5-5"}); got != want {
		t.Fatalf("TaskModel of a removed agent = %+v, want %+v", got, want)
	}

	s.data.machines = []protocol.Machine{{
		ID: "mac_1", Name: "mbp",
		Runtimes: []protocol.RuntimeProbe{
			{Kind: protocol.KindPi, OK: true, Models: []protocol.ModelInfo{{ID: "zai/glm-5.4", Provider: "magpie"}}},
			{Kind: protocol.KindClaude, OK: true, Models: []protocol.ModelInfo{{ID: "opus", Name: "Opus 5.5"}}},
		},
	}}
	s.data.agents[0].MachineID = "mac_1"
	s.data.agents[1].MachineID = "mac_1"
	if got := s.ChatModels(chat); len(got) != 1 || got[0].ID != "opus" {
		t.Fatalf("ChatModels = %+v", got)
	}
	if got := s.TaskModels(task); len(got) != 1 || got[0].ID != "zai/glm-5.4" {
		t.Fatalf("TaskModels = %+v", got)
	}
	if !s.CanConfigureChat(chat) {
		t.Fatalf("claude super agent should be live-configurable")
	}
	if !s.CanConfigureTask(task) {
		t.Fatalf("pi worker task should be live-configurable")
	}
	s.data.agents[0].Runtime = protocol.Kind("custom")
	if s.CanConfigureChat(chat) {
		t.Fatalf("unknown runtime should not be live-configurable")
	}
}

func TestMessagePatches(t *testing.T) {
	h := &history{}
	h.add(ev(1, protocol.UserMessage("same", "first")))
	h.add(ev(2, protocol.AgentMessage("same", "second")))
	h.add(ev(3, acp.SessionUpdateUserMessage{MessageID: "same"}))
	h.add(ev(4, protocol.AgentMessage("same", "replaced")))
	if len(h.events) != 2 || protocol.Text(h.events[0].Update.(acp.SessionUpdateUserMessage).Content.Or(nil)) != "first" || protocol.Text(h.events[1].Update.(acp.SessionUpdateAgentMessage).Content.Or(nil)) != "replaced" {
		t.Fatalf("incorrect message patches: %+v", h.events)
	}
	h.add(ev(5, acp.SessionUpdateUserMessage{MessageID: "same", Content: optional.Null[[]acp.ContentBlock]()}))
	if !h.events[0].Update.(acp.SessionUpdateUserMessage).Content.IsNull() {
		t.Fatal("null did not clear content")
	}
}

func TestRetractedMessageAndThoughtClearLiveStreams(t *testing.T) {
	h := &history{}
	// Case 1: provisional agent_message retracted by ClearAgentMessage on </think> split.
	h.add(ev(1, protocol.MessageStart("m1")))
	h.add(ev(0, protocol.MessageChunk("m1", "leaked thought")))
	if len(h.streams()) != 1 {
		t.Fatalf("streams before clear = %+v, want 1", h.streams())
	}
	h.add(ev(2, protocol.ClearAgentMessage("m1")))
	h.add(ev(3, protocol.AgentThought("m1", "leaked thought")))
	if len(h.streams()) != 0 {
		t.Fatalf("streams after ClearAgentMessage = %+v, want empty", h.streams())
	}
	if !h.events[0].Update.(acp.SessionUpdateAgentMessage).Content.IsNull() {
		t.Fatalf("cleared agent message retained content: %+v", h.events[0])
	}

	// Case 2: speculative agent_thought retracted by ClearAgentThought stays in place with null content.
	h.add(ev(4, protocol.ThoughtStart("m2")))
	h.add(ev(0, protocol.ThoughtChunk("m2", "plain answer")))
	h.add(ev(5, protocol.ClearAgentThought("m2")))
	h.add(ev(6, protocol.AgentMessage("m2", "plain answer")))
	if len(h.streams()) != 0 {
		t.Fatalf("streams after ClearAgentThought = %+v, want empty", h.streams())
	}
	thoughtCount := 0
	for _, e := range h.events {
		if th, ok := e.Update.(acp.SessionUpdateAgentThought); ok && th.MessageID == "m2" {
			thoughtCount++
			if !th.Content.IsNull() {
				t.Fatalf("cleared thought retained content: %+v", th)
			}
		}
	}
	if thoughtCount != 1 {
		t.Fatalf("cleared thought duplicated into %d events, want 1", thoughtCount)
	}
}

func TestRepositionedUserMessageMovesAfterPreviousReply(t *testing.T) {
	h := &history{}
	h.add(ev(1, protocol.UserMessage("m1", "Q1")))
	h.add(ev(2, protocol.UserMessage("m2", "Q2")))
	h.add(ev(3, protocol.AgentMessage("a1", "A1")))
	// Server re-emits m2 at consumption time after A1.
	h.add(ev(4, protocol.UserMessage("m2", "Q2")))
	h.add(ev(5, protocol.AgentMessage("a2", "A2")))

	var got []string
	for _, e := range h.events {
		switch u := e.Update.(type) {
		case acp.SessionUpdateUserMessage:
			if txt := protocol.Text(u.Content.Or(nil)); txt != "" {
				got = append(got, "user:"+txt)
			}
		case acp.SessionUpdateAgentMessage:
			if txt := protocol.Text(u.Content.Or(nil)); txt != "" {
				got = append(got, "agent:"+txt)
			}
		}
	}
	want := []string{"user:Q1", "agent:A1", "user:Q2", "agent:A2"}
	if !slices.Equal(got, want) {
		t.Fatalf("live history order = %q, want %q", got, want)
	}
	if ses := (Session{Events: h.events}); ses.MessageCount() != 4 {
		t.Fatalf("MessageCount = %d, want 4", ses.MessageCount())
	}
}

func TestSessionCap(t *testing.T) {
	s := New(newLoop(t).post)
	s.Seed(Snapshot{
		Agents: []protocol.Agent{{ID: "a0", Role: "super", SessionID: "sup"}},
		Tasks:  []protocol.Task{{ID: "t", State: "running", SessionID: "act"}},
	})
	s.addSession("sup")
	s.addSession("act")
	s.addSession("slow").queue.start()
	for i := range maxSessions - 3 {
		s.addSession(fmt.Sprintf("s%d", i))
	}
	has := func(id string) bool { return s.data.sessions[id] != nil }
	s.addSession("n1")
	if !has("sup") || !has("act") || !has("slow") || has("s0") || !has("n1") || len(s.data.sessions) != maxSessions {
		t.Fatalf("after first eviction %d sessions, s0 %v", len(s.data.sessions), has("s0"))
	}
	s.data.tick++
	s.data.sessions["s1"].used = s.data.tick
	s.addSession("n2")
	if !has("s1") || has("s2") || !has("n2") {
		t.Fatalf("eviction did not follow recency")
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
		sv.snap.Chats = []protocol.Chat{{ID: "c"}}
		sv.events["chat/c"] = []protocol.Event{chatEvent("c", "m1", 1), chatEvent("c", "m2", 2)}
		sv.inputs["ses_1"] = []protocol.PendingInput{
			{ID: "in_1", SessionID: "ses_1", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "super", Text: "focus BiuBot"},
		}
	})
	s, l, _ := connected(t, sv)

	if !s.SuperCanSteer() {
		t.Fatal("SuperCanSteer = false, want true for codex")
	}
	if s.TaskCanSteer(protocol.Task{ID: "t1", AgentID: "a_wrk", SessionID: "ses_1"}) {
		t.Fatal("TaskCanSteer = true, want false for claude probe without steer")
	}

	j := protocol.Task{ID: "t1", SessionID: "ses_1"}
	l.until("session inputs loaded", func() bool { return len(s.TaskSession(j).Inputs) > 0 })
	if got := s.TaskSession(j).Inputs; len(got) != 1 || got[0].ID != "in_1" || got[0].Author != "super" {
		t.Fatalf("loaded inputs = %+v, want in_1 from super", got)
	}

	s.apply(push(t, "session.inputs", protocol.SessionInputsNote{
		SessionID: "ses_1",
		Inputs:    []protocol.PendingInput{{ID: "in_1", SessionID: "ses_1", Mode: protocol.ModeSteer, State: protocol.InputSteering, Author: "super", Text: "focus BiuBot"}},
	}))
	if got := s.TaskSession(j).Inputs; len(got) != 1 || got[0].State != protocol.InputSteering {
		t.Fatalf("pushed inputs = %+v, want steering", got)
	}

	ch, _ := s.Chat("c")
	l.until("messages loaded", func() bool { return s.ChatSession(ch).MessageCount() == 2 })
	s.update(inSession("chat/c", ev(0, acp.SessionUpdateUserMessage{MessageID: "m2", Content: optional.Null[[]acp.ContentBlock]()})))
	if ses := s.ChatSession(ch); ses.MessageCount() != 1 || message(ses.Events[0].Update).MessageID != "m1" {
		t.Fatalf("messages after delete = %+v, want only m1", ses.Events)
	}
}

func TestChatMessagesLoadPerChat(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Chats = []protocol.Chat{{ID: "c1", SessionID: "ses_1"}, {ID: "c2", SessionID: "ses_2"}}
		sv.events["chat/c1"] = []protocol.Event{chatEvent("c1", "m1", 1), chatEvent("c1", "m3", 3), ev(0, turnStart)}
		sv.events["chat/c2"] = []protocol.Event{chatEvent("c2", "m2", 2)}
	})
	s, l, _ := connected(t, sv)
	if len(s.data.sessions) > 0 {
		t.Fatal("loaded messages before opening a chat")
	}
	c1, _ := s.Chat("c1")
	c2, _ := s.Chat("c2")
	l.until("chat c1", func() bool { return s.ChatSession(c1).MessageCount() == 2 })
	if got := s.CachedChatMessageCount(c1); got != 2 {
		t.Fatalf("cached message count for c1 = %d, want 2", got)
	}
	if got := s.CachedChatMessageCount(c2); got != 0 {
		t.Fatalf("cached message count for c2 = %d, want 0", got)
	}
	if s.data.sessions["chat/c2"] != nil {
		t.Fatal("opening c1 loaded c2")
	}
	if ch, _ := s.Chat("c1"); !ch.Busy {
		t.Fatal("active chat reported as idle")
	}
	s.update(inSession("chat/c1", ev(0, turnEnd)))
	if ch, _ := s.Chat("c1"); ch.Busy {
		t.Fatal("finished chat reported as busy")
	}
	s.update(chatEvent("c1", "m4", 4))
	s.update(chatEvent("c1", "m4", 4))
	l.until("chat c2", func() bool { return s.ChatSession(c2).MessageCount() == 1 })
	ses := s.ChatSession(c1)
	if ses.MessageCount() != 3 || message(ses.Events[0].Update).MessageID != "m1" || message(ses.Events[1].Update).MessageID != "m3" || message(ses.Events[len(ses.Events)-1].Update).MessageID != "m4" {
		t.Fatalf("chat c1 = %+v", ses.Events)
	}
	s.update(inSession("chat/c1", ev(5, acp.SessionUpdateUserMessage{MessageID: "m3", Content: optional.Null[[]acp.ContentBlock]()})))
	if ses := s.ChatSession(c1); ses.MessageCount() != 2 || !message(ses.Events[1].Update).Content.IsNull() {
		t.Fatalf("deleted message retained: %+v", ses.Events)
	}
}

func TestServerWithoutChats(t *testing.T) {
	sv := newServer(t, func(sv *server) {

		sv.snap.Agents = []protocol.Agent{{ID: "a_sup", Name: "solax", Role: "super", SessionID: "ses_s"}}
	})
	s, _, _ := connected(t, sv)
	if !s.Loaded() || s.Conn().Err != nil {
		t.Fatalf("loaded %v conn %+v, want a loaded server without chats", s.Loaded(), s.Conn())
	}
	if ch, ok := s.DefaultChat(); !ok || ch.ID != "c_default" || ch.SessionID != "ses_s" {
		t.Fatalf("default chat = %+v, %v", ch, ok)
	}
	sv.with(func() {
		if len(sv.setup) != 1 || !sv.setup[0].Default || sv.setup[0].Kind != "chat" {
			t.Errorf("expected a default session request, got %+v", sv.setup)
		}
	})
}

func TestCreateChatOnce(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Agents = []protocol.Agent{{ID: "a_sup", Role: "super", SessionID: "ses_s"}}
	})
	s, l, _ := connected(t, sv)
	before := sv.count(acp.AgentMethodsSessionNew)
	release := sv.hold(acp.AgentMethodsSessionNew)
	var created []string
	s.CreateChat(func(c protocol.Chat) { created = append(created, c.ID) })
	s.CreateChat(func(c protocol.Chat) { created = append(created, c.ID) })
	release()
	l.until("chat created", func() bool { return !s.CreatingChat() })
	if n := sv.count(acp.AgentMethodsSessionNew) - before; n != 1 || !slices.Equal(created, []string{"c_new"}) {
		t.Fatalf("requests %d, created %v; want one chat", n, created)
	}
	if chats := s.Chats(); len(chats) != 2 {
		t.Fatalf("chats = %+v, want default and new chat", chats)
	}
}

func TestMessageAndChildPatches(t *testing.T) {
	var h history
	var meta, patch acp.Meta
	_ = meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "task", ID: "t", RootID: "chat/c"})
	_ = meta.Set("example.com/temp", 1)
	_ = patch.Set("example.com/temp", nil)
	h.add(ev(0, acp.SessionUpdateSubagentUpdate{
		SessionID: "child", Title: optional.Of("coder"), Meta: optional.Of(meta),
		State: optional.Of(protocol.ChildState(protocol.TaskRunning, "")),
	}))
	h.add(ev(0, acp.SessionUpdateSubagentUpdate{
		SessionID: "child", Meta: optional.Of(patch), State: optional.Null[acp.StateUpdate](),
	}))
	sub := h.events[0].Update.(acp.SessionUpdateSubagentUpdate)
	if len(h.events) != 1 || sub.Title.Or("") != "coder" || !sub.State.IsNull() || len(sub.Meta.Or(nil)) != 1 {
		t.Fatalf("subagent patch = %+v", sub)
	}
	h.add(ev(1, acp.SessionUpdateSessionMessage{
		MessageID: "same", SenderSessionID: optional.Of(acp.SessionID("child")),
		SenderMessageID: optional.Of(acp.MessageID("out")), Meta: optional.Of(meta),
		Content: optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: "a"}}),
	}))
	h.add(ev(0, protocol.AgentMessage("same", "reply")))
	h.add(ev(0, acp.SessionUpdateSessionMessageChunk{MessageID: "same", Content: acp.ContentBlockText{Text: "b"}}))
	h.add(ev(0, protocol.MessageChunk("same", " more")))
	h.add(ev(2, acp.SessionUpdateSessionMessage{
		MessageID: "same", SenderMessageID: optional.Null[acp.MessageID](),
		RecipientSessionID: optional.Of(acp.SessionID("chat/c")), Meta: optional.Of(patch),
	}))
	m := h.events[1].Update.(acp.SessionUpdateSessionMessage)
	if len(h.events) != 3 || m.SenderSessionID.Or("") != "child" || m.RecipientSessionID.Or("") != "chat/c" ||
		!m.SenderMessageID.IsNull() || len(m.Meta.Or(nil)) != 1 || protocol.Text(m.Content.Or(nil)) != "a" ||
		h.streams()[1] != "b" || h.streams()[2] != " more" {
		t.Fatalf("incorrect message patch or interleaved chunks: %+v %+v", m, h.streams())
	}
	h.add(ev(0, acp.SessionUpdateSessionMessage{MessageID: "same", Content: optional.Null[[]acp.ContentBlock](), Meta: optional.Null[acp.Meta]()}))
	m = h.events[1].Update.(acp.SessionUpdateSessionMessage)
	if !m.Content.IsNull() || !m.Meta.IsNull() || len(h.live) != 1 || h.streams()[2] != " more" {
		t.Fatalf("null patch cleared the wrong stream: %+v %+v", m, h.streams())
	}
	h.add(ev(0, acp.SessionUpdateReplayComplete{}))
	h.add(ev(0, protocol.Failed("error", nil)))
	if _, ok := protocol.StateOf(h.events[3].Update).(acp.StateUpdateIdle); !ok || h.upTo != 2 || len(h.live) != 0 {
		t.Fatalf("lost the current state: %+v", h)
	}
}
