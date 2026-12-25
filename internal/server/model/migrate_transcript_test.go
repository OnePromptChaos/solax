package model

import (
	"path/filepath"
	"testing"

	"github.com/austiecodes/solax/internal/server/model/migrations"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestUpgradeNativeTranscripts(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 28)
	if _, err := db.ExecContext(ctx, `
INSERT INTO owners(id, created_at) VALUES ('o',?1);
INSERT INTO machines(id, owner_id, name, state, token_hash) VALUES ('m','o','host','approved','h');
INSERT INTO agents(id, machine_id, name, runtime) VALUES ('a','m','coder','pi');
INSERT INTO chats(id, owner_id, session_id, created_at, updated_at) VALUES ('c','o','super',?1,?1);
INSERT INTO sessions(id, agent_id, task_id, state, updated_at)
VALUES ('super','a','','idle',?1),('worker','a','t','idle',?1),('direct','a','direct','busy',?1);
INSERT INTO tasks(id, owner_id, agent_id, session_id, requested_by, chat_id, prompt, state, result, created_at, updated_at)
VALUES ('t','o','a','worker','super','c','build','done','Second result',?1,?1),
       ('direct','o','a','direct','human','','run','running','',?1,?1);
INSERT INTO workflows(id, owner_id, requested_by, chat_id, source, state, error, created_at, updated_at)
VALUES ('w','o','super','c','script','failed','Workflow error',?1,?1),
       ('direct','o','human','','script','running','',?1,?1);
UPDATE workflows SET state = 'done', result = '{"status":"ready"}' WHERE id = 'direct';
INSERT INTO acp_drafts(owner_id, session_id, kind, object_id, agent_id, created_at) VALUES ('o','task/d','task','d','a',?1);
INSERT INTO inputs(id, session_id, message_id, text, created_at, system, batch)
VALUES ('h','super','human','Hello',?1,0,'h'),('note','super','','Private reminder',?1,1,'note'),
       ('one','direct','','One',?1,0,'one'), ('two','direct','','Two',?1,0,'one');
INSERT INTO acp_prompts(owner_id, session_id, idempotency_key, digest, message_id, text, created_at)
VALUES ('o','task/direct','first','digest','one','One',?1), ('o','task/direct','second','digest','two','Two',?1);
`, t0); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	appendMessage := func(id string, author AuthorKind, text string, u acp.SessionUpdate) {
		t.Helper()
		if _, err := q.AppendMessage(ctx, Message{
			OwnerID: "o", ChatID: "c", ID: id, AuthorKind: author, Kind: MessageChat, Text: text,
			CreatedAt: t0, Payload: MessagePayload{Update: u},
		}); err != nil {
			t.Fatal(err)
		}
	}
	runtimeEvent := func(id acp.SessionID, seq uint64, u acp.SessionUpdate) {
		t.Helper()
		e := protocol.NewEvent("turn", u)
		e.SessionID, e.Seq, e.At = id, seq, t0
		if added, err := q.AddSessionEvent(ctx, e); err != nil || !added {
			t.Fatalf("add %s event %d: %v, %v", id, seq, added, err)
		}
	}
	appendMessage("human", AuthorHuman, "Hello", nil)
	runtimeEvent("super", 1, protocol.UserMessage("h", "Expanded prompt"))
	runtimeEvent("super", 2, protocol.UserMessage("note", "Private reminder"))
	task := protocol.ChildUpdate("t", "Build", protocol.Child{Kind: protocol.ChildTask, Code: "T-1"}, protocol.ChildState(TaskDone, ""))
	runtimeEvent("worker", 17, protocol.EndTurn("First result", nil))
	appendMessage("t1", AuthorSystem, "[task t] done", task)
	runtimeEvent("worker", 18, protocol.EndTurn("Second result", nil))
	appendMessage("t2", AuthorSystem, "[task t] done", task)
	appendMessage("question", AuthorSystem, "[workflow w] waiting", protocol.ChildUpdate("w", "Run",
		protocol.Child{Kind: protocol.ChildWorkflow, Question: "Proceed?"}, protocol.ChildState(WorkflowWaiting, "")))
	appendMessage("failure", AuthorSystem, "[workflow w] failed", protocol.ChildUpdate("w", "Run",
		protocol.Child{Kind: protocol.ChildWorkflow}, protocol.ChildState(WorkflowFailed, "")))
	reply := protocol.AgentMessage("native", "Answer")
	runtimeEvent("super", 3, reply)
	appendMessage("copy", AuthorSuper, "Answer", reply)
	runtimeEvent("direct", 7, protocol.UserMessage("one", "One\n\n---\n\nTwo"))

	const high = 9
	before, err := q.ListPublicEvents(ctx, "o", "chat/c", 0)
	if err != nil || len(before) != high || before[0].Payload.Meta["solax.dev/message"] == nil {
		t.Fatalf("version 28 events = %+v, %v", before, err)
	}
	for range 2 {
		if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
			t.Fatal(err)
		}
	}
	draft, err := q.GetACPDraft(ctx, "o", "task/d")
	if err != nil || draft.BotID != "a" || draft.ActorKind != AuthorHuman || draft.ActorSessionID != "" {
		t.Fatalf("legacy draft = %+v, %v", draft, err)
	}
	chat, err := q.ListPublicEvents(ctx, "o", "chat/c", 0)
	if err != nil || len(chat) != 6 || chat[0].Seq != 1 || chat[5].Seq != 8 {
		t.Fatalf("upgraded chat = %+v, %v", chat, err)
	}
	if u := chat[0].Payload.Update.(acp.SessionUpdateUserMessage); u.MessageID != "human" || protocol.Text(u.Content.Or(nil)) != "Hello" {
		t.Errorf("accepted prompt = %+v", u)
	}
	if u := chat[5].Payload.Update.(acp.SessionUpdateAgentMessage); u.MessageID != "native" || chat[5].Payload.TurnID != "turn" {
		t.Errorf("native reply = %+v", chat[5])
	}
	for _, event := range chat {
		if event.Payload.Meta["solax.dev/message"] != nil || !event.Payload.At.Equal(t0) {
			t.Errorf("chat event = %+v", event)
		}
	}
	for i, tc := range []struct{ id, sender, state, text string }{
		{"t1", "task/t", "done", "First result"},
		{"t2", "task/t", "done", "Second result"},
		{"question", "workflow/w", "waiting", "Proceed?"},
		{"failure", "workflow/w", "failed", "Workflow error"},
	} {
		in := chat[i+1].Payload.Update.(acp.SessionUpdateSessionMessage)
		child, ok, err := in.Meta.Or(nil).Get[protocol.Child](protocol.ACPChildKey)
		if err != nil || !ok || child.State != tc.state ||
			string(in.MessageID) != tc.id || in.RecipientSessionID.Or("") != "chat/c" ||
			string(in.SenderSessionID.Or("")) != tc.sender || protocol.Text(in.Content.Or(nil)) != tc.text {
			t.Fatalf("incoming %s = %+v, child = %+v, %v", tc.id, in, child, err)
		}
		history, err := q.ListPublicEvents(ctx, "o", tc.sender, 0)
		if err != nil {
			t.Fatal(err)
		}
		matches := 0
		for _, event := range history {
			out, ok := event.Payload.Update.(acp.SessionUpdateSessionMessage)
			if ok && out.MessageID == in.SenderMessageID.Or("") && out.RecipientMessageID.Or("") == in.MessageID &&
				out.SenderSessionID.Or("") == in.SenderSessionID.Or("") && out.RecipientSessionID.Or("") == "chat/c" &&
				protocol.Text(out.Content.Or(nil)) == tc.text {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("expected one outgoing copy of %s, got %d", tc.id, matches)
		}
	}
	appendMessage("next", AuthorHuman, "Next", nil)
	next, err := q.ListPublicEvents(ctx, "o", "chat/c", high)
	if err != nil || len(next) != 1 || next[0].Seq != high+1 {
		t.Fatalf("next event reused a removed sequence: %+v, %v", next, err)
	}
	batch, err := q.ListPublicEvents(ctx, "o", "task/direct", 0)
	if err != nil || len(batch) != 3 {
		t.Fatalf("batched prompts = %+v, %v", batch, err)
	}
	for i, text := range []string{"One", "Two", ""} {
		u := batch[i].Payload.Update.(acp.SessionUpdateUserMessage)
		if protocol.Text(u.Content.Or(nil)) != text || (i == 2 && (u.MessageID != "one" || !u.Content.IsZero())) {
			t.Errorf("prompt %d = %+v", i, u)
		}
	}
	run, err := q.ListPublicEvents(ctx, "o", "workflow/direct", 0)
	if err != nil || len(run) != 1 || protocol.Text(run[0].Payload.Update.(acp.SessionUpdateAgentMessage).Content.Or(nil)) != `{"status":"ready"}` {
		t.Errorf("direct workflow history = %+v, %v", run, err)
	}
}

func TestTranscriptUpgradeRollsBackBrokenMirror(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 28)
	if _, err := db.ExecContext(ctx, `
INSERT INTO owners(id, created_at) VALUES ('o',?1);
INSERT INTO chats(id, owner_id, created_at, updated_at) VALUES ('c','o',?1,?1);
INSERT INTO workflows(id, owner_id, requested_by, chat_id, source, state, result, created_at, updated_at)
VALUES ('w','o','super','c','script','done','1',?1,?1);
`, t0); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	u := protocol.ChildUpdate("w", "Run", protocol.Child{Kind: protocol.ChildWorkflow}, protocol.ChildState(WorkflowDone, ""))
	if _, err := q.AppendMessage(ctx, Message{
		ID: "m", OwnerID: "o", ChatID: "c", AuthorKind: AuthorSystem, CreatedAt: t0, Payload: MessagePayload{Update: u},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM public_events WHERE source_key = 'report/m'"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, migrations.Latest); err == nil {
		t.Fatal("accepted a broken report pair")
	}
	var version int
	if err := db.QueryRowContext(ctx, "SELECT max(version) FROM schema_migrations").Scan(&version); err != nil || version != 28 {
		t.Fatalf("version = %d, %v", version, err)
	}
	m, err := q.GetMessage(ctx, "m")
	if err != nil || m.Payload.Update.Tag() != "subagent_update" {
		t.Fatalf("failed migration changed the source: %+v, %v", m, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO public_event_writes SELECT owner_id, session_id, source_key, payload
		FROM public_message_events WHERE source_key = 'report/m'`); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
		t.Fatalf("retry after restoring the mirror: %v", err)
	}
}
