package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

var InstallDirs = []string{
	"~/.local/bin",
	"~/.gemini/antigravity/bin",
	"~/Library/Application Support/Antigravity/bin",
	"~/.claude/local",
	"~/bin",
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"~/.bun/bin",
	"~/.npm-global/bin",
	"~/.volta/bin",
	"~/.nvm/versions/node/*/bin",
}

var ErrNotFound = errors.New("not found on the PATH or in the usual install folders")

func Find(name string) (string, error) {
	if strings.ContainsRune(name, '/') {
		p := expandHome(name)
		if !executable(p) {
			return "", fmt.Errorf("%s: %w", name, ErrNotFound)
		}
		return p, nil
	}
	if p, err := exec.LookPath(name); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs, nil
		}
		return p, nil
	}
	for _, d := range InstallDirs {
		for _, dir := range globDirs(expandHome(d)) {
			if p := filepath.Join(dir, name); executable(p) {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%s: %w", name, ErrNotFound)
}

func Fingerprint(name string) string {
	p, err := Find(name)
	if err != nil {
		return name + ":missing"
	}
	st, err := os.Stat(p)
	if err != nil {
		return p + ":missing"
	}
	return fmt.Sprintf("%s:%d:%d", p, st.Size(), st.ModTime().UnixNano())
}

func FileFingerprint(paths ...string) string {
	var b strings.Builder
	for i, raw := range paths {
		if i > 0 {
			b.WriteByte('|')
		}
		p := expandHome(raw)
		st, err := os.Stat(p)
		if err != nil {
			b.WriteString(raw)
			b.WriteString(":missing")
			continue
		}
		fmt.Fprintf(&b, "%s:%d:%d", p, st.Size(), st.ModTime().UnixNano())
	}
	return b.String()
}

func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

func globDirs(pattern string) []string {
	if !strings.Contains(pattern, "*") {
		return []string{pattern}
	}
	matches, _ := filepath.Glob(pattern)
	slices.SortFunc(matches, func(a, b string) int { return compareVersions(b, a) })
	return matches
}

func compareVersions(a, b string) int {
	na, nb := numbers(a), numbers(b)
	for i := 0; i < min(len(na), len(nb)); i++ {
		if na[i] != nb[i] {
			return na[i] - nb[i]
		}
	}
	return len(na) - len(nb)
}

func numbers(s string) []int {
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		n, _ := strconv.Atoi(f)
		out = append(out, n)
	}
	return out
}

func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, strings.TrimPrefix(p[1:], "/"))
}

func childEnv(env []string, bin string) []string {
	dirs := []string{filepath.Dir(bin)}
	for _, d := range InstallDirs {
		if found := globDirs(expandHome(d)); len(found) > 0 && isDir(found[0]) {
			dirs = append(dirs, found[0])
		}
	}
	return pathWith(env, dirs...)
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func pathWith(env []string, dirs ...string) []string {
	i := len(env) - 1
	for ; i >= 0 && !strings.HasPrefix(env[i], "PATH="); i-- {
	}
	var have []string
	if i >= 0 {
		have = filepath.SplitList(strings.TrimPrefix(env[i], "PATH="))
	}
	var add []string
	for _, d := range dirs {
		if d != "" && d != "." && !slices.Contains(have, d) && !slices.Contains(add, d) {
			add = append(add, d)
		}
	}
	if len(add) == 0 {
		return env
	}
	path := strings.Join(slices.Concat(have, add), string(os.PathListSeparator))
	if i < 0 {
		return append(slices.Clone(env), "PATH="+path)
	}
	out := slices.Clone(env)
	out[i] = "PATH=" + path
	return out
}
