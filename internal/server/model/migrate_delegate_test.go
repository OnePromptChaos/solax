package model

import (
	"path/filepath"
	"testing"

	"github.com/austiecodes/solax/internal/server/model/migrations"
)

func TestDelegateUpgrade(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 33)
	if _, err := db.ExecContext(ctx, parentFixtures, t0); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	before := []AcpDraft{
		{
			OwnerID: "o", SessionID: "task/one", Kind: "task", Object: "one", TargetKind: "bot", BotID: "a", MachineID: "m", Runtime: "pi", ProjectID: "project",
			Model: "model", Effort: "high", CreatedAt: t0, ActorKind: AuthorHuman,
		},
		{
			OwnerID: "o", SessionID: "workflow/two", Kind: "workflow", Object: "two", WorkflowName: "build",
			Source: "run", ResumeFrom: "prior", ArgsJSON: "{}", CreatedAt: t0, ActorKind: AuthorSuper, ActorSessionID: "router",
		},
	}
	for _, d := range before {
		if _, err := db.ExecContext(ctx, `
INSERT INTO acp_drafts(
  owner_id, session_id, kind, object_id, agent_id, project_id, workflow_name, source,
  resume_from, args_json, created_at, actor_kind, actor_session_id, model, effort
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			d.OwnerID, d.SessionID, d.Kind, d.Object, d.BotID, d.ProjectID, d.WorkflowName, d.Source,
			d.ResumeFrom, d.ArgsJSON, d.CreatedAt, d.ActorKind, d.ActorSessionID, d.Model, d.Effort); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range before {
		if got, err := q.GetACPDraft(ctx, want.OwnerID, want.SessionID); err != nil || got != want {
			t.Fatalf("draft = %+v, %v, want %+v", got, err, want)
		}
	}
	d := before[0]
	d.Object, d.SessionID, d.ActorKind, d.ActorSessionID = "three", "task/three", AuthorDelegate, "direct"
	if err := q.CreateACPDraft(ctx, CreateACPDraftParams(d)); err != nil {
		t.Fatal(err)
	}
	if got, err := q.ConsumeACPDraft(ctx, d.OwnerID, d.SessionID); err != nil || got != d {
		t.Fatalf("delegate draft = %+v, %v", got, err)
	}
	d.ActorKind = AuthorAgent
	if err := q.CreateACPDraft(ctx, CreateACPDraftParams(d)); err == nil {
		t.Fatal("accepted a worker draft")
	}
	s, err := q.GetSession(ctx, "direct")
	if err != nil || s.TokenEpoch != 0 {
		t.Fatalf("old session = %+v, %v", s, err)
	}
	s.TokenEpoch = 7
	if err := q.SaveSession(ctx, SaveSessionParams(s)); err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetSession(ctx, s.ID); err != nil || got.TokenEpoch != s.TokenEpoch {
		t.Fatalf("session after revocation = %+v, %v", got, err)
	}
}

func TestListDirectChildren(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 35)
	if _, err := db.ExecContext(ctx, parentFixtures, t0); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	for _, tc := range []struct {
		id, owner, parent string
		kind              AuthorKind
	}{
		{"a", "o", "task/root", AuthorDelegate},
		{"b", "o", "chat/c", AuthorSuper},
		{"c", "other", "task/root", AuthorDelegate},
		{"d", "o", "task/root", AuthorHuman},
		{"e", "o", "", AuthorDelegate},
	} {
		if err := q.SaveTask(ctx, SaveTaskParams{
			ID: tc.id, OwnerID: tc.owner, ParentSessionID: tc.parent, RequestedBy: tc.kind, TargetKind: "bot", BotID: "a", MachineID: "m", Runtime: "pi",
			State: TaskDone, CreatedAt: t0, UpdatedAt: t0,
		}); err != nil {
			t.Fatal(err)
		}
		if err := q.SaveWorkflow(ctx, SaveWorkflowParams{
			ID: tc.id, OwnerID: tc.owner, ParentSessionID: tc.parent, RequestedBy: tc.kind, Name: "build",
			State: WorkflowDone, CreatedAt: t0, UpdatedAt: t0,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.SaveTask(ctx, SaveTaskParams{
		ID: "nested", OwnerID: "o", ParentSessionID: "task/root", RequestedBy: AuthorDelegate,
		WorkflowID: "a", TargetKind: "bot", BotID: "a", MachineID: "m", Runtime: "pi", State: TaskDone, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	for parent, id := range map[string]string{"task/root": "a", "chat/c": "b", "": ""} {
		tasks, err := q.ListChildTasks(ctx, "o", parent, 1)
		if err != nil {
			t.Fatal(err)
		}
		runs, err := q.ListChildWorkflows(ctx, "o", parent, 1)
		if err != nil {
			t.Fatal(err)
		}
		if id == "" {
			if len(tasks)+len(runs) != 0 {
				t.Fatal("an empty parent returned children")
			}
		} else if len(tasks) != 1 || tasks[0].ID != id || len(runs) != 1 || runs[0].ID != id {
			t.Errorf("children of %s = %+v, %+v", parent, tasks, runs)
		}
	}
	if runs, err := q.RecentChildWorkflowRuns(ctx, "o", "task/root", "build"); err != nil || len(runs) != 1 || runs[0].ID != "a" {
		t.Errorf("matching child runs = %+v, %v", runs, err)
	}
	if runs, err := q.RecentChildWorkflowRuns(ctx, "o", "task/root", "review"); err != nil || len(runs) != 0 {
		t.Errorf("unrelated child runs = %+v, %v", runs, err)
	}
}
