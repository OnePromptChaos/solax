package model

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var t0 = time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "solax.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func atomic_(t *testing.T, s *Store, fn func(tx *Queries) error) {
	t.Helper()
	if err := s.Atomic(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

func seed(t *testing.T, s *Store) (Owner, Bot, Bot) {
	t.Helper()
	ctx := context.Background()
	o := Owner{ID: "own_1", CreatedAt: t0}
	m := Machine{ID: "mch_1", OwnerID: o.ID, Name: "mac", State: MachineApproved, TokenHash: "h1"}
	a := Bot{ID: "agt_a", MachineID: m.ID, Name: "backend", Runtime: protocol.KindClaude}
	b := Bot{ID: "agt_b", MachineID: m.ID, Name: "infra", Runtime: protocol.KindCodex}
	atomic_(t, s, func(tx *Queries) error {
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
		s, err := Open(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	if _, err := Open(context.Background(), ":memory:"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("in-memory: %v", err)
	}
}

func TestOpenRejectsIncompatibleSchema(t *testing.T) {
	ctx := t.Context()

	legacyPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dsn(legacyPath, "immediate", false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(ctx, legacyPath); err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Fatalf("legacy db open = %v, want incompatible error", err)
	}

	futurePath := filepath.Join(t.TempDir(), "future.db")
	db, err = sql.Open("sqlite", dsn(futurePath, "immediate", false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(ctx, futurePath); err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Fatalf("future db open = %v, want incompatible error", err)
	}
}

func TestTopology(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	o, a, _ := seed(t, s)

	err := s.Snapshot(ctx, func(tx *Queries) error {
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

	err = s.Atomic(ctx, func(tx *Queries) error {
		return tx.SaveBot(ctx, SaveBotParams{ID: "agt_dup", MachineID: "mch_1", Name: "backend", Runtime: protocol.KindPi})
	})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("duplicate bot: %v", err)
	}

	pending := Machine{ID: "mch_2", OwnerID: o.ID, Name: "pi", State: MachinePending, TokenHash: "h2",
		PairCode: "ABCD-1234", PairUntil: t0.Add(PairTTL)}
	atomic_(t, s, func(tx *Queries) error { return tx.SaveMachine(ctx, SaveMachineParams(pending)) })
	atomic_(t, s, func(tx *Queries) error {
		got, err := tx.GetMachineByPairCode(ctx, "ABCD-1234")
		if err != nil || got.ID != pending.ID || got.PairUntil != pending.PairUntil {
			t.Fatalf("ByPairCode = %+v, %v", got, err)
		}
		if _, err := tx.GetMachineByPairCode(ctx, ""); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("empty code matched: %v", err)
		}
		return nil
	})
	if m, err := s.Read.GetMachineByTokenHash(ctx, "h2"); err != nil || m.ID != pending.ID {
		t.Fatalf("MachineByTokenHash = %+v, %v", m, err)
	}

	other := Machine{ID: "mch_3", OwnerID: "own_2", Name: "other", State: MachineApproved, TokenHash: "h3"}
	atomic_(t, s, func(tx *Queries) error {
		return errors.Join(tx.CreateOwner(ctx, "own_2", t0), tx.SaveMachine(ctx, SaveMachineParams(other)))
	})
	if ms, err := s.Read.ListMachines(ctx, o.ID); err != nil || len(ms) != 2 {
		t.Fatalf("ListMachines = %+v, %v", ms, err)
	}
}

func TestClientTokens(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seed(t, s)
	tok := CreateClientParams{ID: "cli_1", OwnerID: "own_1", Name: "desk", Hash: "x", CreatedAt: t0}
	if _, err := s.Write.CreateClient(ctx, tok); err != nil {
		t.Fatal(err)
	}
	used := t0.Add(time.Minute)
	if err := s.Write.TouchClient(ctx, used, tok.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Write.RevokeClient(ctx, tok.ID); err != nil || n != 1 {
		t.Fatalf("revoke = %d, %v", n, err)
	}
	if err := s.Write.TouchClient(ctx, used.Add(time.Millisecond), tok.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read.GetClientByHash(ctx, "x")
	if err != nil || !got.Revoked || got.LastUsed != used {
		t.Fatalf("ClientByHash = %+v, %v", got, err)
	}
	list, err := s.Read.ListClients(ctx, "own_1")
	if err != nil || len(list) != 1 {
		t.Fatalf("Clients = %+v, %v", list, err)
	}
}

func TestSessions(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_, a, _ := seed(t, s)
	ses := Session{ID: "ses_1", TargetKind: protocol.TargetBot, BotID: OptionalID(a.ID), MachineID: a.MachineID, Runtime: a.Runtime, TaskID: "tsk_1", State: protocol.SessionIdle,
		Ref: SessionRef{&protocol.SessionRef{Kind: protocol.KindClaude, NativeID: "abc"}}, UpdatedAt: t0}
	atomic_(t, s, func(tx *Queries) error { return tx.SaveSession(ctx, SaveSessionParams(ses)) })
	err := s.Snapshot(ctx, func(tx *Queries) error {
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

func TestTaskNumberIndex(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	o, a, _ := seed(t, s)
	atomic_(t, s, func(tx *Queries) error {
		for n, id := range []string{"tsk_a", "tsk_b"} {
			if err := tx.SaveTask(ctx, SaveTaskParams{
				ID: id, OwnerID: o.ID, TargetKind: protocol.TargetBot, BotID: OptionalID(a.ID),
				MachineID: a.MachineID, Runtime: a.Runtime, SessionID: "ses_" + id,
				RequestedBy: AuthorHuman, Prompt: "prompt", State: TaskDone,
				Number: n + 1, CreatedAt: t0, UpdatedAt: t0,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	for n, id := range []string{"tsk_a", "tsk_b"} {
		task, err := s.Read.GetTaskByNumber(ctx, o.ID, n+1)
		if err != nil || task.ID != id {
			t.Fatalf("task %d = %+v, %v", n+1, task, err)
		}
	}
	if next, err := s.Read.NextTaskNumber(ctx, o.ID); err != nil || next != 3 {
		t.Fatalf("next task number = %d, %v", next, err)
	}
	var id, parent, unused int
	var detail string
	if err := s.readDB.QueryRowContext(ctx, "EXPLAIN QUERY PLAN "+nextTaskNumber, o.ID).Scan(&id, &parent, &unused, &detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "idx_tasks_owner_number") {
		t.Fatalf("task number query plan = %q", detail)
	}
}

func TestAtomicRollsBackAndSnapshotIsReadOnly(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	boom := errors.New("boom")
	err := s.Atomic(ctx, func(tx *Queries) error {
		if err := tx.CreateOwner(ctx, "own_x", t0); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Atomic = %v", err)
	}
	err = s.Snapshot(ctx, func(tx *Queries) error {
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
	s := open(t)
	o, a, _ := seed(t, s)
	ctx := context.Background()
	add := func(id string, mode protocol.InputMode, at time.Time) {
		atomic_(t, s, func(tx *Queries) error {
			return tx.AddInput(ctx, AddInputParams{ID: id, SessionID: "ses_1", Mode: mode, Text: id, CreatedAt: at})
		})
	}
	add("inp_1", protocol.ModeNote, t0)
	if ids, err := s.Read.ListPendingSessions(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("pending with only a note = %v, %v; want none", ids, err)
	}
	add("inp_2", protocol.ModeFollowUp, t0.Add(time.Second))
	ids, err := s.Read.ListPendingSessions(ctx)
	if err != nil || len(ids) != 1 || ids[0] != "ses_1" {
		t.Fatalf("pending = %v, %v; want ses_1", ids, err)
	}
	ins, err := s.Read.ListPendingInputs(ctx, "ses_1")
	if err != nil || len(ins) != 2 || ins[0].Mode != protocol.ModeNote || ins[1].Mode != protocol.ModeFollowUp {
		t.Fatalf("inputs = %+v, %v", ins, err)
	}

	j := Task{ID: "tsk_1", OwnerID: o.ID, TargetKind: protocol.TargetBot, BotID: OptionalID(a.ID), MachineID: a.MachineID, Runtime: a.Runtime, SessionID: "ses_1", RequestedBy: AuthorDelegate, TurnBy: AuthorDelegate,
		State: TaskQueued, CreatedAt: t0, UpdatedAt: t0}
	atomic_(t, s, func(tx *Queries) error { return tx.SaveTask(ctx, SaveTaskParams(j)) })
	j.TurnBy = AuthorHuman
	atomic_(t, s, func(tx *Queries) error { return tx.SaveTask(ctx, SaveTaskParams(j)) })
	got, err := s.Read.GetTask(ctx, "tsk_1")
	if err != nil || got.RequestedBy != AuthorDelegate || got.TurnBy != AuthorHuman {
		t.Fatalf("task = %+v, %v; want requested by delegate, turn by human", got, err)
	}
}

func TestWireTimes(t *testing.T) {
	got := WireTask(Task{UpdatedAt: t0}, "", "", "")
	if !got.CreatedAt.IsZero() || got.UpdatedAt.Location() != time.UTC || !got.UpdatedAt.Equal(t0) {
		t.Fatalf("wire times = %v, %v", got.CreatedAt, got.UpdatedAt)
	}
}

func TestWirePendingInputImageCount(t *testing.T) {
	img := acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}
	textOnly := WirePendingInput(Input{ID: "inp_1", SessionID: "ses_1", Mode: protocol.ModeFollowUp, Text: "hi", CreatedAt: t0})
	if textOnly.ImageCount != 0 || textOnly.State != protocol.InputQueued {
		t.Fatalf("textOnly = %+v", textOnly)
	}
	withImages := WirePendingInput(Input{
		ID: "inp_2", SessionID: "ses_1", Mode: protocol.ModeSteer, Sent: true, CreatedAt: t0,
		BlocksJSON: PromptBlocks{acp.ContentBlockText{Text: "look"}, img, img},
	})
	if withImages.ImageCount != 2 || withImages.State != protocol.InputSteering {
		t.Fatalf("withImages = %+v", withImages)
	}
}
