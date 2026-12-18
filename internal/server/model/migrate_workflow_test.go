package model

import (
	"path/filepath"
	"testing"
	"time"
)

func TestWorkflowStepUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 24)
	at := t0.Add(123 * time.Millisecond)
	_, err := db.ExecContext(ctx, `
INSERT INTO owners(id,created_at) VALUES ('o',?1);
INSERT INTO workflows(id,owner_id,requested_by,source,state,created_at,updated_at)
VALUES ('run','o','human','script','waiting',?1,?1);
INSERT INTO workflow_steps(workflow_id,step_key,seq,kind,fingerprint,target_id,state,output_json,created_at,updated_at)
VALUES ('run','q',1,'ask','x','{"prompt":"Ship?","options":["yes","no"]}','pending','',?1,?1),
       ('run','s',2,'sleep','y',?2,'pending','',?1,?1),
       ('run','t',3,'task','z','tsk_old','done','{"id":"tsk_old","state":"done"}',?1,?1);
`, at, at.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close() })
	rows, err := Read.ListSteps(ctx, "run")
	if err != nil || len(rows) != 3 {
		t.Fatalf("steps = %+v, %v", rows, err)
	}
	q, s, task := rows[0], rows[1], rows[2]
	if q.TargetID != "" || q.Question.WorkflowQuestion == nil || q.Question.Prompt != "Ship?" || len(q.Question.Options) != 2 || q.WakeAt.Valid {
		t.Fatalf("question = %+v", q)
	}
	if s.TargetID != "" || !s.WakeAt.Valid || s.WakeAt.Time != at || s.Question.WorkflowQuestion != nil {
		t.Fatalf("sleep = %+v, want %v", s, at)
	}
	if task.TargetID != "tsk_old" || task.OutputJSON != `{"id":"tsk_old","state":"done"}` || task.State != StepDone || task.ReleaseOrder != 1 {
		t.Fatalf("task = %+v", task)
	}
}

func TestWorkflowExecutionUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 25)
	_, err := db.ExecContext(ctx, `
INSERT INTO owners(id,created_at) VALUES ('o',?1);
INSERT INTO workflows(id,owner_id,requested_by,source,state,created_at,updated_at)
VALUES ('parallel','o','human','script','running',?1,?1),
       ('single','o','human','script','waiting',?1,?1),
       ('finished','o','human','script','done',?1,?1);
INSERT INTO workflow_steps(workflow_id,step_key,seq,kind,fingerprint,state,output_json,created_at,updated_at)
VALUES ('parallel','a',1,'agents','a','done','[]',?1,?1),
       ('parallel','b',2,'recall','b','failed','"not found"',?1,?1),
       ('parallel','c',3,'sleep','c','pending','',?1,?1),
       ('single','a',1,'ask','a','pending','',?1,?1),
       ('single','b',2,'agents','b','done','[]',?1,?1),
       ('finished','a',1,'agents','a','done','[]',?1,?1),
       ('finished','b',1,'agents','b','done','[]',?1,?1);
`, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close() })

	for id, want := range map[string][]int64{"parallel": {-1, -1, 0}, "single": {0, 1}, "finished": {0, 0}} {
		w, err := Read.GetWorkflow(ctx, id)
		if err != nil || w.Generation != 0 || w.Source != "script" || !w.CreatedAt.Equal(t0) {
			t.Fatalf("workflow %s = %+v, %v", id, w, err)
		}
		if unknown, err := Read.HasUnknownReleaseOrder(ctx, id); err != nil || unknown != (id == "parallel") {
			t.Fatalf("workflow %s has unknown release order = %t, %v", id, unknown, err)
		}
		steps, err := Read.ListSteps(ctx, id)
		if err != nil || len(steps) != len(want) {
			t.Fatalf("workflow %s steps = %+v, %v", id, steps, err)
		}
		for i, step := range steps {
			if step.ReleaseOrder != want[i] {
				t.Fatalf("workflow %s step %s order = %d, want %d", id, step.Key, step.ReleaseOrder, want[i])
			}
		}
	}
}
