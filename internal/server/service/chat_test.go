package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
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

	if _, err := service.SendToSuperChat(ctx, e.human, c1.ID, "hello first chat", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SendToSuperChat(ctx, e.human, c2.ID, "hello second chat", ""); err != nil {
		t.Fatal(err)
	}

	m1, err := service.SuperMessages(ctx, e.human, c1.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := service.SuperMessages(ctx, e.human, c2.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(m1) != 1 || m1[0].Text != "hello first chat" {
		t.Fatalf("chat 1 messages = %+v, want [hello first chat]", m1)
	}
	if len(m2) != 1 || m2[0].Text != "hello second chat" {
		t.Fatalf("chat 2 messages = %+v, want [hello second chat]", m2)
	}

	chats, err := service.SuperChats(ctx, e.human)
	if err != nil {
		t.Fatal(err)
	}
	var gotTitle string
	for _, c := range chats {
		if c.ID == c1.ID {
			gotTitle = c.Title
		}
	}
	if gotTitle != "hello first chat" {
		t.Fatalf("c1 auto title = %q, want %q", gotTitle, "hello first chat")
	}

	superInC2 := model.Actor{Kind: model.AuthorSuper, ID: "agt_router", OwnerID: e.owner.ID, SessionID: c2.SessionID}
	if _, err := service.SuperReply(ctx, superInC2, "reply in chat 2"); err != nil {
		t.Fatal(err)
	}
	m2, err = service.SuperMessages(ctx, e.human, c2.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(m2) != 2 || m2[1].Text != "reply in chat 2" {
		t.Fatalf("chat 2 messages after reply = %+v", m2)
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
	j, err := service.Dispatch(ctx, super, "coder", "", "fix the login bug")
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
	if _, err := service.CancelTask(ctx, e.human, j.ID); err != nil {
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
	if _, err := service.SendToSuper(ctx, e.human, long); err != nil {
		t.Fatal(err)
	}
	chats, err := service.SuperChats(ctx, e.human)
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
	if n := len([]rune(chats[0].Title)); n != 60 {
		t.Fatalf("title has %d runes, want 60", n)
	}
	if _, err := service.RenameChat(ctx, e.human, chats[0].ID, chats[0].Title); err != nil {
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

func TestLatestChatMessages(t *testing.T) {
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
		if _, err := service.SendToSuperChat(ctx, e.human, c1.ID, text, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := service.SendToSuperChat(ctx, e.human, c2.ID, "other "+text, ""); err != nil {
			t.Fatal(err)
		}
	}
	got, err := service.LatestSuperMessages(ctx, e.human, c1.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "two" || got[1].Text != "three" {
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
		msgs, err := service.SuperMessages(ctx, e.human, chat.ID, 0, 100)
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
		if _, err := service.SendToSuperChat(ctx, e.human, chat.ID, "hello", ""); err != nil {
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
		if _, err := service.SendToSuperChat(ctx, e.human, chat.ID, "hello", ""); err != nil {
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
		chats, err := service.SuperChats(ctx, e.human)
		if err != nil || len(chats) != 1 || chats[0].Queued {
			t.Fatalf("chats = %+v, %v; want one chat that is not queued", chats, err)
		}
		if _, err := service.SendToSuperChat(ctx, e.human, chat.ID, "next", ""); err != nil {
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
		list, err := service.SuperChats(ctx, e.human)
		if err != nil || len(list) != 1 {
			t.Fatalf("chat list = %+v, %v", list, err)
		}
		one, err := service.DefaultSuperChat(ctx, e.human)
		if err != nil || one != list[0] || one.Busy != busy || one.Queued != queued {
			t.Fatalf("single = %+v, %v, list = %+v, want busy %v queued %v", one, err, list[0], busy, queued)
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
