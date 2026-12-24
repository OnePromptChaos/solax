package model

import (
	"path/filepath"
	"testing"

	"github.com/austiecodes/solax/internal/server/model/migrations"
)

func TestProjectMachineNamesUpgrade(t *testing.T) {
	ctx := t.Context()
	db := databaseAt(t, filepath.Join(t.TempDir(), "solax.db"), 36)
	if _, err := db.ExecContext(ctx, `
INSERT INTO owners(id,created_at) VALUES ('o',?1);
INSERT INTO machines(id,owner_id,name,state,token_hash) VALUES ('m1','o','mac','approved','h1');
INSERT INTO machines(id,owner_id,name,state,token_hash) VALUES ('m2','o','dgx','approved','h2');
INSERT INTO projects(id,owner_id,name,kind,machine_id,path,deleted,created_at)
VALUES ('prj_1','o','solax','local','m1','~/codes/solax',0,?1);
`, t0); err != nil {
		t.Fatal(err)
	}

	if err := migrations.Apply(ctx, db, 37); err != nil {
		t.Fatal(err)
	}
	q := New(db)

	if err := q.SaveProject(ctx, SaveProjectParams{
		ID: "prj_2", OwnerID: "o", Name: "solax", Kind: SourceLocal,
		MachineID: "m2", Path: "/srv/solax", CreatedAt: t0,
	}); err != nil {
		t.Fatalf("save same name on another machine: %v", err)
	}

	if err := q.SaveProject(ctx, SaveProjectParams{
		ID: "prj_3", OwnerID: "o", Name: "solax", Kind: SourceLocal,
		MachineID: "m1", Path: "/tmp/solax", CreatedAt: t0,
	}); err == nil {
		t.Fatal("save duplicate name on same machine succeeded, want unique constraint error")
	}

	if got, err := q.GetProjectByName(ctx, "o", "m1", "solax"); err != nil || got.ID != "prj_1" {
		t.Fatalf("GetProjectByName(m1) = %+v, %v", got, err)
	}
	if got, err := q.GetProjectByName(ctx, "o", "m2", "solax"); err != nil || got.ID != "prj_2" {
		t.Fatalf("GetProjectByName(m2) = %+v, %v", got, err)
	}
	found, err := q.FindProjects(ctx, "o", "solax")
	if err != nil || len(found) != 2 || found[0].MachineName != "dgx" || found[1].MachineName != "mac" {
		t.Fatalf("FindProjects(solax) = %+v, %v", found, err)
	}
}
