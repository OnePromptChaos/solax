package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginSkills(t *testing.T) {
	plugin := t.TempDir()
	dir := filepath.Join(plugin, "skills", "solax-workflow")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: solax-workflow\n---\nRun workflows.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := PluginSkills(plugin)
	for _, want := range []string{"# Skill solax-workflow", "files of this skill are in " + dir, "Run workflows."} {
		if !strings.Contains(got, want) {
			t.Errorf("PluginSkills has no %q:\n%s", want, got)
		}
	}
	if PluginSkills("") != "" || PluginSkills(filepath.Join(plugin, "none")) != "" {
		t.Error("no plugin: want no text")
	}
}
