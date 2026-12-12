package model

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

// The fixtures in legacy/testdata hold the same session line by line: in v1
// and in the first ACP layout.
func TestMigrateConvertsSessionEvents(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 20)
	apply := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	apply("INSERT INTO owners(id, created_at) VALUES ('own_a', 1)")
	apply(`INSERT INTO machines(id, owner_id, name, state, token_hash) VALUES ('mch_a', 'own_a', 'mac', 'approved', 'hash')`)
	apply(`INSERT INTO agents(id, machine_id, name, runtime) VALUES ('agt_a', 'mch_a', 'worker', 'codex')`)

	v1, first := fixture(t, "v1.jsonl"), fixture(t, "first_acp.jsonl")
	half := len(v1) / 2
	histories := map[ID][][]byte{
		"ses_v1":    v1,
		"ses_acp":   first,
		"ses_mixed": append(slices.Clip(v1[:half]), first[half:]...),
		"ses_empty": nil,
	}
	for id, lines := range histories {
		apply(`INSERT INTO sessions(id, agent_id, task_id, state, last_seq, updated_at) VALUES (?, 'agt_a', ?, 'idle', 92, 0)`, id, id)
		for i, line := range lines {
			var v1Event struct{ Seq uint64 }
			if err := json.Unmarshal(v1[i], &v1Event); err != nil {
				t.Fatal(err)
			}
			apply("INSERT INTO session_events(session_id, seq, type, payload) VALUES (?, ?, 'old', ?)", id, v1Event.Seq, string(line))
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()

	want := sessionEvents(t, "ses_v1")
	for _, id := range []ID{"ses_acp", "ses_mixed"} {
		if got := sessionEvents(t, id); !reflect.DeepEqual(got, want) {
			t.Errorf("the events of %s differ from the events of ses_v1", id)
		}
	}
	var seqs []uint64
	for _, e := range want {
		seqs = append(seqs, e.Seq)
	}
	if len(seqs) != 44 || !slices.Equal(seqs[:4], []uint64{2, 3, 4, 6}) || !slices.Equal(seqs[40:], []uint64{92, 93, 95, 97}) {
		t.Errorf("seqs = %v, want 44 events that move up after each split session event", seqs)
	}
	if _, ok := want[0].Update.As[acp.SessionUpdateAvailableCommandsUpdate](); !ok {
		t.Errorf("first event = %s, want the commands", want[0].Update.Tag())
	}
	if _, ok := want[1].Update.As[acp.SessionUpdateConfigOptionUpdate](); !ok {
		t.Errorf("second event = %s, want the model", want[1].Update.Tag())
	}
	if l, ok := protocol.LifecycleOf(want[2].Update); !ok || l.Kind != protocol.LifecycleStarted {
		t.Errorf("third event = %s, want the start", want[2].Update.Tag())
	}
	for id, last := range map[ID]int64{"ses_v1": 97, "ses_acp": 97, "ses_mixed": 97, "ses_empty": 92} {
		if s, err := GetSession(ctx, ReadDB, id); err != nil || s.LastSeq != last {
			t.Errorf("last seq of %s = %d (%v), want %d", id, s.LastSeq, err, last)
		}
	}
	commands, err := LastSessionCommands(ctx, ReadDB, "ses_mixed")
	if err != nil || len(commands) != 2 || commands[0].Name != "review" || commands[0].Source != command.SourceSkill || commands[0].ArgsHint != "[pr]" {
		t.Errorf("last commands = %+v (%v), want the commands of the reset", commands, err)
	}

	rows, err := ReadDB.QueryContext(ctx, "SELECT type, payload FROM session_events")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		var payload []byte
		if err := rows.Scan(&tag, &payload); err != nil {
			t.Fatal(err)
		}
		if n, err := acp.Decode[acp.UpdateSessionNotification](payload); err != nil || n.Update.Tag() != tag {
			t.Fatalf("row with type %q has payload %s (%v)", tag, payload, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// A database at version 22 holds the events that migration 21 wrote in the
// layout of commit c41c0d5. Migration 23 converts them to the current layout.
func TestMigrateReconvertsSessionEvents(t *testing.T) {
	ctx := context.Background()
	// stored numbers the events of a fixture as migration 21 stored them: an
	// event with the seq of the event before it moves it and the later
	// events up by one.
	stored := func(name string) []protocol.Event {
		var evs []protocol.Event
		var prev, shift uint64
		for i, line := range fixture(t, name) {
			var e protocol.Event
			if err := json.Unmarshal(line, &e); err != nil {
				t.Fatal(err)
			}
			if i > 0 && e.Seq == prev {
				shift++
			}
			prev = e.Seq
			e.SessionID, e.Seq = "", e.Seq+shift
			evs = append(evs, e)
		}
		return evs
	}
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 22)
	old := stored("c41c0d5.jsonl")
	for _, q := range []string{
		"INSERT INTO owners(id, created_at) VALUES ('own_a', 1)",
		`INSERT INTO machines(id, owner_id, name, state, token_hash) VALUES ('mch_a', 'own_a', 'mac', 'approved', 'hash')`,
		`INSERT INTO agents(id, machine_id, name, runtime) VALUES ('agt_a', 'mch_a', 'worker', 'codex')`,
		fmt.Sprintf(`INSERT INTO sessions(id, agent_id, task_id, state, last_seq, updated_at) VALUES ('ses_c', 'agt_a', 'ses_c', 'idle', %d, 0)`, old[len(old)-1].Seq),
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, e := range old {
		e.SessionID = "ses_c"
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO session_events(session_id, seq, type, payload) VALUES ('ses_c', ?, ?, ?)", e.Seq, e.Update.Tag(), string(b)); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()

	want := stored("current.jsonl")
	if got := sessionEvents(t, "ses_c"); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %v, want the events of testdata/current.jsonl", got)
	}
	if s, err := GetSession(ctx, ReadDB, "ses_c"); err != nil || s.LastSeq != int64(want[len(want)-1].Seq) {
		t.Errorf("last seq = %d (%v), want %d", s.LastSeq, err, want[len(want)-1].Seq)
	}
}

// databaseAt returns a database at path with the schema of version.
func databaseAt(t *testing.T, path string, version int) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(path, "immediate", false))
	if err != nil {
		t.Fatal(err)
	}
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(context.Background(), db, ms[:version]); err != nil {
		t.Fatal(err)
	}
	return db
}

func fixture(t *testing.T, name string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("legacy", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(b), []byte("\n"))
}

// sessionEvents returns the events of a session without the session ID, so
// that the events of two sessions compare.
func sessionEvents(t *testing.T, id ID) []protocol.Event {
	t.Helper()
	evs, err := ListSessionEvents(context.Background(), ReadDB, id, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i := range evs {
		if evs[i].SessionID != acp.SessionID(id) {
			t.Fatalf("event %d of %s has session ID %q", evs[i].Seq, id, evs[i].SessionID)
		}
		evs[i].SessionID = ""
	}
	return evs
}
