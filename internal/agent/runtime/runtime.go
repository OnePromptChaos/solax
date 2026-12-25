package runtime

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/agent/runtime/agy"
	"github.com/austiecodes/solax/internal/agent/runtime/claude"
	"github.com/austiecodes/solax/internal/agent/runtime/codex"
	"github.com/austiecodes/solax/internal/agent/runtime/pi"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Options struct {
	StateDir   string
	Runtimes   localconfig.Runtimes
	BackendURL string
	Bypass     []string
	Plugin     func(protocol.Kind) string
}

func Build(opts Options) ([]agent.Runtime, error) {
	if err := opts.Runtimes.Validate(); err != nil {
		return nil, err
	}
	bypass := slices.Clone(opts.Bypass)
	if h := proc.BypassHost(opts.BackendURL); h != "" {
		bypass = append(bypass, h)
	}
	plugin := func(k protocol.Kind) string {
		if opts.Plugin == nil {
			return ""
		}
		return opts.Plugin(k)
	}
	sub := func(k protocol.Kind) string {
		if opts.StateDir == "" {
			return ""
		}
		return filepath.Join(opts.StateDir, string(k))
	}
	resolve := func(k protocol.Kind, fallbackBin string) (string, proc.Env) {
		rc := opts.Runtimes.Resolve(string(k))
		bin := rc.Binary
		if bin == "" {
			bin = fallbackBin
		}
		return bin, proc.Env{
			Bypass: slices.Clone(bypass),
			Vars:   rc.Env,
		}
	}

	known := map[protocol.Kind]bool{}
	for _, k := range protocol.BuiltinKinds {
		known[k] = true
	}

	type forkSpec struct {
		kind protocol.Kind
		bin  string
	}
	var forkSpecs []forkSpec
	seen := map[protocol.Kind]bool{}
	for _, bin := range opts.Runtimes.ClaudeCompatible {
		k := protocol.Kind(filepath.Base(bin))
		if !localconfig.ValidRuntimeName(string(k)) {
			return nil, fmt.Errorf("runtimes.claude_compatible: %q: the name of the binary must match ^[a-z][a-z0-9-]{0,31}$", bin)
		}
		if seen[k] {
			return nil, fmt.Errorf("runtimes.claude_compatible: %q: %q is named twice", bin, k)
		}
		seen[k] = true
		if slices.Contains(protocol.BuiltinKinds, k) {
			return nil, fmt.Errorf("runtimes.claude_compatible: %q: %q is a built-in runtime", bin, k)
		}
		known[k] = true
		forkSpecs = append(forkSpecs, forkSpec{kind: k, bin: bin})
	}

	for _, name := range slices.Sorted(maps.Keys(opts.Runtimes.Config)) {
		if !known[protocol.Kind(name)] {
			names := make([]string, 0, len(known))
			for k := range known {
				names = append(names, string(k))
			}
			slices.Sort(names)
			return nil, fmt.Errorf("runtimes.config.%s: unknown runtime (available: %s)", name, strings.Join(names, ", "))
		}
	}

	piBin, piEnv := resolve(protocol.KindPi, "")
	codexBin, codexEnv := resolve(protocol.KindCodex, "")
	clBin, clEnv := resolve(protocol.KindClaude, "")
	agyBin, agyEnv := resolve(protocol.KindAgy, "")

	ds := []agent.Runtime{
		pi.New(pi.Config{Binary: piBin, StateDir: sub(protocol.KindPi), Plugin: plugin(protocol.KindPi), Env: piEnv}),
		codex.New(codex.Config{Binary: codexBin, StateDir: sub(protocol.KindCodex), Plugin: plugin(protocol.KindCodex), Env: codexEnv}),
		claude.New(claude.Config{Binary: clBin, StateDir: sub(protocol.KindClaude), Plugin: plugin(protocol.KindClaude), Env: clEnv}),
		agy.New(agy.Config{Binary: agyBin, StateDir: sub(protocol.KindAgy), Plugin: plugin(protocol.KindAgy), Env: agyEnv}),
	}
	for _, f := range forkSpecs {
		bin, env := resolve(f.kind, f.bin)
		ds = append(ds, claude.New(claude.Config{Kind: f.kind, Binary: bin, StateDir: sub(f.kind), Plugin: plugin(protocol.KindClaude), Env: env, InlinePrompt: true}))
	}
	return ds, nil
}
