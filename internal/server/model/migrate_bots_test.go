package model

import (
	"path/filepath"
	"testing"

	"github.com/austiecodes/solax/internal/server/model/migrations"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestBotsAndDirectSessionsUpgrade(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 35)
	if _, err := db.ExecContext(ctx, `
INSERT INTO owners(id,created_at) VALUES ('o',?1);
INSERT INTO machines(id,owner_id,name,state,token_hash) VALUES ('m','o','host','approved','h');
INSERT INTO agents(id,machine_id,name,runtime,model,instructions,effort,max_concurrent)
VALUES ('agt_1','m','reviewer','pi','small','Read tests.','high',2);
INSERT INTO sessions(id,agent_id,task_id,state,last_seq,token_epoch,model,updated_at)
VALUES ('s','agt_1','t','idle',8,3,'large',?1);
INSERT INTO tasks(id,owner_id,agent_id,session_id,number,requested_by,prompt,state,result,created_at,updated_at)
VALUES ('t','o','agt_1','s',7,'human','review','done','ready',?1,?1);
INSERT INTO inputs(id,session_id,text,created_at) VALUES ('i','s','next',?1);
INSERT INTO acp_drafts(owner_id,session_id,kind,object_id,agent_id,project_id,effort,created_at)
VALUES ('o','task/d','task','d','agt_1','p','low',?1);
`, t0); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	ev := protocol.NewEvent("turn", protocol.AgentMessage("answer", "ready"))
	ev.SessionID, ev.Seq, ev.At = "s", 8, t0
	if added, err := q.AddSessionEvent(ctx, ev); err != nil || !added {
		t.Fatalf("add event: %v, %v", added, err)
	}
	if err := migrations.Apply(ctx, db, 36); err != nil {
		t.Fatal(err)
	}
	b, err := q.GetBot(ctx, "agt_1")
	if err != nil || b.Name != "reviewer" || b.MachineID != "m" || b.Runtime != "pi" ||
		b.Model != "small" || b.Effort != "high" || b.MaxConcurrent != 2 || b.Instructions != "Read tests." {
		t.Fatalf("bot = %+v, %v", b, err)
	}
	s, err := q.GetSession(ctx, "s")
	if err != nil || s.TargetKind != protocol.TargetBot || s.Subject() != b.ID || s.MachineID != b.MachineID || s.Runtime != b.Runtime ||
		s.TaskID != "t" || s.LastSeq != 8 || s.TokenEpoch != 3 || s.Model != "large" {
		t.Fatalf("session = %+v, %v", s, err)
	}
	j, err := q.GetTask(ctx, "t")
	if err != nil || j.TargetKind != s.TargetKind || j.BotID != s.BotID || j.MachineID != s.MachineID || j.Runtime != s.Runtime ||
		j.SessionID != s.ID || j.Number != 7 || j.Result != "ready" {
		t.Fatalf("task = %+v, %v", j, err)
	}
	d, err := q.GetACPDraft(ctx, "o", "task/d")
	if err != nil || d.TargetKind != s.TargetKind || d.BotID != b.ID || d.Runtime != s.Runtime || d.MachineID != s.MachineID ||
		d.ProjectID != "p" || d.Effort != "low" {
		t.Fatalf("draft = %+v, %v", d, err)
	}
	if input, err := q.GetInput(ctx, "i"); err != nil || input.SessionID != s.ID {
		t.Fatalf("input = %+v, %v", input, err)
	}
	if events, err := q.ListSessionEvents(ctx, s.ID, 0, 10); err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v", events, err)
	}

	direct := Session{
		ID: "s2", TargetKind: protocol.TargetDirect, MachineID: "m", Runtime: "claude",
		TaskID: "t2", State: SessionStopped, UpdatedAt: t0,
	}
	if err := q.SaveSession(ctx, SaveSessionParams(direct)); err != nil {
		t.Fatal(err)
	}
	if err := q.SaveTask(ctx, SaveTaskParams{
		ID: "t2", OwnerID: "o", SessionID: "s2",
		TargetKind: protocol.TargetDirect, MachineID: "m", Runtime: "claude",
		State: TaskQueued, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.CreateACPDraft(ctx, CreateACPDraftParams{
		OwnerID: "o", Kind: "task", SessionID: "task/d2", Object: "d2",
		ActorKind: AuthorHuman, TargetKind: protocol.TargetDirect, MachineID: "m", Runtime: "claude", CreatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetSession(ctx, "s2"); err != nil || got.Subject() != "direct:m:claude" || got.BotID != "" {
		t.Fatalf("direct session = %+v, %v", got, err)
	}
	if got, err := q.GetTask(ctx, "t2"); err != nil || got.BotID != "" || got.TargetKind != protocol.TargetDirect {
		t.Fatalf("direct task = %+v, %v", got, err)
	}
	if got, err := q.GetACPDraft(ctx, "o", "task/d2"); err != nil || got.TargetKind != protocol.TargetDirect || got.BotID != "" || got.Runtime != "claude" || got.MachineID != "m" {
		t.Fatalf("direct draft = %+v, %v", got, err)
	}
	if all, err := q.ListSessionsOnMachine(ctx, "m"); err != nil || len(all) != 2 {
		t.Fatalf("machine sessions = %+v, %v", all, err)
	}
	for _, stmt := range []string{
		"UPDATE sessions SET bot_id = 'agt_1' WHERE id = 's2'",
		"UPDATE tasks SET bot_id = NULL WHERE id = 't'",
		"UPDATE sessions SET machine_id = 'missing' WHERE id = 's2'",
		"UPDATE tasks SET bot_id = 'missing' WHERE id = 't'",
		"UPDATE acp_drafts SET runtime = '' WHERE object_id = 'd2'",
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("accepted invalid target: %s", stmt)
		}
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 0 {
		t.Fatalf("foreign key errors = %d, %v", count, err)
	}
}
