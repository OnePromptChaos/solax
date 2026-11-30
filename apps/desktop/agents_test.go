package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

func TestInstructionsEdit(t *testing.T) {
	d := sampleDesktop(t)
	d.sh.Replace(route.Agent("reviewer"))
	tt := ui.NewTester(d.sh.View, 1240, 820)
	const saved = "Review only the diff. Report each bug with a failing test; do not change the style."
	if d.instr.text != saved || tt.HasText("Save") {
		t.Fatalf("draft = %q, Save shown = %v", d.instr.text, tt.HasText("Save"))
	}
	d.instr.text = "Be brief."
	tt.Frame()
	if !tt.HasText("Save") || !tt.HasText("Cancel") {
		t.Fatalf("changed text: no Save and Cancel in %q", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.instr.text != saved || tt.HasText("Save") {
		t.Fatalf("after Cancel: draft = %q, Save shown = %v", d.instr.text, tt.HasText("Save"))
	}

	d.sh.Replace(route.Agent("coder"))
	tt.Frame()
	if d.instr.agent != "a1" || d.instr.text != "" {
		t.Fatalf("draft of coder = %+v", d.instr)
	}
}
