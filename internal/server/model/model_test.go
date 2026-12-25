package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model/migrations"
	"github.com/austiecodes/solax/pkg/protocol"
)

var t0 = time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)

func databaseAt(t *testing.T, path string, version int) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(path, "immediate", false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := migrations.Apply(t.Context(), db, version); err != nil {
		t.Fatal(err)
	}
	return db
}

func open(t *testing.T) {
	t.Helper()
	if err := Open(context.Background(), filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close() })
}

func atomic_(t *testing.T, fn func(tx *Queries) error) {
	t.Helper()
	if err := Atomic(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

func seed(t *testing.T) (Owner, Bot, Bot) {
	t.Helper()
	ctx := context.Background()
	o := Owner{ID: "own_1", CreatedAt: t0}
	m := Machine{ID: "mch_1", OwnerID: o.ID, Name: "mac", State: MachineApproved, TokenHash: "h1"}
	a := Bot{ID: "agt_a", MachineID: m.ID, Name: "backend", Runtime: protocol.KindClaude}
	b := Bot{ID: "agt_b", MachineID: m.ID, Name: "infra", Runtime: protocol.KindCodex}
	atomic_(t, func(tx *Queries) error {
		return errors.Join(
			tx.CreateOwner(ctx, o.ID, o.CreatedAt),
			tx.SaveMachine(ctx, SaveMachineParams(m)),
			tx.SaveBot(ctx, SaveBotParams(a)),
			tx.SaveBot(ctx, SaveBotParams(b)),
		)
	})
	return o, a, b
}

func TestOpenTwiceIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "solax.db")
	for range 2 {
		if err := Open(context.Background(), path); err != nil {
			t.Fatal(err)
		}
		Close()
	}
	if err := Open(context.Background(), ":memory:"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("in-memory: %v", err)
	}
}

func TestBotNameUpgrade(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 31)
	_, err := db.ExecContext(ctx, `
INSERT INTO owners(id, created_at) VALUES ('o', ?1);
INSERT INTO machines(id, owner_id, name, state, token_hash)
VALUES ('m1','o','mac','approved','h1'), ('m2','o','linux','approved','h2');
INSERT INTO agents(id, machine_id, name, runtime, instructions, created_at)
VALUES ('a1','m1','coder','pi','Review the diff.',?1);
INSERT INTO sessions(id, agent_id, state, updated_at) VALUES ('s','a1','idle',?1);
INSERT INTO tasks(id, owner_id, agent_id, session_id, prompt, state, created_at, updated_at)
VALUES ('t','o','a1','s','review','done',?1,?1);`, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, migrations.Latest); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	a, err := q.GetBotByName(ctx, "m1", "coder")
	if err != nil || a.ID != "a1" || a.Instructions != "Review the diff." || !a.CreatedAt.Equal(t0) {
		t.Fatalf("migrated bot = %+v, %v", a, err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO bots(id, machine_id, name, runtime) VALUES ('a2','m2','coder','pi');
UPDATE bots SET deleted = 1 WHERE id = 'a1';
INSERT INTO bots(id, machine_id, name, runtime) VALUES ('a3','m1','coder','pi');`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tasks t JOIN sessions s ON s.id = t.session_id
JOIN bots a ON a.id = s.bot_id AND a.id = t.bot_id WHERE t.id = 't' AND a.id = 'a1' AND a.deleted = 1`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("historical task links = %d, %v", count, err)
	}
}

func TestTopology(t *testing.T) {
	open(t)
	ctx := context.Background()
	o, a, _ := seed(t)

	err := Snapshot(ctx, func(tx *Queries) error {
		got, err := tx.GetBotByName(ctx, a.MachineID, "backend")
		if err != nil || got.ID != a.ID || got.Runtime != protocol.KindClaude {
			t.Fatalf("BotByName = %+v, %v", got, err)
		}
		if _, err := tx.GetMachine(ctx, "mch_x"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("missing machine: %v", err)
		}
		owners, err := tx.ListOwners(ctx)
		if err != nil || len(owners) != 1 || owners[0].ID != o.ID || owners[0].CreatedAt != t0 {
			t.Fatalf("owners = %+v, %v", owners, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	err = Atomic(ctx, func(tx *Queries) error {
		return tx.SaveBot(ctx, SaveBotParams{ID: "agt_dup", MachineID: "mch_1", Name: "backend", Runtime: protocol.KindPi})
	})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("duplicate bot: %v", err)
	}

	pending := Machine{ID: "mch_2", OwnerID: o.ID, Name: "pi", State: MachinePending, TokenHash: "h2",
		PairCode: "ABCD-1234", PairUntil: t0.Add(PairTTL)}
	atomic_(t, func(tx *Queries) error { return tx.SaveMachine(ctx, SaveMachineParams(pending)) })
	atomic_(t, func(tx *Queries) error {
		got, err := tx.GetMachineByPairCode(ctx, "ABCD-1234")
		if err != nil || got.ID != pending.ID || got.PairUntil != pending.PairUntil {
			t.Fatalf("ByPairCode = %+v, %v", got, err)
		}
		if _, err := tx.GetMachineByPairCode(ctx, ""); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("empty code matched: %v", err)
		}
		return nil
	})
	if m, err := Read.GetMachineByTokenHash(ctx, "h2"); err != nil || m.ID != pending.ID {
		t.Fatalf("MachineByTokenHash = %+v, %v", m, err)
	}

	other := Machine{ID: "mch_3", OwnerID: "own_2", Name: "other", State: MachineApproved, TokenHash: "h3"}
	atomic_(t, func(tx *Queries) error {
		return errors.Join(tx.CreateOwner(ctx, "own_2", t0), tx.SaveMachine(ctx, SaveMachineParams(other)))
	})
	if ms, err := Read.ListMachines(ctx, o.ID); err != nil || len(ms) != 2 {
		t.Fatalf("ListMachines = %+v, %v", ms, err)
	}
}

func TestClientTokens(t *testing.T) {
	open(t)
	ctx := context.Background()
	seed(t)
	tok := CreateClientParams{ID: "cli_1", OwnerID: "own_1", Name: "desk", Hash: "x", CreatedAt: t0}
	if _, err := Write.CreateClient(ctx, tok); err != nil {
		t.Fatal(err)
	}
	used := t0.Add(time.Minute)
	if err := Write.TouchClient(ctx, used, tok.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := Write.RevokeClient(ctx, tok.ID); err != nil || n != 1 {
		t.Fatalf("revoke = %d, %v", n, err)
	}
	if err := Write.TouchClient(ctx, used.Add(time.Millisecond), tok.ID); err != nil {
		t.Fatal(err)
	}
	got, err := Read.GetClientByHash(ctx, "x")
	if err != nil || !got.Revoked || got.LastUsed != used {
		t.Fatalf("ClientByHash = %+v, %v", got, err)
	}
	list, err := Read.ListClients(ctx, "own_1")
	if err != nil || len(list) != 1 {
		t.Fatalf("Clients = %+v, %v", list, err)
	}
}

func TestMessageSeqs(t *testing.T) {
	open(t)
	ctx := context.Background()
	o, _, _ := seed(t)

	const n = 40
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			m := Message{ID: NewID(PrefixMessage), OwnerID: o.ID,
				AuthorKind: AuthorHuman, AuthorID: o.ID, Kind: MessageChat, Text: "hi", CreatedAt: t0}
			if err := Atomic(ctx, func(tx *Queries) error { _, err := tx.AppendMessage(ctx, m); return err }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	err := Snapshot(ctx, func(tx *Queries) error {
		all, err := tx.ListMessages(ctx, o.ID, 0, Limit(0))
		if err != nil {
			return err
		}
		if len(all) != n {
			t.Fatalf("Since = %d messages", len(all))
		}
		for i, m := range all {
			if m.Seq != int64(i+1) {
				t.Fatalf("message %d has seq %d", i, m.Seq)
			}
		}
		tail, err := tx.ListMessages(ctx, o.ID, n-5, 2)
		if err != nil || len(tail) != 2 || tail[0].Seq != n-4 {
			t.Fatalf("Since tail = %+v, %v", tail, err)
		}
		if other, err := tx.ListMessages(ctx, "own_x", 0, Limit(0)); err != nil || len(other) != 0 {
			t.Fatalf("other owner = %+v, %v", other, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessions(t *testing.T) {
	open(t)
	ctx := context.Background()
	_, a, _ := seed(t)
	ses := Session{ID: "ses_1", TargetKind: protocol.TargetBot, BotID: OptionalID(a.ID), MachineID: a.MachineID, Runtime: a.Runtime, TaskID: "tsk_1", State: protocol.SessionIdle,
		Ref: SessionRef{&protocol.SessionRef{Kind: protocol.KindClaude, NativeID: "abc"}}, UpdatedAt: t0}
	atomic_(t, func(tx *Queries) error { return tx.SaveSession(ctx, SaveSessionParams(ses)) })
	err := Snapshot(ctx, func(tx *Queries) error {
		got, err := tx.GetSession(ctx, ses.ID)
		if err != nil || string(got.BotID) != a.ID || got.TaskID != "tsk_1" || got.Ref.SessionRef == nil || got.Ref.NativeID != "abc" {
			t.Fatalf("For = %+v, %v", got, err)
		}
		on, err := tx.ListSessionsOnMachine(ctx, "mch_1")
		if err != nil || len(on) != 1 {
			t.Fatalf("OnMachine = %+v, %v", on, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMigrateUnbindsSharedChatSessions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 19)
	stmts := []string{
		`INSERT INTO owners(id, super_seq, created_at) VALUES ('own_1', 1, 0)`,
		`INSERT INTO chats(id, owner_id, session_id, created_at, updated_at)
			VALUES ('cht_b', 'own_1', 'ses_1', 0, 0), ('cht_a', 'own_1', 'ses_1', 0, 0), ('cht_c', 'own_1', 'ses_2', 0, 0)`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()
	want := map[string]string{"cht_b": "ses_1", "cht_a": "", "cht_c": "ses_2"}
	err := Snapshot(ctx, func(tx *Queries) error {
		for id, ses := range want {
			c, err := tx.GetChat(ctx, id)
			if err != nil || c.SessionID != ses {
				t.Fatalf("chat %s = %+v, %v; want session %q", id, c, err, ses)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = Atomic(ctx, func(tx *Queries) error {
		return tx.CreateChat(ctx, CreateChatParams{ID: "cht_d", OwnerID: "own_1", SessionID: "ses_2", CreatedAt: t0, UpdatedAt: t0})
	})
	if err == nil {
		t.Fatal("a second chat on session ses_2 was saved, want a unique index error")
	}
}

func TestMigrateDropsTasks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 2)
	stmts := []string{
		`INSERT INTO owners(id, super_seq, created_at) VALUES ('own_1', 1, 0)`,
		`INSERT INTO machines(id, owner_id, name, state, token_hash) VALUES ('mch_1', 'own_1', 'mac', 'approved', 'h')`,
		`INSERT INTO agents(id, machine_id, name, driver) VALUES ('agt_a', 'mch_1', 'backend', 'claude')`,
		`INSERT INTO workspaces(id, owner_id, name, created_at) VALUES ('ws_1', 'own_1', 'api', 0)`,
		`INSERT INTO members(workspace_id, agent_id, role) VALUES ('ws_1', 'agt_a', 'leader')`,
		`INSERT INTO messages(id, owner_id, workspace_id, task_id, seq, author_kind, kind, text, created_at)
			VALUES ('msg_s', 'own_1', '', '', 1, 'human', 'chat', 'hello super', 0),
			       ('msg_t', 'own_1', 'ws_1', 'tsk_1', 1, 'agent', 'chat', 'task talk', 0)`,
		`INSERT INTO sessions(id, agent_id, task_id, state, updated_at) VALUES ('ses_1', 'agt_a', 'tsk_1', 'idle', 0)`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()
	err := Snapshot(ctx, func(tx *Queries) error {
		msgs, err := tx.ListMessages(ctx, "own_1", 0, Limit(0))
		if err != nil || len(msgs) != 1 || msgs[0].Text != "hello super" {
			t.Fatalf("messages = %+v, %v", msgs, err)
		}
		ses, err := tx.GetSession(ctx, "ses_1")
		if err != nil || ses.BotID != "agt_a" || ses.TaskID != "tsk_1" {
			t.Fatalf("session = %+v, %v", ses, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	atomic_(t, func(tx *Queries) error {
		m, err := tx.AppendMessage(ctx, Message{ID: "msg_2", OwnerID: "own_1",
			AuthorKind: AuthorHuman, Kind: MessageChat, Text: "again", CreatedAt: t0})
		if err != nil || m.Seq != 2 {
			t.Fatalf("Append = %+v, %v", m, err)
		}
		return nil
	})
}

func TestAtomicRollsBackAndSnapshotIsReadOnly(t *testing.T) {
	open(t)
	ctx := context.Background()
	boom := errors.New("boom")
	err := Atomic(ctx, func(tx *Queries) error {
		if err := tx.CreateOwner(ctx, "own_x", t0); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Atomic = %v", err)
	}
	err = Snapshot(ctx, func(tx *Queries) error {
		if owners, err := tx.ListOwners(ctx); err != nil || len(owners) != 0 {
			t.Fatalf("rolled back owner exists: %+v, %v", owners, err)
		}
		return tx.CreateOwner(ctx, "own_y", t0)
	})
	if err == nil {
		t.Fatal("write in Snapshot succeeded")
	}
}

func TestNotesWaitForAWakingInput(t *testing.T) {
	open(t)
	o, a, _ := seed(t)
	ctx := context.Background()
	add := func(id string, mode protocol.InputMode, at time.Time) {
		atomic_(t, func(tx *Queries) error {
			return tx.AddInput(ctx, AddInputParams{ID: id, SessionID: "ses_1", Mode: mode, Text: id, CreatedAt: at})
		})
	}
	add("inp_1", protocol.ModeNote, t0)
	if ids, err := Read.ListPendingSessions(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("pending with only a note = %v, %v; want none", ids, err)
	}
	add("inp_2", protocol.ModeFollowUp, t0.Add(time.Second))
	ids, err := Read.ListPendingSessions(ctx)
	if err != nil || len(ids) != 1 || ids[0] != "ses_1" {
		t.Fatalf("pending = %v, %v; want ses_1", ids, err)
	}
	ins, err := Read.ListPendingInputs(ctx, "ses_1")
	if err != nil || len(ins) != 2 || ins[0].Mode != protocol.ModeNote || ins[1].Mode != protocol.ModeFollowUp {
		t.Fatalf("inputs = %+v, %v", ins, err)
	}

	j := Task{ID: "tsk_1", OwnerID: o.ID, TargetKind: protocol.TargetBot, BotID: OptionalID(a.ID), MachineID: a.MachineID, Runtime: a.Runtime, SessionID: "ses_1", RequestedBy: AuthorSuper, TurnBy: AuthorSuper,
		State: TaskQueued, CreatedAt: t0, UpdatedAt: t0}
	atomic_(t, func(tx *Queries) error { return tx.SaveTask(ctx, SaveTaskParams(j)) })
	j.TurnBy = AuthorHuman
	atomic_(t, func(tx *Queries) error { return tx.SaveTask(ctx, SaveTaskParams(j)) })
	got, err := Read.GetTask(ctx, "tsk_1")
	if err != nil || got.RequestedBy != AuthorSuper || got.TurnBy != AuthorHuman {
		t.Fatalf("task = %+v, %v; want requested by super, turn by human", got, err)
	}
}

func TestMigrateMakesProjects(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 9)
	stmts := []string{
		`INSERT INTO owners(id, super_seq, created_at) VALUES ('own_1', 0, 0)`,
		`INSERT INTO machines(id, owner_id, name, state, token_hash) VALUES
			('mch_1', 'own_1', 'mac', 'approved', 'h1'), ('mch_2', 'own_1', 'dev', 'approved', 'h2')`,
		`INSERT INTO agents(id, machine_id, name, runtime, role, dir, created_at) VALUES
			('agt_000000001aa', 'mch_1', 'router', 'claude', 'super', '~/codes', 1),
			('agt_000000002aa', 'mch_1', 'coder', 'claude', '', '/src/app/', 2),
			('agt_000000003aa', 'mch_1', 'reviewer', 'codex', '', '/src/app', 3),
			('agt_000000004aa', 'mch_2', 'builder', 'codex', '', '/srv/app', 4),
			('agt_000000005aa', 'mch_1', 'helper', 'pi', '', '~', 5)`,
		`INSERT INTO tasks(id, owner_id, agent_id, session_id, prompt, state, created_at, updated_at) VALUES
			('tsk_1', 'own_1', 'agt_000000003aa', 'ses_1', 'review', 'done', 0, 0),
			('tsk_2', 'own_1', 'agt_000000004aa', 'ses_2', 'build', 'done', 0, 0)`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()
	ps, err := Read.ListProjects(ctx, "own_1")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range ps {
		got[p.Name] = p.MachineID + ":" + p.Path
		if p.Kind != SourceLocal || !strings.HasPrefix(p.ID, PrefixProject+"_") {
			t.Errorf("project %+v", p)
		}
	}
	want := map[string]string{"app": "mch_1:/src/app", "app-dev": "mch_2:/srv/app", "home": "mch_1:~"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("projects = %v, want %v", got, want)
	}
	for id, name := range map[string]string{"tsk_1": "app", "tsk_2": "app-dev"} {
		j, err := Read.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		p, err := Read.GetProject(ctx, j.ProjectID)
		if err != nil || p.Name != name {
			t.Errorf("project of %s = %+v, %v; want %s", id, p, err, name)
		}
	}
}

func TestMigrateCopiesSavedMetaToRuns(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 15)
	stmts := []string{
		`INSERT INTO owners(id, super_seq, created_at) VALUES ('own_1', 0, 0)`,
		`INSERT INTO saved_workflows(owner_id, name, meta_json, source, created_at, updated_at)
			VALUES ('own_1', 'ship', '{"name":"ship","phases":[{"title":"Build"}]}', 'src', 0, 0)`,
		`INSERT INTO workflows(id, owner_id, requested_by, name, source, state, created_at, updated_at) VALUES
			('wfl_1', 'own_1', 'human', 'ship', 'src', 'done', 0, 0),
			('wfl_2', 'own_1', 'super', 'adhoc', 'src', 'done', 0, 0)`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()
	for id, want := range map[string]string{"wfl_1": `{"name":"ship","phases":[{"title":"Build"}]}`, "wfl_2": `{}`} {
		w, err := Read.GetWorkflow(ctx, id)
		if err != nil || w.MetaJSON != want {
			t.Errorf("meta of %s = %q, %v; want %q", id, w.MetaJSON, err, want)
		}
	}
}

func TestWireTimes(t *testing.T) {
	got := WireChat(Chat{UpdatedAt: t0})
	if !got.CreatedAt.IsZero() || got.UpdatedAt.Location() != time.UTC || !got.UpdatedAt.Equal(t0) {
		t.Fatalf("wire times = %v, %v", got.CreatedAt, got.UpdatedAt)
	}
}
