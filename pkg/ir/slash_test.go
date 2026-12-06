package ir

import (
	"slices"
	"testing"
)

func TestParseSlash(t *testing.T) {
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
		name, args, ok := ParseSlash(tt.in)
		if name != tt.wantName || args != tt.wantArgs || ok != tt.wantOK {
			t.Errorf("ParseSlash(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.in, name, args, ok, tt.wantName, tt.wantArgs, tt.wantOK)
		}
	}
}

func TestFormatSlash(t *testing.T) {
	if got := FormatSlash("clear", ""); got != "/clear" {
		t.Fatalf("FormatSlash(clear) = %q, want /clear", got)
	}
	if got := FormatSlash("/compact", "  keep tests "); got != "/compact keep tests" {
		t.Fatalf("FormatSlash(compact, args) = %q, want '/compact keep tests'", got)
	}
}

func TestFilterAndMergeCommands(t *testing.T) {
	cmds := []Command{
		{Name: "new", Scope: CommandScopeSuper},
		{Name: "compact", Aliases: []string{"cmp"}},
		{Name: "skill:demo", Source: CommandSkill},
		{Name: "vim", Unsupported: UnsupportedTerminal},
	}
	if got := FilterCommands(cmds, CommandScopeSuper); len(got) != 4 {
		t.Fatalf("super scope = %d, want 4", len(got))
	}
	if got := FilterCommands(cmds, CommandScopeAll); len(got) != 3 || got[0].Name != "compact" {
		t.Fatalf("all scope = %+v, want compact, skill:demo, vim", got)
	}
	if c, ok := MatchCommand(cmds, "CMP"); !ok || c.Name != "compact" {
		t.Fatalf("MatchCommand(CMP) = (%+v, %v), want compact", c, ok)
	}
	merged := MergeCommands(
		[]Command{{Name: "clear", Description: "Clear history"}},
		[]Command{
			{Name: "CLEAR", Description: "dup", Aliases: []string{"reset", "new"}, Scope: CommandScopeSuper, Resets: true},
			{Name: "doctor"},
		},
		[]Command{{Name: "doctor", Description: "Check install", Unsupported: UnsupportedTerminal}},
	)
	if len(merged) != 2 {
		t.Fatalf("MergeCommands = %+v, want clear and doctor", merged)
	}
	if c := merged[0]; c.Description != "Clear history" || c.Scope != CommandScopeSuper || !c.Resets || !slices.Equal(c.Aliases, []string{"reset", "new"}) {
		t.Fatalf("merged clear = %+v", c)
	}
	if merged[1].Description != "Check install" || merged[1].Unsupported != UnsupportedTerminal {
		t.Fatalf("merged doctor = %+v", merged[1])
	}
}

func TestNameBeatsAlias(t *testing.T) {
	merged := MergeCommands(
		[]Command{{Name: "new", Aliases: []string{"clear", "reset"}, Scope: CommandScopeSuper, Resets: true}},
		[]Command{
			{Name: "reset", Source: CommandSkill, Aliases: []string{"new", "rs"}},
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
	if c, ok := MatchCommand(merged, "RESET"); !ok || c.Source != CommandSkill {
		t.Fatalf("MatchCommand(RESET) = (%+v, %v), want the reset skill", c, ok)
	}
	raw := []Command{{Name: "new", Aliases: []string{"reset"}}, {Name: "reset", Source: CommandSkill}}
	if c, ok := MatchCommand(raw, "reset"); !ok || c.Source != CommandSkill {
		t.Fatalf("MatchCommand on an unmerged list = (%+v, %v), want the reset skill", c, ok)
	}
}

func TestFindSuperAndUnsupported(t *testing.T) {
	cmds := []Command{
		{Name: "clear", Aliases: []string{"reset"}, Scope: CommandScopeSuper},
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
		c, args, ok := ResolveCommand(cmds, tt.text)
		if c.Name != tt.wantName || args != tt.wantArgs || ok != (tt.wantName != "") {
			t.Errorf("ResolveCommand(%q) = (%q, %q, %v), want (%q, %q)", tt.text, c.Name, args, ok, tt.wantName, tt.wantArgs)
		}
		if _, super := SuperOnly(cmds, tt.text); super != tt.wantSuper {
			t.Errorf("SuperOnly(%q) = %v, want %v", tt.text, super, tt.wantSuper)
		}
		if _, unsup := UnsupportedCommand(cmds, tt.text); unsup != tt.wantUnsupported {
			t.Errorf("UnsupportedCommand(%q) = %v, want %v", tt.text, unsup, tt.wantUnsupported)
		}
	}
}

func TestSuggestCommands(t *testing.T) {
	cmds := []Command{
		{Name: "vim", Unsupported: UnsupportedTerminal},
		{Name: "clear", Aliases: []string{"new", "reset"}, Scope: CommandScopeSuper},
		{Name: "compact"},
		{Name: "skill:verify", Source: CommandSkill},
		{Name: "doctor", Unsupported: UnsupportedTerminal},
	}
	names := func(cs []Command) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(SuggestCommands(cmds, CommandScopeSuper, "/")); !slices.Equal(got, []string{"clear", "compact", "skill:verify", "vim", "doctor"}) {
		t.Fatalf("Suggest(/) super = %q, want supported before unsupported", got)
	}
	if got := names(SuggestCommands(cmds, CommandScopeAll, "/")); !slices.Equal(got, []string{"compact", "skill:verify", "vim", "doctor"}) {
		t.Fatalf("Suggest(/) worker = %q, want super commands filtered", got)
	}
	if got := names(SuggestCommands(cmds, CommandScopeSuper, "/ne")); !slices.Equal(got, []string{"clear"}) {
		t.Fatalf("Suggest(/ne) = %q, want alias hit clear", got)
	}
	if got := names(SuggestCommands(cmds, CommandScopeAll, "/ver")); !slices.Equal(got, []string{"skill:verify"}) {
		t.Fatalf("Suggest(/ver) = %q, want substring hit skill:verify", got)
	}
	if got := names(SuggestCommands(cmds, CommandScopeAll, "/doc")); !slices.Equal(got, []string{"doctor"}) {
		t.Fatalf("Suggest(/doc) = %q, want unsupported hit doctor", got)
	}
	for _, nonMenu := range []string{"", "hello", "/compact ", "/Users/austie"} {
		if got := SuggestCommands(cmds, CommandScopeSuper, nonMenu); got != nil {
			t.Errorf("Suggest(%q) = %+v, want nil", nonMenu, got)
		}
	}
}
