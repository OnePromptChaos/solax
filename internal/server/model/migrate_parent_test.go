package model

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/austiecodes/solax/internal/server/model/migrations"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

const parentFixtures = `
INSERT INTO owners(id,created_at) VALUES ('o',?1),('other',?1);
INSERT INTO machines(id,owner_id,name,state,token_hash) VALUES ('m','o','host','approved','h');
INSERT INTO agents(id,machine_id,name,runtime) VALUES ('a','m','coder','pi');
INSERT INTO chats(id,owner_id,session_id,created_at,updated_at) VALUES ('c','o','router',?1,?1);
INSERT INTO sessions(id,agent_id,task_id,state,updated_at)
VALUES ('router','a','','idle',?1),('direct','a','root','idle',?1),('worker','a','child','idle',?1);
INSERT INTO workflows(id,owner_id,requested_by,chat_id,source,state,created_at,updated_at)
VALUES ('w','o','super','c','run','done',?1,?1);
INSERT INTO tasks(id,owner_id,agent_id,session_id,requested_by,chat_id,workflow_id,prompt,state,created_at,updated_at)
VALUES ('root','o','a','direct','human','','','build','done',?1,?1),
       ('child','o','a','worker','super','c','','review','done',?1,?1),
       ('step','o','a','','workflow','c','w','test','done',?1,?1);
`

func TestParentSessionUpgrade(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 32)
	if _, err := db.ExecContext(ctx, parentFixtures+`
INSERT INTO inputs(id,session_id,text,created_at) VALUES ('sent','worker','review',?1),('queued','worker','again',?1);
INSERT INTO acp_prompts(owner_id,session_id,target_id,idempotency_key,digest,message_id,text,created_at)
VALUES ('o','chat/c','task/child','one','digest','sent','review',?1),
       ('o','chat/c','task/child','two','digest','queued','again',?1),
       ('o','chat/c','task/child','old','digest','legacy','via router',?1);
`, t0); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	for i, u := range []acp.SessionUpdate{protocol.UserMessage("sent", "expanded"), protocol.AgentMessage("reply", "done")} {
		ev := protocol.NewEvent("turn", u)
		ev.SessionID, ev.Seq, ev.At = "worker", uint64(i+1), t0
		if _, err := q.AddSessionEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"root": "", "child": "chat/c", "step": "workflow/w"} {
		j, err := q.GetTask(ctx, id)
		if err != nil || j.ParentSessionID != want || WireTask(j, "", "", "").ParentSessionID != want {
			t.Errorf("task %s parent = %q, %v, want %q", id, j.ParentSessionID, err, want)
		}
	}
	w, err := q.GetWorkflow(ctx, "w")
	if err != nil || w.ChatID != "c" || w.ParentSessionID != "chat/c" || WireWorkflow(w, nil, false).ParentSessionID != "chat/c" {
		t.Fatalf("workflow = %+v, %v", w, err)
	}
	s, err := q.GetSession(ctx, "direct")
	if err != nil || s.Closed {
		t.Fatalf("existing session = %+v, %v", s, err)
	}
	s.Closed = true
	if err := q.SaveSession(ctx, SaveSessionParams(s)); err != nil {
		t.Fatal(err)
	}
	if saved, err := q.GetSession(ctx, s.ID); err != nil || !saved.Closed {
		t.Fatalf("closed session = %+v, %v", saved, err)
	}
	rows, err := q.ListPublicEvents(ctx, "o", "task/child", 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("child history = %+v, %v", rows, err)
	}
	first, ok := rows[0].Payload.Update.(acp.SessionUpdateUserMessage)
	last, ok2 := rows[2].Payload.Update.(acp.SessionUpdateUserMessage)
	if !ok || !ok2 || protocol.Text(first.Content.Or(nil)) != "review" || rows[0].Seq != 1 ||
		rows[1].Payload.Update.Tag() != "agent_message" || rows[1].Seq != 2 || last.MessageID != "queued" || rows[2].Seq != 3 {
		t.Fatalf("upgraded child history = %+v", rows)
	}
}

func TestParentSessionScope(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 35)
	if _, err := db.ExecContext(ctx, parentFixtures+`
INSERT INTO tasks(id,owner_id,agent_id,session_id,requested_by,chat_id,workflow_id,prompt,state,created_at,updated_at,parent_session_id)
VALUES ('foreign','other','a','','human','','','build','done',?1,?1,''),
       ('bad-owner','o','a','','super','c','','build','done',?1,?1,'task/foreign'),
       ('nested','o','a','','super','','','build','done',?1,?1,'task/child'),
       ('recursive','o','a','','super','','','build','done',?1,?1,'task/recursive'),
       ('wf-step','o','a','','workflow','c','delegate','test','done',?1,?1,'chat/c'),
       ('bad-step','o','a','','workflow','','bad','test','done',?1,?1,'workflow/bad');
INSERT INTO workflows(id,owner_id,requested_by,source,state,created_at,updated_at,parent_session_id)
VALUES ('bad','o','super','run','done',?1,?1,'task/child');
`, t0); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	if err := q.SaveTask(ctx, SaveTaskParams{
		ID: "delegated", OwnerID: "o", TargetKind: "bot", BotID: "a", MachineID: "m", Runtime: "pi", RequestedBy: AuthorSuper, ParentSessionID: "task/root",
		State: TaskDone, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.SaveWorkflow(ctx, SaveWorkflowParams{
		ID: "delegate", OwnerID: "o", RequestedBy: "delegate", ParentSessionID: "task/root",
		State: WorkflowDone, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, parent, root string
		readOnly         bool
	}{
		{"task/child", "chat/c", "chat/c", true},
		{"workflow/w", "chat/c", "chat/c", true},
		{"task/delegated", "task/root", "task/root", false},
		{"workflow/delegate", "task/root", "task/root", false},
		{"task/wf-step", "workflow/delegate", "task/root", false},
		{"task/bad-owner", "", "task/bad-owner", true},
		{"task/nested", "", "task/nested", true},
		{"task/recursive", "", "task/recursive", true},
		{"workflow/bad", "", "workflow/bad", true},
		{"task/bad-step", "workflow/bad", "workflow/bad", true},
	} {
		got, err := q.GetPublicSession(ctx, "o", tc.id)
		if err != nil || got.ParentID != tc.parent || got.RootID != tc.root || got.ReadOnly != tc.readOnly {
			t.Errorf("session = %+v, %v, want %+v", got, err, tc)
		}
	}
	tree, err := q.PublicTree(ctx, "o", "task/root")
	if err != nil || len(tree) != 4 || tree[0].PublicSession.ID != "task/root" || tree[3].PublicSession.ID != "task/wf-step" {
		t.Fatalf("project tree = %+v, %v", tree, err)
	}
}

func TestChildPromptProjection(t *testing.T) {
	for _, parent := range []string{"chat/c", "task/root"} {
		t.Run(parent, func(t *testing.T) {
			ctx := t.Context()
			db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 34)
			if _, err := db.ExecContext(ctx, parentFixtures+`
UPDATE tasks SET parent_session_id = ?2 WHERE id = 'child';
INSERT INTO inputs(id,session_id,text,created_at,system) VALUES ('private','direct','reminder',?1,1),('p','worker','inspect',?1,0);
`, t0, parent); err != nil {
				t.Fatal(err)
			}
			q := New(db)
			blocks := []acp.ContentBlock{acp.ContentBlockText{Text: "inspect"}, acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}}
			if err := q.SaveACPPrompt(ctx, SaveACPPromptParams{
				OwnerID: "o", SessionID: parent, TargetID: "task/child", IdempotencyKey: "key", Digest: "hash",
				MessageID: "p", Text: "inspect", ContentJSON: blocks, CreatedAt: t0,
			}); err != nil {
				t.Fatal(err)
			}
			for runtime, msg := range map[acp.SessionID]string{"direct": "private", "worker": "p"} {
				ev := protocol.NewEvent("turn", protocol.UserMessage(msg, "expanded prompt"))
				ev.SessionID, ev.Seq, ev.At = runtime, 1, t0
				if _, err := q.AddSessionEvent(ctx, ev); err != nil {
					t.Fatal(err)
				}
			}
			if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"chat/c", "task/root"} {
				if rows, err := q.ListPublicEvents(ctx, "o", id, 0); err != nil || len(rows) != 0 {
					t.Errorf("unexpected parent history in %s: %+v, %v", id, rows, err)
				}
			}
			rows, err := q.ListPublicEvents(ctx, "o", "task/child", 0)
			if err != nil || len(rows) != 1 || rows[0].Payload.SessionID != "task/child" {
				t.Fatalf("child history = %+v, %v", rows, err)
			}
			u, ok := rows[0].Payload.Update.(acp.SessionUpdateUserMessage)
			if !ok || u.MessageID != "p" || !reflect.DeepEqual(u.Content.Or(nil), blocks) {
				t.Fatalf("child prompt = %+v", rows[0])
			}
		})
	}
}

func TestArchivedWorkStopsOnUpgrade(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 34)
	if _, err := db.ExecContext(ctx, parentFixtures+`
UPDATE agents SET role = 'super';
UPDATE workflows SET state = 'waiting';
UPDATE tasks SET state = 'running';
INSERT INTO inputs(id,session_id,text,created_at)
VALUES ('user','direct','continue',?1),('child','worker','inspect',?1),('chat','router','ask',?1);`, t0); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	for _, id := range []string{"task/child", "task/step", "workflow/w"} {
		s, err := q.GetPublicSession(ctx, "o", id)
		if err != nil || !s.ReadOnly || s.State != "cancelled" {
			t.Fatalf("archived session %s: %+v, %v", id, s, err)
		}
	}
	if a, err := q.GetBot(ctx, "a"); err != nil || a.Name != "coder" {
		t.Fatalf("migrated bot %+v, %v", a, err)
	}
	if j, err := q.GetTask(ctx, "root"); err != nil || j.State != TaskRunning {
		t.Fatalf("project root %+v, %v", j, err)
	}
	for id, want := range map[string]int{"direct": 1, "worker": 0, "router": 0} {
		if ins, err := q.ListPendingInputs(ctx, id); err != nil || len(ins) != want {
			t.Fatalf("pending %s: %+v, %v", id, ins, err)
		}
	}
}
