package remotepath

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMatchProjectsDeepestFirst(t *testing.T) {
	projs := []protocol.Project{
		{ID: "prj_home", Name: "home", MachineID: "m1", Path: "~"},
		{ID: "prj_codes", Name: "codes", MachineID: "m1", Path: "/Users/austie/codes"},
		{ID: "prj_solax", Name: "solax", MachineID: "m1", Path: "~/codes/OnePromptChaos/solax"},
		{ID: "prj_other_machine", Name: "solax-remote", MachineID: "m2", Path: "~/codes/OnePromptChaos/solax"},
	}
	got := MatchProjects(projs, "m1", "/Users/austie/codes/OnePromptChaos/solax/.dockerignore")
	if len(got) != 3 || got[0].ID != "prj_solax" || got[1].ID != "prj_codes" || got[2].ID != "prj_home" {
		t.Fatalf("MatchProjects = %+v, want [prj_solax, prj_codes, prj_home]", got)
	}
}

func TestCleanAndJoin(t *testing.T) {
	if got := Clean(""); got != "~" {
		t.Fatalf("Clean empty = %q", got)
	}
	if got := Clean("~/"); got != "~" {
		t.Fatalf("Clean ~/ = %q", got)
	}
	if got := Join("~", "codes"); got != "~/codes" {
		t.Fatalf("Join ~ codes = %q", got)
	}
	if got := Parent("/a/b"); got != "/a" {
		t.Fatalf("Parent /a/b = %q", got)
	}
	if rel, ok := Rel("~/repo", "~/repo/a/b.go"); !ok || rel != "a/b.go" {
		t.Fatalf("Rel = %q, %v", rel, ok)
	}
	if got := FileName(""); got != "" {
		t.Fatalf("FileName empty = %q", got)
	}
	if got := FileName("///"); got != "/" {
		t.Fatalf("FileName slashes = %q", got)
	}
	if got := FileName("/repo/main.go"); got != "main.go" {
		t.Fatalf("FileName file = %q", got)
	}
}
