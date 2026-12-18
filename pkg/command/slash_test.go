package command

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in       string
		wantName string
		wantArgs string
		wantOK   bool
	}{
		{"/new", "new", "", true},
		{"  /compact focus on auth  ", "compact", "focus on auth", true},
		{"/skill:solax-workflow build pipeline", "skill:solax-workflow", "build pipeline", true},
		{"/frontend-design:frontend-design", "frontend-design:frontend-design", "", true},
		{"/cmd\nline two", "cmd", "line two", true},
		{"/think-full", "think-full", "", true},
		{"/v1.2:check", "v1.2:check", "", true},
		{"/Users/austie/codes/solax/go.mod", "", "", false},
		{"/etc/hosts check this", "", "", false},
		{"/", "", "", false},
		{"/ hello", "", "", false},
		{"// comment", "", "", false},
		{"/-flag", "", "", false},
		{"hello /new", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		name, args, ok := Parse(tt.in)
		if name != tt.wantName || args != tt.wantArgs || ok != tt.wantOK {
			t.Errorf("Parse(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.in, name, args, ok, tt.wantName, tt.wantArgs, tt.wantOK)
		}
	}
}

func TestFormat(t *testing.T) {
	if got := Format("clear", ""); got != "/clear" {
		t.Fatalf("Format(clear) = %q, want /clear", got)
	}
	if got := Format("/compact", "  keep tests "); got != "/compact keep tests" {
		t.Fatalf("Format(compact, args) = %q, want '/compact keep tests'", got)
	}
}

func TestFilterAndMerge(t *testing.T) {
	cmds := []Command{
		{Name: "new", Scope: ScopeSuper},
		{Name: "compact", Aliases: []string{"cmp"}},
		{Name: "skill:demo", Source: SourceSkill},
		{Name: "vim", Unsupported: UnsupportedTerminal},
	}
	if got := Filter(cmds, ScopeSuper); len(got) != 4 {
		t.Fatalf("super scope = %d, want 4", len(got))
	}
	if got := Filter(cmds, ScopeAll); len(got) != 3 || got[0].Name != "compact" {
		t.Fatalf("all scope = %+v, want compact, skill:demo, vim", got)
	}
	if c, ok := Match(cmds, "CMP"); !ok || c.Name != "compact" {
		t.Fatalf("Match(CMP) = (%+v, %v), want compact", c, ok)
	}
	merged := Merge(
		[]Command{{Name: "clear", Description: "Clear history"}},
		[]Command{
			{Name: "CLEAR", Description: "dup", Aliases: []string{"reset", "new"}, Scope: ScopeSuper, Resets: true},
			{Name: "doctor"},
		},
		[]Command{{Name: "doctor", Description: "Check install", Unsupported: UnsupportedTerminal}},
	)
	if len(merged) != 2 {
		t.Fatalf("Merge = %+v, want clear and doctor", merged)
	}
	if c := merged[0]; c.Description != "Clear history" || c.Scope != ScopeSuper || !c.Resets || !slices.Equal(c.Aliases, []string{"reset", "new"}) {
		t.Fatalf("merged clear = %+v", c)
	}
	if merged[1].Description != "Check install" || merged[1].Unsupported != UnsupportedTerminal {
		t.Fatalf("merged doctor = %+v", merged[1])
	}
}

func TestNameBeatsAlias(t *testing.T) {
	merged := Merge(
		[]Command{{Name: "new", Aliases: []string{"clear", "reset"}, Scope: ScopeSuper, Resets: true}},
		[]Command{
			{Name: "reset", Source: SourceSkill, Aliases: []string{"new", "rs"}},
			{Name: "other", Aliases: []string{"rs", "clear"}},
		},
	)
	var names []string
	for _, c := range merged {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"new", "reset", "other"}) {
		t.Fatalf("names = %q, want new, reset, other", names)
	}
	if !slices.Equal(merged[0].Aliases, []string{"clear"}) || !slices.Equal(merged[1].Aliases, []string{"rs"}) || merged[2].Aliases != nil {
		t.Fatalf("aliases = %q, %q, %q; want [clear], [rs], nil", merged[0].Aliases, merged[1].Aliases, merged[2].Aliases)
	}
	if c, ok := Match(merged, "RESET"); !ok || c.Source != SourceSkill {
		t.Fatalf("Match(RESET) = (%+v, %v), want the reset skill", c, ok)
	}
	raw := []Command{{Name: "new", Aliases: []string{"reset"}}, {Name: "reset", Source: SourceSkill}}
	if c, ok := Match(raw, "reset"); !ok || c.Source != SourceSkill {
		t.Fatalf("Match on an unmerged list = (%+v, %v), want the reset skill", c, ok)
	}
}

func TestFindSuperAndUnsupported(t *testing.T) {
	cmds := []Command{
		{Name: "clear", Aliases: []string{"reset"}, Scope: ScopeSuper},
		{Name: "compact"},
		{Name: "doctor", Unsupported: UnsupportedTerminal},
	}
	tests := []struct {
		text            string
		wantName        string
		wantArgs        string
		wantSuper       bool
		wantUnsupported bool
	}{
		{"/compact keep the tests", "compact", "keep the tests", false, false},
		{"/RESET now", "clear", "now", true, false},
		{"/clear", "clear", "", true, false},
		{"/DOCTOR verbose", "doctor", "verbose", false, true},
		{"/review this", "", "", false, false},
		{"please /clear", "", "", false, false},
		{"/etc/hosts", "", "", false, false},
	}
	for _, tt := range tests {
		c, args, ok := Resolve(cmds, tt.text)
		if c.Name != tt.wantName || args != tt.wantArgs || ok != (tt.wantName != "") {
			t.Errorf("Resolve(%q) = (%q, %q, %v), want (%q, %q)", tt.text, c.Name, args, ok, tt.wantName, tt.wantArgs)
		}
		if _, super := SuperOnly(cmds, tt.text); super != tt.wantSuper {
			t.Errorf("SuperOnly(%q) = %v, want %v", tt.text, super, tt.wantSuper)
		}
		if _, unsup := Unsupported(cmds, tt.text); unsup != tt.wantUnsupported {
			t.Errorf("Unsupported(%q) = %v, want %v", tt.text, unsup, tt.wantUnsupported)
		}
	}
}

func TestSuggest(t *testing.T) {
	cmds := []Command{
		{Name: "vim", Unsupported: UnsupportedTerminal},
		{Name: "clear", Aliases: []string{"new", "reset"}, Scope: ScopeSuper},
		{Name: "compact"},
		{Name: "skill:verify", Source: SourceSkill},
		{Name: "doctor", Unsupported: UnsupportedTerminal},
	}
	names := func(cs []Command) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(Suggest(cmds, ScopeSuper, "/")); !slices.Equal(got, []string{"clear", "compact", "skill:verify", "vim", "doctor"}) {
		t.Fatalf("Suggest(/) super = %q, want supported before unsupported", got)
	}
	if got := names(Suggest(cmds, ScopeAll, "/")); !slices.Equal(got, []string{"compact", "skill:verify", "vim", "doctor"}) {
		t.Fatalf("Suggest(/) worker = %q, want super commands filtered", got)
	}
	if got := names(Suggest(cmds, ScopeSuper, "/ne")); !slices.Equal(got, []string{"clear"}) {
		t.Fatalf("Suggest(/ne) = %q, want alias hit clear", got)
	}
	if got := names(Suggest(cmds, ScopeAll, "/ver")); !slices.Equal(got, []string{"skill:verify"}) {
		t.Fatalf("Suggest(/ver) = %q, want substring hit skill:verify", got)
	}
	if got := names(Suggest(cmds, ScopeAll, "/doc")); !slices.Equal(got, []string{"doctor"}) {
		t.Fatalf("Suggest(/doc) = %q, want unsupported hit doctor", got)
	}
	for _, nonMenu := range []string{"", "hello", "/compact ", "/Users/austie"} {
		if got := Suggest(cmds, ScopeSuper, nonMenu); got != nil {
			t.Errorf("Suggest(%q) = %+v, want nil", nonMenu, got)
		}
	}
}
