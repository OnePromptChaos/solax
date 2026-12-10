package model

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskNumberUpgradeFromInputStaging(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "solax.db")
	w, err := sql.Open("sqlite", dsn(dbPath, "immediate", false))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	apply := func(query string, args ...any) {
		t.Helper()
		if _, err := w.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	apply(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`)
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.version > 17 {
			break
		}
		apply(m.sql)
		apply("INSERT INTO schema_migrations VALUES (?, ?, 0)", m.version, m.name)
	}
	apply("INSERT INTO owners(id, created_at) VALUES ('own_a', 1)")
	apply(`INSERT INTO machines(id, owner_id, name, state, token_hash)
   VALUES ('mch_a', 'own_a', 'mac', 'approved', 'hash')`)
	apply(`INSERT INTO agents(id, machine_id, name, runtime) VALUES ('agt_a', 'mch_a', 'worker', 'claude')`)
	for _, id := range []ID{"tsk_b", "tsk_a"} {
		apply(`INSERT INTO tasks(id, owner_id, agent_id, session_id, prompt, state, created_at, updated_at)
    VALUES (?, 'own_a', 'agt_a', 'ses_a', 'prompt', 'done', 1, 1)`, id)
	}
	if err := migrate(ctx, w); err != nil {
		t.Fatal(err)
	}
	for n, id := range []ID{"tsk_a", "tsk_b"} {
		task, err := GetTaskByNumber(ctx, w, "own_a", n+1)
		if err != nil || task.ID != id {
			t.Fatalf("task %d = %+v, %v", n+1, task, err)
		}
	}
	if next, err := NextTaskNumber(ctx, w, "own_a"); err != nil || next != 3 {
		t.Fatalf("next task number = %d, %v", next, err)
	}
	var id, parent, unused int
	var detail string
	if err := w.QueryRowContext(ctx, "EXPLAIN QUERY PLAN "+nextTaskNumberSQL, "own_a").Scan(&id, &parent, &unused, &detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "idx_tasks_owner_number") {
		t.Fatalf("task number query plan = %q", detail)
	}
}
