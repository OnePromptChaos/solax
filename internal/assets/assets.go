package assets

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/austiecodes/solax/pkg/protocol"
)

//go:embed prompts all:plugins
var assets embed.FS

const (
	PromptsDir   = "prompts"
	PluginsDir   = "plugins"
	sharedPlugin = "shared"
)

var pluginOf = map[protocol.Kind]string{
	protocol.KindPi:     "pi",
	protocol.KindClaude: "claudecode",
	protocol.KindCodex:  "codex",
	protocol.KindAgy:    "agy",
}

func Release(dir string) error {
	if err := copyTree(PromptsDir, filepath.Join(dir, PromptsDir)); err != nil {
		return err
	}
	out := filepath.Join(dir, PluginsDir)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	for _, name := range pluginOf {
		target := filepath.Join(out, name)
		if err := copyTree(PluginsDir+"/"+sharedPlugin, target); err != nil {
			return err
		}
		if err := copyTree(PluginsDir+"/"+name, target); err != nil {
			return err
		}
	}
	return nil
}

func copyTree(root, target string) error {
	return fs.WalkDir(assets, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(filepath.FromSlash(root), filepath.FromSlash(p))
		if err != nil {
			return err
		}
		dst := filepath.Join(target, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := assets.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

func Plugin(dir string, kind protocol.Kind) string {
	name, ok := pluginOf[kind]
	if !ok {
		return ""
	}
	return filepath.Join(dir, PluginsDir, name)
}

func Prompt(dir string, role protocol.SessionRole) (string, error) {
	name := string(protocol.RoleWorker)
	if role == protocol.RoleInteractive {
		name = string(role)
	}
	b, err := os.ReadFile(filepath.Join(dir, PromptsDir, name+".md"))
	if err != nil {
		return "", fmt.Errorf("assets: prompt %q: %w", name, err)
	}
	return string(b), nil
}
