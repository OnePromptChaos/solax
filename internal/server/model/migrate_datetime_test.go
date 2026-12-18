package model

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/server/model/migrations"
)

func TestMigrateDatetime(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 23)
	stamp := t0.Add(120 * time.Millisecond)
	_, err := db.ExecContext(ctx, `
 INSERT INTO owners(id, created_at) VALUES ('o', 0);
 INSERT INTO machines(id, owner_id, name, state, token_hash, pair_until)
 VALUES ('m','o','mac','pending','h', 123);
 INSERT INTO agents(id, machine_id, name, runtime) VALUES ('a','m','router','pi');
 INSERT INTO sessions(id, agent_id, state, updated_at) VALUES ('s','a','idle',-1);
 INSERT INTO chats(id, owner_id, session_id, created_at, updated_at)
 VALUES ('b','o','s',?1,?1);
 INSERT INTO inputs(rowid, id, session_id, text, created_at)
 VALUES (18,'a','s','second',?1), (7,'z','s','first',?1);
 `, stamp.UnixMilli())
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

	m, err := Read.GetMachine(ctx, "m")
	if err != nil || !m.LastSeen.IsZero() || m.PairUntil != time.UnixMilli(123).UTC() {
		t.Fatalf("machine = %+v, %v", m, err)
	}
	a, err := Read.GetAgent(ctx, "a")
	if err != nil || !a.CreatedAt.IsZero() {
		t.Fatalf("agent = %+v, %v", a, err)
	}
	ses, err := Read.GetSession(ctx, "s")
	if err != nil || ses.UpdatedAt != time.UnixMilli(-1).UTC() {
		t.Fatalf("session = %+v, %v", ses, err)
	}
	inputs, err := Read.ListPendingInputs(ctx, "s")
	if err != nil || len(inputs) != 2 || inputs[0].ID != "z" || inputs[1].ID != "a" || inputs[0].CreatedAt != stamp {
		t.Fatalf("inputs = %+v, %v", inputs, err)
	}
	var broken int
	if err := readDB.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&broken); err != nil || broken != 0 {
		t.Fatalf("broken foreign keys = %d, %v", broken, err)
	}

	local := stamp.In(time.FixedZone("UTC+8", 8*60*60))
	if err := Write.CreateChat(ctx, CreateChatParams{ID: "c", OwnerID: "o", CreatedAt: local, UpdatedAt: local}); err != nil {
		t.Fatal(err)
	}
	first, err := Read.DefaultChat(ctx, "o")
	if err != nil || first.ID != "b" || first.CreatedAt != stamp || first.SessionID != "s" {
		t.Fatalf("default chat = %+v, %v", first, err)
	}
	list, err := Read.ListPublicRoots(ctx, ListPublicRootsParams{OwnerID: "o", PageSize: 2})
	if err != nil || len(list) != 2 || list[0].ObjectID != "c" || list[0].UpdatedAt != stamp {
		t.Fatalf("recent chats = %+v, %v", list, err)
	}
}

func TestDatetimeMigrationRollsBack(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 23)
	if _, err := db.ExecContext(ctx, `
 INSERT INTO owners(id,created_at) VALUES ('o',1);
 INSERT INTO chats(id, owner_id, created_at, updated_at) VALUES ('c','o',1,9223372036854775807);
 `); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, 24); err == nil {
		t.Fatal("accepted a timestamp outside the SQLite date range")
	}
	var version int
	var created int64
	if err := db.QueryRowContext(ctx, `SELECT (SELECT max(version) FROM schema_migrations), created_at FROM chats WHERE id='c'`).Scan(&version, &created); err != nil || version != 23 || created != 1 {
		t.Fatalf("after rollback: version %d, created_at %d, %v", version, created, err)
	}
}
