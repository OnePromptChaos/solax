package proc

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/netproxy"
)

// Env holds runtime-level proxy and environment settings applied to both probe
// commands and started agent subprocesses.
type Env struct {
	Proxy  string
	Bypass []string
	Vars   map[string]string
}

// Build merges base environment entries with runtime proxy settings, runtime
// Vars, and per-session extra entries.
//
// Precedence (lowest to highest):
//  1. base (typically os.Environ())
//  2. Proxy expansion (or proxy removal when Proxy is "direct")
//  3. Vars (runtime config env)
//  4. extra (per-session env such as SOLAX_* and CODEX_HOME)
//
// When a proxy is active (via Proxy or via a proxy endpoint var in Vars),
// NO_PROXY and no_proxy always include loopback addresses, Bypass hosts,
// SOLAX_SERVER's host (when present in extra), and any existing or configured
// NO_PROXY entries.
func (e Env) Build(base []string, extra map[string]string) ([]string, error) {
	out := dedupEnv(base)

	var bypass []string
	for _, b := range e.Bypass {
		if b = strings.TrimSpace(b); b != "" {
			bypass = append(bypass, b)
		}
	}
	if h := netproxy.BypassHost(extra["SOLAX_SERVER"]); h != "" {
		bypass = append(bypass, h)
	}

	proxyMode, err := netproxy.Normalize(e.Proxy)
	if err != nil {
		return nil, err
	}

	baseNoProxy := collectNoProxy(out)

	var noProxyParts []string
	proxyActive := false
	switch proxyMode {
	case "":
	case netproxy.Direct:
		out = stripProxyVars(out)
	default:
		proxyActive = true
		noProxyParts = append(noProxyParts, netproxy.DefaultNoProxy...)
		noProxyParts = append(noProxyParts, bypass...)
		noProxyParts = append(noProxyParts, baseNoProxy...)
		out = stripProxyVars(out)
		for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
			out = setEnvVar(out, k, proxyMode)
		}
	}

	varsSetProxy := false
	for _, k := range slices.Sorted(maps.Keys(e.Vars)) {
		if !validEnvKey(k) {
			continue
		}
		v := e.Vars[k]
		if netproxy.IsProxyEndpointVar(k) && strings.TrimSpace(v) != "" {
			varsSetProxy = true
		}
		if strings.EqualFold(k, "NO_PROXY") {
			noProxyParts = append(noProxyParts, v)
		}
		out = setEnvVar(out, k, v)
	}

	if proxyActive || varsSetProxy {
		if !proxyActive {
			// Proxy was configured directly via Vars; prepend loopback + bypass
			// and keep existing base NO_PROXY entries too.
			merged := append([]string{}, netproxy.DefaultNoProxy...)
			merged = append(merged, bypass...)
			merged = append(merged, baseNoProxy...)
			merged = append(merged, noProxyParts...)
			noProxyParts = merged
		}
		noProxy := netproxy.MergeNoProxy(noProxyParts...)
		out = setEnvVar(out, "NO_PROXY", noProxy)
		out = setEnvVar(out, "no_proxy", noProxy)
	}

	for _, k := range slices.Sorted(maps.Keys(extra)) {
		if !validEnvKey(k) {
			continue
		}
		out = setEnvVar(out, k, extra[k])
	}
	return out, nil
}

// Lookup returns the effective value of key from extra, then e.Vars, then the
// current process environment.
func (e Env) Lookup(key string, extra map[string]string) string {
	if v, ok := extra[key]; ok {
		return v
	}
	if v, ok := e.Vars[key]; ok {
		return v
	}
	return os.Getenv(key)
}

// Version runs binary with args (defaulting to ["--version"]) under e and
// returns the first trimmed line of combined output.
func (e Env) Version(ctx context.Context, binary string, args ...string) (string, error) {
	if args == nil {
		args = []string{"--version"}
	}
	if _, err := Find(binary); err != nil {
		return "", err
	}
	out, err := e.Output(ctx, binary, args...)
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if err != nil {
		if line != "" {
			return "", fmt.Errorf("%s: %w: %s", binary, err, line)
		}
		return "", fmt.Errorf("%s: %w", binary, err)
	}
	return line, nil
}

// Output runs binary with args under e and returns its combined stdout and stderr.
func (e Env) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd, err := e.command(ctx, binary, args...)
	if err != nil {
		return nil, err
	}
	return cmd.CombinedOutput()
}

// Stdout runs binary with args under e and returns its stdout.
func (e Env) Stdout(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd, err := e.command(ctx, binary, args...)
	if err != nil {
		return nil, err
	}
	return cmd.Output()
}

func (e Env) command(ctx context.Context, binary string, args ...string) (*exec.Cmd, error) {
	bin, err := Find(binary)
	if err != nil {
		return nil, err
	}
	env, err := e.Build(os.Environ(), nil)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = childEnv(env, bin)
	return cmd, nil
}

func validEnvKey(k string) bool {
	return k != "" && !strings.ContainsRune(k, '=')
}

func dedupEnv(env []string) []string {
	out := make([]string, 0, len(env))
	idx := make(map[string]int, len(env))
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if i, exists := idx[k]; exists {
			out[i] = kv
			continue
		}
		idx[k] = len(out)
		out = append(out, kv)
	}
	return out
}

func setEnvVar(env []string, key, value string) []string {
	entry := key + "=" + value
	for i, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && k == key {
			env[i] = entry
			return env
		}
	}
	return append(env, entry)
}

func stripProxyVars(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && netproxy.IsProxyVar(k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func collectNoProxy(env []string) []string {
	var out []string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "NO_PROXY") && strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}
