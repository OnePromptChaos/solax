package model

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/server/model/migrations"
)

func TestTaskNumberUpgradeFromInputStaging(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "solax.db")
	w := databaseAt(t, dbPath, 17)
	apply := func(query string, args ...any) {
		t.Helper()
		if _, err := w.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	apply("INSERT INTO owners(id, created_at) VALUES ('own_a', 1)")
	apply(`INSERT INTO machines(id, owner_id, name, state, token_hash)
   VALUES ('mch_a', 'own_a', 'mac', 'approved', 'hash')`)
	apply(`INSERT INTO agents(id, machine_id, name, runtime) VALUES ('agt_a', 'mch_a', 'worker', 'claude')`)
	for _, id := range []string{"tsk_b", "tsk_a"} {
		apply(`INSERT INTO tasks(id, owner_id, agent_id, session_id, prompt, state, created_at, updated_at)
    VALUES (?, 'own_a', 'agt_a', 'ses_a', 'prompt', 'done', 1, 1)`, id)
	}
	if err := migrations.Apply(ctx, w, migrations.Latest); err != nil {
		t.Fatal(err)
	}
	for n, id := range []string{"tsk_a", "tsk_b"} {
		task, err := New(w).GetTaskByNumber(ctx, "own_a", n+1)
		if err != nil || task.ID != id {
			t.Fatalf("task %d = %+v, %v", n+1, task, err)
		}
	}
	if next, err := New(w).NextTaskNumber(ctx, "own_a"); err != nil || next != 3 {
		t.Fatalf("next task number = %d, %v", next, err)
	}
	var id, parent, unused int
	var detail string
	if err := w.QueryRowContext(ctx, "EXPLAIN QUERY PLAN "+nextTaskNumber, "own_a").Scan(&id, &parent, &unused, &detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "idx_tasks_owner_number") {
		t.Fatalf("task number query plan = %q", detail)
	}
}
