package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMultiChatIsolation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a',
		agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"},
		agentDef{Name: "coder", Runtime: protocol.KindClaude},
	)

	c1, err := service.CreateChat(ctx, e.human, "")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := service.CreateChat(ctx, e.human, "Second topic")
	if err != nil {
		t.Fatal(err)
	}
	if c1.ID == c2.ID || c1.SessionID == c2.SessionID {
		t.Fatalf("chats not isolated: c1=%+v c2=%+v", c1, c2)
	}

	if _, err := promptChat(ctx, e.human, c1.ID, "hello first chat", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := promptChat(ctx, e.human, c2.ID, "hello second chat", ""); err != nil {
		t.Fatal(err)
	}

	m1, err := model.Read.ListChatMessages(ctx, e.owner.ID, c1.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := model.Read.ListChatMessages(ctx, e.owner.ID, c2.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(m1) != 1 || m1[0].Text != "hello first chat" {
		t.Fatalf("chat 1 messages = %+v, want [hello first chat]", m1)
	}
	if len(m2) != 1 || m2[0].Text != "hello second chat" {
		t.Fatalf("chat 2 messages = %+v, want [hello second chat]", m2)
	}

	if ch, err := model.Read.GetOwnedChat(ctx, e.owner.ID, c1.ID); err != nil || ch.Title != "hello first chat" {
		t.Fatalf("stored chat = %+v, %v", ch, err)
	}
	ses, err := model.Read.GetSession(ctx, c2.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := model.Read.GetAgent(ctx, ses.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	reply := protocol.NewEvent("turn", protocol.AgentMessage("agent-reply", "reply in chat 2"))
	reply.SessionID, reply.Seq = acp.SessionID(c2.SessionID), 1
	if err := service.SessionEvent(ctx, ag.MachineID, reply); err != nil {
		t.Fatal(err)
	}
	m2, err = model.Read.ListChatMessages(ctx, e.owner.ID, c2.ID, 0, 100)
	if err != nil || len(m2) != 2 || m2[1].Text != "reply in chat 2" {
		t.Fatalf("chat 2 messages after reply = %+v, %v", m2, err)
	}
}

func TestChatResultsFollowNewSuperAgent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a',
		agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"},
		agentDef{Name: "planner", Runtime: protocol.KindClaude},
		agentDef{Name: "coder", Runtime: protocol.KindClaude},
	)
	ids := agentIDs(t, e)
	chat, err := service.CreateChat(ctx, e.human, "")
	if err != nil {
		t.Fatal(err)
	}
	super := model.Actor{Kind: model.AuthorSuper, ID: ids["router"], OwnerID: e.owner.ID, SessionID: chat.SessionID}
	j, err := dispatchTask(ctx, super, "coder", "", "fix the login bug")
	if err != nil {
		t.Fatal(err)
	}
	if j.ChatID != chat.ID {
		t.Fatalf("task chat = %q, want %q", j.ChatID, chat.ID)
	}

	yes := true
	if _, err := service.UpdateAgent(ctx, e.human, "planner", service.AgentPatch{Super: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := service.CloseACPRuntime(ctx, e.human, protocol.PublicSessionID("task", j.ID)); err != nil {
		t.Fatal(err)
	}

	got, err := model.Read.GetChat(ctx, chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	ses, err := model.Read.GetSession(ctx, got.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if ses.AgentID != ids["planner"] {
		t.Fatalf("chat session agent = %q, want the new Super Agent %q", ses.AgentID, ids["planner"])
	}
	pending, err := model.Read.ListPendingInputs(ctx, ses.ID)
	if err != nil || len(pending) != 1 || pending[0].Mode != protocol.ModeNote {
		t.Fatalf("new session inputs = %+v, %v; want one note", pending, err)
	}
	old, err := model.Read.ListPendingInputs(ctx, chat.SessionID)
	if err != nil || len(old) != 0 {
		t.Fatalf("old session inputs = %+v, %v; want none", old, err)
	}
}

func TestChatTitleFitsRenameLimit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
	long := strings.Repeat("é", 100)
	if _, err := promptChat(ctx, e.human, "", long, ""); err != nil {
		t.Fatal(err)
	}
	chat, err := service.DefaultSuperChat(ctx, e.human)
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(chat.Title)); n != 60 {
		t.Fatalf("title has %d runes, want 60", n)
	}
	if _, err := service.RenameChat(ctx, e.human, chat.ID, chat.Title); err != nil {
		t.Fatalf("rename to the auto title: %v", err)
	}
}

func TestInterruptUnknownChat(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
	if err := service.InterruptSuperChat(ctx, e.human, ""); err != nil {
		t.Fatalf("interrupt with no chat: %v", err)
	}
	is(t, service.InterruptSuperChat(ctx, e.human, "cht_missing"), errs.ErrNotFound)
}

func TestChatSessionIsUnique(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
	c, err := service.CreateChat(ctx, e.human, "")
	if err != nil {
		t.Fatal(err)
	}
	err = model.Atomic(ctx, func(tx *model.Queries) error {
		return tx.CreateChat(ctx, model.CreateChatParams{ID: "cht_dup", OwnerID: e.owner.ID, SessionID: c.SessionID})
	})
	if err == nil {
		t.Fatal("two chats share one session")
	}
}

func agentIDs(t *testing.T, e *env) map[string]string {
	t.Helper()
	ags, err := service.Agents(context.Background(), e.human)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, a := range ags {
		out[a.Name] = a.ID
	}
	return out
}

func TestChatEventsAfterSequence(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
	c1, err := service.CreateChat(ctx, e.human, "")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := service.CreateChat(ctx, e.human, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"one", "two", "three"} {
		if _, err := promptChat(ctx, e.human, c1.ID, text, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := promptChat(ctx, e.human, c2.ID, "other "+text, ""); err != nil {
			t.Fatal(err)
		}
	}
	got, err := model.Read.ListPublicEvents(ctx, e.owner.ID, protocol.PublicSessionID("chat", c1.ID), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || protocol.Text(got[0].Payload.Event.Update.(acp.SessionUpdateUserMessage).Content.Or(nil)) != "two" || protocol.Text(got[1].Payload.Event.Update.(acp.SessionUpdateUserMessage).Content.Or(nil)) != "three" {
		t.Fatalf("latest = %+v, want [two three]", got)
	}
}

func TestStopUnqueuesChat(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*env, model.Chat) {
		e := newEnv(t)
		e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
		chat, err := service.CreateChat(ctx, e.human, "")
		if err != nil {
			t.Fatal(err)
		}
		return e, chat
	}
	stop := func(t *testing.T, e *env, chat model.Chat) []model.Input {
		t.Helper()
		if err := service.InterruptSuperChat(ctx, e.human, chat.ID); err != nil {
			t.Fatal(err)
		}
		msgs, err := model.Read.ListChatMessages(ctx, e.owner.ID, chat.ID, 0, 100)
		if err != nil || len(msgs) != 0 {
			t.Fatalf("messages = %+v, %v; want the stopped message removed", msgs, err)
		}
		pending, err := model.Read.ListPendingInputs(ctx, chat.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		return pending
	}
	claim := func(t *testing.T) service.Delivery {
		t.Helper()
		ds, err := service.PendingDeliveries(ctx)
		if err != nil || len(ds) != 1 {
			t.Fatalf("deliveries = %+v, %v", ds, err)
		}
		if ok, err := service.Claim(ctx, ds[0]); !ok || err != nil {
			t.Fatalf("Claim = %v, %v", ok, err)
		}
		return ds[0]
	}

	t.Run("claimed while the session starts", func(t *testing.T) {
		e, chat := setup(t)
		stub(t, &service.Online, func(string) bool { return true })
		if _, err := promptChat(ctx, e.human, chat.ID, "hello", ""); err != nil {
			t.Fatal(err)
		}
		d := claim(t)
		if pending := stop(t, e, chat); len(pending) != 0 {
			t.Fatalf("pending = %+v, want none", pending)
		}
		if held, err := service.Held(ctx, d); held || err != nil {
			t.Fatalf("Held = %v, %v; want false", held, err)
		}
		if stopped, err := service.Delivered(ctx, d); !stopped || err != nil {
			t.Fatalf("Delivered = %v, %v; want stopped", stopped, err)
		}
	})

	t.Run("live session on an offline machine", func(t *testing.T) {
		e, chat := setup(t)
		ses, err := model.Read.GetSession(ctx, chat.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		ses.Live, ses.State = true, protocol.SessionIdle
		if err := model.Write.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			t.Fatal(err)
		}
		if _, err := promptChat(ctx, e.human, chat.ID, "hello", ""); err != nil {
			t.Fatal(err)
		}
		if pending := stop(t, e, chat); len(pending) != 0 {
			t.Fatalf("pending = %+v, want none", pending)
		}
	})

	t.Run("system follow-up becomes a note", func(t *testing.T) {
		e, chat := setup(t)
		stub(t, &service.Online, func(string) bool { return true })
		now := e.clock.now()
		if err := model.Write.AddInput(ctx, model.AddInputParams{
			ID: model.NewIDAt(model.PrefixInput, now), SessionID: chat.SessionID, Mode: protocol.ModeFollowUp,
			Text: "task t1 finished", System: true, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		claim(t)
		pending := stop(t, e, chat)
		if len(pending) != 1 || pending[0].Mode != protocol.ModeNote || pending[0].Batch != "" {
			t.Fatalf("pending = %+v, want one unclaimed note", pending)
		}
		if current, err := service.DefaultSuperChat(ctx, e.human); err != nil || current.Queued {
			t.Fatalf("queued chat: %+v, %v", current, err)
		}
		if _, err := promptChat(ctx, e.human, chat.ID, "next", ""); err != nil {
			t.Fatal(err)
		}
		d := claim(t)
		if d.Input.Text() != "next" || !strings.Contains(strings.Join(d.Input.Reminders, "\n"), "task t1 finished") {
			t.Fatalf("input = %+v, want the next message with the note as context", d.Input)
		}
	})
}

func TestChatPushWhenSessionStops(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
	chat, err := service.CreateChat(ctx, e.human, "")
	if err != nil {
		t.Fatal(err)
	}
	var pushed []protocol.Chat
	stub(t, &service.Publish, func(_ context.Context, _, event string, payload any) {
		if event == service.PushChat {
			pushed = append(pushed, payload.(protocol.Chat))
		}
	})
	for _, c := range []struct {
		name string
		stop func() error
	}{
		{"session lost", func() error { return service.SessionLost(ctx, chat.SessionID) }},
		{"machine reconnects without the session", func() error {
			return service.MachineConnected(ctx, m.ID, protocol.MachineInfo{MachineID: m.ID})
		}},
	} {
		ses, err := model.Read.GetSession(ctx, chat.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		ses.Live, ses.State = true, protocol.SessionBusy
		if err := model.Write.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			t.Fatal(err)
		}
		pushed = nil
		if err := c.stop(); err != nil {
			t.Fatal(err)
		}
		if len(pushed) != 1 || pushed[0].ID != chat.ID || pushed[0].Busy {
			t.Fatalf("%s: chat pushes = %+v, want one push of the idle chat", c.name, pushed)
		}
	}
}

func TestChatListMatchesSingleChatActivity(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.machine(t, "mac", 'a', agentDef{Name: "router", Runtime: protocol.KindClaude, Role: "super"})
	c, err := service.CreateChat(ctx, e.human, "test")
	if err != nil {
		t.Fatal(err)
	}
	ses, err := model.Read.GetSession(ctx, c.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	check := func(busy, queued bool) {
		t.Helper()
		row, err := model.Read.GetPublicSession(ctx, e.owner.ID, protocol.PublicSessionID("chat", c.ID))
		if err != nil {
			t.Fatal(err)
		}
		one, err := service.DefaultSuperChat(ctx, e.human)
		if err != nil || row.Busy != busy || row.Queued != queued || one.Busy != busy || one.Queued != queued {
			t.Fatalf("single = %+v, %v, list = %+v, want busy %v queued %v", one, err, row, busy, queued)
		}
	}
	check(false, false)
	if err := model.Write.AddInput(ctx, model.AddInputParams{ID: "in_one", SessionID: ses.ID, Mode: protocol.ModeFollowUp}); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	if err := model.Write.MarkInputsSent(ctx, []string{"in_one"}); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	ses.Live, ses.State = true, protocol.SessionIdle
	if err := model.Write.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	if err := model.Write.MarkInputsConsumed(ctx, []string{"in_one"}); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	ses.State = protocol.SessionBusy
	if err := model.Write.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	if err := model.Write.BindChatSession(ctx, "ses_missing", c.ID); err != nil {
		t.Fatal(err)
	}
	check(false, false)
}
