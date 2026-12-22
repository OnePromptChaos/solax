package service_test

import (
	"context"
	"slices"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRetiredChatCreation(t *testing.T) {
	e := newEnv(t)
	for _, setup := range []protocol.ACPSetup{{}, {Kind: "chat"}, {Kind: "chat", Default: true}} {
		_, err := service.NewACPSession(t.Context(), e.human, setup)
		is(t, err, errs.ErrInvalid)
	}
}

func botIDs(t *testing.T, e *env) map[string]string {
	t.Helper()
	ags, err := service.Bots(context.Background(), e.human)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, a := range ags {
		out[a.Name] = a.ID
	}
	return out
}

func TestQueuedAndSteeredPromptsKeepConversationOrder(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a',
		botDef{Name: "router", Runtime: protocol.KindPi},
		botDef{Name: "coder", Runtime: protocol.KindPi},
	)

	emit := func(sesID string, seq *uint64, u acp.SessionUpdate) {
		t.Helper()
		*seq++
		ev := protocol.NewEvent("turn", u)
		ev.SessionID, ev.Seq, ev.At = acp.SessionID(sesID), *seq, e.clock.now()
		if err := service.SessionEvent(ctx, m.ID, ev); err != nil {
			t.Fatalf("SessionEvent(%d, %T): %v", *seq, u, err)
		}
	}
	transcriptTexts := func(publicID string) []string {
		t.Helper()
		rows, err := model.Read.ListPublicEvents(ctx, e.owner.ID, publicID, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, row := range rows {
			switch u := row.Payload.Event.Update.(type) {
			case acp.SessionUpdateUserMessage:
				if txt := protocol.Text(u.Content.Or(nil)); txt != "" {
					out = append(out, "user:"+txt)
				}
			case acp.SessionUpdateAgentMessage:
				if txt := protocol.Text(u.Content.Or(nil)); txt != "" {
					out = append(out, "agent:"+txt)
				}
			}
		}
		return out
	}

	t.Run("project steer jumps ahead of follow-up and batched follow-ups stay in order", func(t *testing.T) {
		c, err := dispatchTask(ctx, e.human, "router", "", "Q1")
		if err != nil {
			t.Fatal(err)
		}
		taskID := protocol.PublicSessionID("task", c.ID)
		var seq uint64

		ins, err := model.Read.ListPendingInputs(ctx, c.SessionID)
		if err != nil || len(ins) != 1 {
			t.Fatalf("pending = %+v, %v", ins, err)
		}
		emit(c.SessionID, &seq, protocol.UserMessage(ins[0].ID, "Q1"))
		emit(c.SessionID, &seq, protocol.Running(protocol.CauseInput))

		if _, err := promptTask(ctx, e.human, c.ID, "Q2", protocol.ModeFollowUp); err != nil {
			t.Fatal(err)
		}
		if _, err := promptTask(ctx, e.human, c.ID, "Q3 steer", protocol.ModeSteer); err != nil {
			t.Fatal(err)
		}
		if _, err := promptTask(ctx, e.human, c.ID, "Q4", protocol.ModeFollowUp); err != nil {
			t.Fatal(err)
		}
		pending, err := model.Read.ListPendingInputs(ctx, c.SessionID)
		if err != nil || len(pending) != 4 {
			t.Fatalf("pending = %+v, %v", pending, err)
		}
		in2, in3, in4 := pending[1], pending[2], pending[3]

		emit(c.SessionID, &seq, protocol.AgentMessage("a1", "A1"))
		emit(c.SessionID, &seq, protocol.UserMessage(in3.ID, "Q3 steer"))
		emit(c.SessionID, &seq, protocol.AgentMessage("a3", "A3"))
		emit(c.SessionID, &seq, protocol.EndTurn("A3", nil))

		if n, err := model.Write.ClaimInputs(ctx, in2.ID, []string{in2.ID, in4.ID}); err != nil || n != 2 {
			t.Fatalf("claim batch = %d, %v", n, err)
		}
		emit(c.SessionID, &seq, protocol.Running(protocol.CauseInput))
		emit(c.SessionID, &seq, protocol.UserMessage(in2.ID, "Q2\n\n---\n\nQ4"))
		emit(c.SessionID, &seq, protocol.AgentMessage("a24", "A24"))
		emit(c.SessionID, &seq, protocol.EndTurn("A24", nil))

		want := []string{"user:Q1", "agent:A1", "user:Q3 steer", "agent:A3", "user:Q2", "user:Q4", "agent:A24"}
		if got := transcriptTexts(taskID); !slices.Equal(got, want) {
			t.Fatalf("task transcript order = %q, want %q", got, want)
		}
	})

	t.Run("task follow-up moves after prior turn reply", func(t *testing.T) {
		j, err := dispatchTask(ctx, e.human, "coder", "", "T1")
		if err != nil {
			t.Fatal(err)
		}
		taskID := protocol.PublicSessionID("task", j.ID)
		var seq uint64

		ins, err := model.Read.ListPendingInputs(ctx, j.SessionID)
		if err != nil || len(ins) != 1 {
			t.Fatalf("pending = %+v, %v", ins, err)
		}
		emit(j.SessionID, &seq, protocol.UserMessage(ins[0].ID, "T1"))
		emit(j.SessionID, &seq, protocol.Running(protocol.CauseInput))

		if _, err := promptTask(ctx, e.human, j.ID, "T2", protocol.ModeFollowUp); err != nil {
			t.Fatal(err)
		}
		pending, err := model.Read.ListPendingInputs(ctx, j.SessionID)
		if err != nil || len(pending) != 2 {
			t.Fatalf("pending = %+v, %v", pending, err)
		}
		in2 := pending[1]

		emit(j.SessionID, &seq, protocol.AgentMessage("ta1", "TA1"))
		emit(j.SessionID, &seq, protocol.EndTurn("TA1", nil))

		emit(j.SessionID, &seq, protocol.UserMessage(in2.ID, "T2"))
		emit(j.SessionID, &seq, protocol.Running(protocol.CauseInput))
		emit(j.SessionID, &seq, protocol.AgentMessage("ta2", "TA2"))
		emit(j.SessionID, &seq, protocol.EndTurn("TA2", nil))

		want := []string{"user:T1", "agent:TA1", "user:T2", "agent:TA2"}
		if got := transcriptTexts(taskID); !slices.Equal(got, want) {
			t.Fatalf("task transcript order = %q, want %q", got, want)
		}
	})
}
