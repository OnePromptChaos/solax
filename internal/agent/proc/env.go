package proc

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
)

var DefaultNoProxy = []string{"localhost", "127.0.0.1", "::1"}

type Env struct {
	Bypass []string
	Vars   map[string]string
}

func (e Env) Build(base []string, extra map[string]string) ([]string, error) {
	out := dedupEnv(base)

	var bypass []string
	for _, b := range e.Bypass {
		if b = strings.TrimSpace(b); b != "" {
			bypass = append(bypass, b)
		}
	}
	if h := BypassHost(extra["SOLAX_SERVER"]); h != "" {
		bypass = append(bypass, h)
	}

	baseNoProxy := collectNoProxy(out)

	var noProxyParts []string
	varsSetProxy := false
	for _, k := range slices.Sorted(maps.Keys(e.Vars)) {
		if !validEnvKey(k) {
			continue
		}
		v := e.Vars[k]
		if isProxyEndpointVar(k) && strings.TrimSpace(v) != "" {
			varsSetProxy = true
		}
		if strings.EqualFold(k, "NO_PROXY") {
			noProxyParts = append(noProxyParts, v)
		}
		out = setEnvVar(out, k, v)
	}

	if varsSetProxy {
		merged := append([]string{}, DefaultNoProxy...)
		merged = append(merged, bypass...)
		merged = append(merged, baseNoProxy...)
		merged = append(merged, noProxyParts...)
		noProxy := mergeNoProxy(merged...)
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

func BypassHost(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Hostname())
}

func (e Env) Lookup(key string, extra map[string]string) string {
	if v, ok := extra[key]; ok {
		return v
	}
	if v, ok := e.Vars[key]; ok {
		return v
	}
	return os.Getenv(key)
}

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

func (e Env) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd, err := e.command(ctx, binary, args...)
	if err != nil {
		return nil, err
	}
	return cmd.CombinedOutput()
}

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
	return k != "" && !strings.ContainsAny(k, "=\x00 \t\r\n")
}

func isProxyEndpointVar(key string) bool {
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		return true
	default:
		return false
	}
}

func mergeNoProxy(items ...string) string {
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		for _, part := range strings.Split(item, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key := strings.ToLower(part)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, part)
		}
	}
	return strings.Join(out, ",")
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

func collectNoProxy(env []string) []string {
	var out []string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "NO_PROXY") && strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}
