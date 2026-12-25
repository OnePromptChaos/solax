package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func PluginSkills(plugin string) string {
	if plugin == "" {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(plugin, "skills", "*", "SKILL.md"))
	slices.Sort(files)
	var b strings.Builder
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "\n\n# Skill %s\n\nThe files of this skill are in %s. Read them when the skill tells you to.\n\n%s",
			filepath.Base(filepath.Dir(f)), filepath.Dir(f), strings.TrimSpace(string(text)))
	}
	return b.String()
}
