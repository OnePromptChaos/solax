package runtime

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/runtime/agy"
	"github.com/austiecodes/solax/internal/agent/runtime/claude"
	"github.com/austiecodes/solax/internal/agent/runtime/codex"
	"github.com/austiecodes/solax/internal/agent/runtime/pi"
	"github.com/austiecodes/solax/pkg/ir"
)

func All(stateDir string, claudeLike ...string) ([]agent.Runtime, error) {
	sub := func(k ir.Kind) string {
		if stateDir == "" {
			return ""
		}
		return filepath.Join(stateDir, string(k))
	}
	claudeBin := ""
	var forks []agent.Runtime
	seen := map[ir.Kind]bool{}
	for _, bin := range claudeLike {
		k := ir.Kind(filepath.Base(bin))
		if !kindName.MatchString(string(k)) {
			return nil, fmt.Errorf("runtimes.claude_compatible: %q: the name of the binary must match %s", bin, kindName)
		}
		if seen[k] {
			return nil, fmt.Errorf("runtimes.claude_compatible: %q: %q is named twice", bin, k)
		}
		seen[k] = true
		if k == ir.KindClaude {
			if bin != string(k) {
				claudeBin = bin
			}
			continue
		}
		if slices.Contains(ir.BuiltinKinds, k) {
			return nil, fmt.Errorf("runtimes.claude_compatible: %q: %q is a built-in runtime that is not Claude Code", bin, k)
		}
		forks = append(forks, claude.New(claude.Config{Kind: k, Binary: bin, StateDir: sub(k), InlinePrompt: true}))
	}
	ds := []agent.Runtime{
		pi.New(pi.Config{StateDir: sub(ir.KindPi)}),
		codex.New(codex.Config{StateDir: sub(ir.KindCodex)}),
		claude.New(claude.Config{Binary: claudeBin, StateDir: sub(ir.KindClaude)}),
		agy.New(agy.Config{StateDir: sub(ir.KindAgy)}),
	}
	return append(ds, forks...), nil
}

var kindName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
