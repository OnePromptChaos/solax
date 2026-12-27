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
	block := sv.hold("/v1/bots")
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

func TestTaskCommands(t *testing.T) {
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
	s.data.bots = []protocol.Bot{
		{ID: "b_sup", Name: "solax", Runtime: protocol.KindClaude, MachineID: "mac_1"},
		{ID: "b_wrk", Name: "coder", Runtime: protocol.KindClaude, MachineID: "mac_1"},
	}

	task := protocol.Task{ID: "tsk_1", TargetKind: protocol.TargetBot, BotID: "b_wrk", Bot: "coder", SessionID: "ses_w"}
	if got := s.TaskCommands(task); len(got) != 2 || got[0].Name != "compact" || got[1].Name != "vim" {
		t.Fatalf("TaskCommands from probe = %+v, want compact and vim without super command", got)
	}
	direct := protocol.Task{ID: "tsk_2", TargetKind: protocol.TargetDirect, MachineID: "mac_1", Runtime: protocol.KindClaude, SessionID: "ses_d"}
	if got := s.TaskCommands(direct); len(got) != 2 || got[0].Name != "compact" {
		t.Fatalf("direct TaskCommands from probe = %+v", got)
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

func TestSessionAndTaskModel(t *testing.T) {
	s := New(func(fn func()) { fn() })
	s.data.bots = []protocol.Bot{
		{ID: "b_sup", Name: "solax", Runtime: protocol.KindClaude, Model: "opus", Effort: "high", SessionID: "ses_s"},
		{ID: "b_wrk", Name: "coder", Runtime: protocol.KindPi, Effort: "low"},
	}
	primary := protocol.Task{ID: "main", TargetKind: protocol.TargetBot, BotID: "b_sup", SessionID: "ses_s"}

	want := protocol.RuntimeModel{Runtime: protocol.KindClaude, Model: "opus", Effort: "high", DefaultModel: "opus", DefaultEffort: "high"}
	if got := s.TaskModel(primary); got != want {
		t.Fatalf("TaskModel before the session reports = %+v, want %+v", got, want)
	}

	sup := s.addSession("ses_s")
	sup.loaded = true
	sup.add(ev(1, protocol.ModelOption("claude-opus-5-5")))
	sup.add(ev(2, protocol.Lifecycle{Kind: protocol.LifecycleStarted}.Update()))
	want.Model = "claude-opus-5-5"
	if got := s.TaskModel(primary); got != want {
		t.Fatalf("TaskModel after the session reports = %+v, want %+v", got, want)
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

	task := protocol.Task{ID: "tsk_1", TargetKind: protocol.TargetBot, BotID: "b_wrk", Bot: "coder", SessionID: "ses_w"}
	if got, want := s.TaskModel(task), (protocol.RuntimeModel{Runtime: protocol.KindPi, Effort: "low", DefaultEffort: "low"}); got != want {
		t.Fatalf("TaskModel = %+v, want %+v", got, want)
	}
	gone := protocol.Task{ID: "tsk_2", TargetKind: protocol.TargetBot, Bot: "removed", SessionID: "ses_s"}
	if got, want := s.TaskModel(gone), (protocol.RuntimeModel{Runtime: protocol.KindClaude, Model: "claude-sonnet-5-5"}); got != want {
		t.Fatalf("TaskModel of a removed bot = %+v, want %+v", got, want)
	}

	s.data.machines = []protocol.Machine{{
		ID: "mac_1", Name: "mbp",
		Runtimes: []protocol.RuntimeProbe{
			{Kind: protocol.KindPi, OK: true, Models: []protocol.ModelInfo{{ID: "zai/glm-5.4", Provider: "magpie"}}},
			{Kind: protocol.KindClaude, OK: true, Models: []protocol.ModelInfo{{ID: "opus", Name: "Opus 5.5"}}},
		},
	}}
	s.data.bots[0].MachineID = "mac_1"
	s.data.bots[1].MachineID = "mac_1"
	if got := s.TaskModels(primary); len(got) != 1 || got[0].ID != "opus" {
		t.Fatalf("TaskModels = %+v", got)
	}
	if got := s.TaskModels(task); len(got) != 1 || got[0].ID != "zai/glm-5.4" {
		t.Fatalf("TaskModels = %+v", got)
	}
	direct := protocol.Task{ID: "tsk_d", TargetKind: protocol.TargetDirect, MachineID: "mac_1", Runtime: protocol.KindClaude}
	if got := s.TaskModels(direct); len(got) != 1 || got[0].ID != "opus" {
		t.Fatalf("direct TaskModels = %+v", got)
	}
	if !s.CanConfigureTask(primary) || !s.CanConfigureTask(direct) {
		t.Fatalf("claude project session should be live-configurable")
	}
	if !s.CanConfigureTask(task) {
		t.Fatalf("pi worker task should be live-configurable")
	}
	s.data.bots[0].Runtime = protocol.Kind("custom")
	if !s.CanConfigureTask(primary) {
		t.Fatalf("custom runtime should be live-configurable")
	}
	s.data.bots[0].Runtime = ""
	if s.CanConfigureTask(primary) {
		t.Fatalf("empty runtime should not be live-configurable")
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
		Tasks: []protocol.Task{{ID: "t", State: "running", SessionID: "act"}},
	})
	s.addSession("idle")
	s.addSession("act")
	s.addSession("slow").queue.start()
	for i := range maxSessions - 3 {
		s.addSession(fmt.Sprintf("s%d", i))
	}
	has := func(id string) bool { return s.data.sessions[id] != nil }
	s.addSession("n1")
	if has("idle") || !has("act") || !has("slow") || !has("s0") || !has("n1") || len(s.data.sessions) != maxSessions {
		t.Fatalf("after first eviction %d sessions, s0 %v", len(s.data.sessions), has("s0"))
	}
	s.data.tick++
	s.data.sessions["s1"].used = s.data.tick
	s.addSession("n2")
	if !has("s1") || has("s0") || !has("n2") {
		t.Fatalf("eviction did not follow recency")
	}
}

func TestSessionInputsSyncAndMessageDelete(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Bots = []protocol.Bot{
			{ID: "b_sup", Name: "solax", Runtime: protocol.KindCodex, MachineID: "mac_1", SessionID: "ses_s"},
			{ID: "b_wrk", Name: "coder", Runtime: protocol.KindClaude, MachineID: "mac_1"},
		}
		sv.snap.Machines = []protocol.Machine{{
			ID: "mac_1", Name: "mac",
			Runtimes: []protocol.RuntimeProbe{
				{Kind: protocol.KindCodex, OK: true, Caps: protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeSteer: true}}},
				{Kind: protocol.KindClaude, OK: true, Caps: protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeFollowUp: true}}},
			},
		}}
		sv.events["task/t1"] = []protocol.Event{
			inSession("task/t1", ev(1, protocol.UserMessage("m1", "msg m1"))),
			inSession("task/t1", ev(2, protocol.UserMessage("m2", "msg m2"))),
		}
		sv.inputs["ses_1"] = []protocol.PendingInput{
			{ID: "in_1", SessionID: "ses_1", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "delegate", Text: "focus BiuBot"},
		}
	})
	s, l, _ := connected(t, sv)

	if !s.TaskCanSteer(protocol.Task{TargetKind: protocol.TargetBot, BotID: "b_sup"}) {
		t.Fatal("TaskCanSteer = false, want true for codex")
	}
	if !s.TaskCanSteer(protocol.Task{TargetKind: protocol.TargetDirect, MachineID: "mac_1", Runtime: protocol.KindCodex}) {
		t.Fatal("direct codex TaskCanSteer = false, want true")
	}
	if s.TaskCanSteer(protocol.Task{ID: "t1", TargetKind: protocol.TargetBot, BotID: "b_wrk", SessionID: "ses_1"}) {
		t.Fatal("TaskCanSteer = true, want false for claude probe without steer")
	}

	j := protocol.Task{ID: "t1", SessionID: "ses_1"}
	l.until("session inputs loaded", func() bool { return len(s.TaskSession(j).Inputs) > 0 })
	if got := s.TaskSession(j).Inputs; len(got) != 1 || got[0].ID != "in_1" || got[0].Author != "delegate" {
		t.Fatalf("loaded inputs = %+v, want in_1 from delegate", got)
	}

	s.apply(push(t, "session.inputs", protocol.SessionInputsNote{
		SessionID: "ses_1",
		Inputs:    []protocol.PendingInput{{ID: "in_1", SessionID: "ses_1", Mode: protocol.ModeSteer, State: protocol.InputSteering, Author: "delegate", Text: "focus BiuBot"}},
	}))
	if got := s.TaskSession(j).Inputs; len(got) != 1 || got[0].State != protocol.InputSteering {
		t.Fatalf("pushed inputs = %+v, want steering", got)
	}

	l.until("messages loaded", func() bool { return s.TaskSession(j).MessageCount() == 2 })
	s.update(inSession("task/t1", ev(0, acp.SessionUpdateUserMessage{MessageID: "m2", Content: optional.Null[[]acp.ContentBlock]()})))
	if ses := s.TaskSession(j); ses.MessageCount() != 1 || message(ses.Events[0].Update).MessageID != "m1" {
		t.Fatalf("messages after delete = %+v, want only m1", ses.Events)
	}
}

func TestTaskMessagesLoadPerTask(t *testing.T) {
	t1 := protocol.Task{ID: "t1", SessionID: "ses_1"}
	t2 := protocol.Task{ID: "t2", SessionID: "ses_2"}
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{t1, t2}
		sv.events["task/t1"] = []protocol.Event{
			inSession("task/t1", ev(1, protocol.UserMessage("m1", "m1"))),
			inSession("task/t1", ev(3, protocol.UserMessage("m3", "m3"))),
			ev(0, turnStart),
		}
		sv.events["task/t2"] = []protocol.Event{
			inSession("task/t2", ev(2, protocol.UserMessage("m2", "m2"))),
		}
	})
	s, l, _ := connected(t, sv)
	if len(s.data.sessions) > 0 {
		t.Fatal("loaded messages before opening a task")
	}
	l.until("task t1", func() bool { return s.TaskSession(t1).MessageCount() == 2 })
	if got := s.Session("task/t1").MessageCount(); got != 2 {
		t.Fatalf("cached message count for t1 = %d, want 2", got)
	}
	if got := s.Session("task/t2").MessageCount(); got != 0 {
		t.Fatalf("cached message count for t2 = %d, want 0", got)
	}
	if s.data.sessions["task/t2"] != nil {
		t.Fatal("opening t1 loaded t2")
	}
	s.update(inSession("task/t1", ev(0, turnEnd)))
	s.update(inSession("task/t1", ev(4, protocol.UserMessage("m4", "m4"))))
	s.update(inSession("task/t1", ev(4, protocol.UserMessage("m4", "m4"))))
	l.until("task t2", func() bool { return s.TaskSession(t2).MessageCount() == 1 })
	ses := s.TaskSession(t1)
	if ses.MessageCount() != 3 || message(ses.Events[0].Update).MessageID != "m1" || message(ses.Events[1].Update).MessageID != "m3" || message(ses.Events[len(ses.Events)-1].Update).MessageID != "m4" {
		t.Fatalf("task t1 = %+v", ses.Events)
	}
	s.update(inSession("task/t1", ev(5, acp.SessionUpdateUserMessage{MessageID: "m3", Content: optional.Null[[]acp.ContentBlock]()})))
	if ses := s.TaskSession(t1); ses.MessageCount() != 2 || !message(ses.Events[1].Update).Content.IsNull() {
		t.Fatalf("deleted message retained: %+v", ses.Events)
	}
}

func TestServerWithoutSessions(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Bots = []protocol.Bot{{ID: "b_sup", Name: "solax", SessionID: "ses_s"}}
	})
	s, _, _ := connected(t, sv)
	if !s.Loaded() || s.Conn().Err != nil {
		t.Fatalf("loaded %v conn %+v, want a loaded server without sessions", s.Loaded(), s.Conn())
	}
	if sv.count(acp.AgentMethodsSessionNew) != 0 {
		t.Fatalf("empty server created a default session")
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

func TestSetTaskConfigReflectsReconciledServerOptions(t *testing.T) {
	models := []protocol.ModelInfo{
		{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "high", Default: true},
		{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
	}
	task := protocol.Task{
		ID: "tsk_cfg", TargetKind: protocol.TargetBot, BotID: "b_agy", MachineID: "mac_1",
		Runtime: protocol.KindAgy, SessionID: "ses_cfg", State: protocol.TaskRunning,
	}
	sv := newServer(t, func(sv *server) {
		sv.snap.Machines = []protocol.Machine{{
			ID: "mac_1", Name: "mbp",
			Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindAgy, OK: true, Models: models}},
		}}
		sv.snap.Bots = []protocol.Bot{{
			ID: "b_agy", Name: "architect", MachineID: "mac_1", Runtime: protocol.KindAgy,
			Model: "gemini-4-neon", Effort: "xhigh",
		}}
		sv.snap.Tasks = []protocol.Task{task}
		sv.setConfig = func(req acp.SetSessionConfigOptionRequestID) ([]acp.SessionConfigOption, error) {
			switch string(req.Value) {
			case "claude-opus-5-5":
				return protocol.SessionConfigState{
					Runtime:        protocol.KindAgy,
					Models:         models,
					Model:          "claude-opus-5-5",
					Effort:         "low",
					DefaultModel:   "gemini-4-neon",
					DefaultEffort:  "high",
					ModelOverride:  true,
					EffortOverride: false,
				}.Options(), nil
			case "gemini-pro-orchestrator-neon":
				return protocol.SessionConfigState{
					Runtime:        protocol.KindAgy,
					Models:         models,
					Model:          "gemini-pro-orchestrator-neon",
					Effort:         "",
					DefaultModel:   "gemini-4-neon",
					DefaultEffort:  "",
					ModelOverride:  true,
					EffortOverride: false,
				}.Options(), nil
			default:
				return nil, fmt.Errorf("unexpected value %q", req.Value)
			}
		}
	})
	s, l, r := connected(t, sv)

	done := 0
	s.SetTaskConfig(task, protocol.ConfigModel, "claude-opus-5-5", func(err error) {
		if err != nil {
			t.Errorf("SetTaskConfig(claude-opus-5-5): %v", err)
		}
		done++
	})
	l.until("reconciled narrower effort", func() bool { return done == 1 })
	got := s.TaskModel(task)
	want := protocol.RuntimeModel{
		Runtime:        protocol.KindAgy,
		Model:          "claude-opus-5-5",
		Effort:         "low",
		DefaultModel:   "gemini-4-neon",
		DefaultEffort:  "high",
		ModelOverride:  true,
		EffortOverride: false,
	}
	if got != want {
		t.Fatalf("TaskModel after narrower model = %+v, want %+v", got, want)
	}

	s.SetTaskConfig(task, protocol.ConfigModel, "gemini-pro-orchestrator-neon", func(err error) {
		if err != nil {
			t.Errorf("SetTaskConfig(orchestrator): %v", err)
		}
		done++
	})
	l.until("cleared effort for NoEffort model", func() bool { return done == 2 })
	got = s.TaskModel(task)
	want = protocol.RuntimeModel{
		Runtime:        protocol.KindAgy,
		Model:          "gemini-pro-orchestrator-neon",
		Effort:         "",
		DefaultModel:   "gemini-4-neon",
		DefaultEffort:  "",
		ModelOverride:  true,
		EffortOverride: false,
	}
	if got != want || len(r.errs) != 0 {
		t.Fatalf("TaskModel after NoEffort model = %+v, want %+v, errs=%v", got, want, r.errs)
	}

	s.data.machines[0].Runtimes[0].Models = nil
	if gotNoModels := s.TaskModel(task); gotNoModels != want {
		t.Fatalf("TaskModel without local probe models = %+v, want %+v", gotNoModels, want)
	}
}
