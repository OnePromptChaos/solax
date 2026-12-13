package model

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestPublicSessionUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 27)
	at := t0.Add(123456789 * time.Nanosecond)
	_, err := db.ExecContext(ctx, `
INSERT INTO owners(id, created_at) VALUES ('o',?1), ('other',?1);
INSERT INTO machines(id, owner_id, name, state, token_hash) VALUES ('m','o','host','approved','h');
INSERT INTO agents(id, machine_id, name, runtime) VALUES ('a','m','coder','pi');
INSERT INTO chats(id, owner_id, created_at, updated_at)
VALUES ('shared','o',?1,?1),('other-chat','o',?1,?1),('external','other',?1,?1);
INSERT INTO sessions(id, agent_id, task_id, state, updated_at) VALUES ('runtime','a','shared','busy',?1);
INSERT INTO workflows(id, owner_id, requested_by, source, state, created_at, updated_at)
VALUES ('shared','o','super','script','waiting',?1,?1), ('direct','o','human','script','running',?1,?1);
INSERT INTO tasks(id, owner_id, agent_id, session_id, requested_by, turn_by, chat_id, workflow_id, prompt, state, created_at, updated_at)
VALUES ('shared','o','a','runtime','workflow','human','other-chat','','run','running',?1,?1),
       ('conflict','o','a','','super','human','','','build','done',?1,?1),
       ('orphan','o','a','','super','human','external','','build','done',?1,?1),
       ('child','o','a','','super','human','','','build','done',?1,?1),
       ('worker','o','a','','human','super','shared','','build','done',?1,?1);
INSERT INTO workflow_steps(workflow_id,step_key,seq,kind,fingerprint,target_id,state,output_json,created_at,updated_at)
VALUES ('shared','old',1,'task','fp','shared','pending','',?1,?1),
       ('direct','finished',1,'agents','fp','','done','[]',?1,?1);
`, at)
	if err != nil {
		t.Fatal(err)
	}
	q := New(db)
	for _, m := range []struct {
		id, chat, target string
		kind             protocol.ChildKind
	}{
		{"m1", "shared", "shared", protocol.ChildWorkflow},
		{"m2", "shared", "conflict", protocol.ChildTask},
		{"m3", "other-chat", "conflict", protocol.ChildTask},
		{"m4", "shared", "child", protocol.ChildTask},
		{"m5", "shared", "worker", protocol.ChildTask},
	} {
		u := protocol.ChildUpdate(m.target, m.target, protocol.Child{Kind: m.kind}, protocol.ChildState(TaskDone, ""))
		_, err := q.AppendMessage(ctx, Message{
			OwnerID: "o", ChatID: m.chat, ID: m.id, AuthorKind: AuthorSystem,
			Kind: MessageSystem, Payload: MessagePayload{u}, Text: "Ready", CreatedAt: at,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, u := range []acp.SessionUpdate{
		protocol.Lifecycle{Kind: protocol.LifecycleStarted, Ref: &protocol.SessionRef{
			Kind: protocol.KindPi, NativeID: "private-ref", Path: "/private/dir",
		}}.Update(),
		protocol.AgentMessage("message", "ready"),
	} {
		ev := protocol.NewEvent("turn", u)
		ev.SessionID, ev.Seq, ev.At = "runtime", uint64(17+i), at.Add(-time.Duration(i)*time.Second)
		if _, err := q.AddSessionEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { Close() })
		for _, tc := range []struct {
			id, parent, root string
			readOnly         bool
		}{
			{"chat/shared", "", "chat/shared", false},
			{"workflow/shared", "chat/shared", "chat/shared", false},
			{"task/shared", "workflow/shared", "chat/shared", false},
			{"task/child", "chat/shared", "chat/shared", false},
			{"task/worker", "", "task/worker", false},
			{"task/orphan", "", "task/orphan", true},
			{"task/conflict", "", "task/conflict", true},
		} {
			row, err := Read.GetPublicSession(ctx, "o", tc.id)
			if err != nil || row.ParentID != tc.parent || row.RootID != tc.root || row.ReadOnly != tc.readOnly || row.UpdatedAt != at {
				t.Errorf("%s = %+v, %v; want %+v", tc.id, row, err, tc)
			}
			if _, err := Read.GetPublicSession(ctx, "other", tc.id); !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("other owner read %s: %v", tc.id, err)
			}
		}
		rows, err := Read.PublicTree(ctx, "o", "chat/shared")
		if err != nil || len(rows) != 4 || rows[0].PublicSession.ID != "chat/shared" || rows[3].PublicSession.ID != "task/shared" || !rows[3].PublicSession.Awaited {
			t.Fatalf("tree = %+v, %v", rows, err)
		}
		events, err := Read.ListPublicEvents(ctx, "o", "task/shared", 0)
		if err != nil || len(events) != 2 || events[0].Seq != 1 || events[1].Seq != 2 {
			t.Fatalf("worker events = %+v, %v", events, err)
		}
		life, ok := protocol.LifecycleOf(events[0].Payload.Update)
		if !ok || life.Ref == nil || life.Ref.Kind != protocol.KindPi || life.Ref.NativeID != "" || life.Ref.Path != "" {
			t.Fatalf("public lifecycle = %+v", life)
		}
		ev := events[1].Payload.Event
		runtime, ok, err := ev.Meta.Get[protocol.ACPRuntime](protocol.ACPRuntimeKey)
		if err != nil || !ok || runtime.ID != "runtime" || runtime.Seq != 18 || ev.TurnID != "turn" || ev.At != at.Add(-time.Second) {
			t.Fatalf("runtime = %+v, event = %+v, %v", runtime, ev, err)
		}
		for id, want := range map[string]int{
			"chat/shared": 4, "chat/other-chat": 1,
			"workflow/shared": 2, "workflow/direct": 1, "task/child": 1,
			"task/conflict": 0, "task/orphan": 0, "task/worker": 0,
		} {
			events, err := Read.ListPublicEvents(ctx, "o", id, 0)
			if err != nil || len(events) != want {
				t.Errorf("%s updates = %d, %v; want %d", id, len(events), err, want)
			}
		}
		var violations int
		if err := readDB.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil || violations != 0 {
			t.Fatalf("foreign key violations = %d, %v", violations, err)
		}
		var issues int
		if err := readDB.QueryRowContext(ctx, "SELECT count(*) FROM public_session_issues WHERE owner_id = 'o'").Scan(&issues); err != nil || issues != 2 {
			t.Fatalf("unresolved delegated sessions = %d, %v", issues, err)
		}
		var payload string
		if err := readDB.QueryRowContext(ctx, "SELECT payload FROM public_events WHERE session_id = 'task/shared' AND seq = 1").Scan(&payload); err != nil || strings.Contains(payload, "private") {
			t.Fatalf("public payload = %q, %v", payload, err)
		}
		if err := Close(); err != nil {
			t.Fatal(err)
		}
	}
}
