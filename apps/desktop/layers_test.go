package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const (
	appModule   = "github.com/austiecodes/solax/apps/desktop"
	solaxModule = "github.com/austiecodes/solax"
	mygoModule  = "github.com/egoist/mygo"
)

var layerAllow = map[string][]string{
	"data/*":       {"pkg/*", "data/*"},
	"data/profile": {"pkg/*", "data/*", "localconfig"},
	"kit/*":        {"mygo", "locales", "pkg/protocol", "pkg/command", "pkg/acp", "route", "actions", "kit/*"},
	"shell":        {"mygo", "locales", "pkg/protocol", "data/inbox", "data/local", "data/remote", "data/work", "kit/*", "actions", "route"},
	"feature/*":    {"mygo", "locales", "pkg/*", "data/*", "kit/*", "actions", "route"},
	"actions":      nil,
	"route":        nil,
	"locales":      {"mygo"},
	"main":         {"mygo", "locales", "pkg/*", "data/*", "kit/*", "shell", "feature/*", "actions", "route"},
}

var kitForbiddenStd = []string{"os/exec", "reflect"}

func layerViolation(pkg, imp string) string {
	from, to := importGroup(pkg), importGroup(imp)
	allow, ok := layerRule(from)
	switch {
	case !ok:
		return from + " is not in a known layer"
	case strings.HasPrefix(from, "kit/") && slices.Contains(kitForbiddenStd, imp):
		return from + " must not import " + imp
	case to == "std" || to == from || allows(allow, to):
		return ""
	case len(allow) == 0:
		return from + " may import only the standard library"
	}
	return from + " must not import " + to
}

func layerRule(group string) ([]string, bool) {
	if allow, ok := layerAllow[group]; ok {
		return allow, true
	}
	layer, _, ok := strings.Cut(group, "/")
	if !ok {
		return nil, false
	}
	allow, ok := layerAllow[layer+"/*"]
	return allow, ok
}

func allows(allow []string, group string) bool {
	return slices.ContainsFunc(allow, func(a string) bool {
		prefix, wild := strings.CutSuffix(a, "*")
		return a == group || wild && strings.HasPrefix(group, prefix)
	})
}

func importGroup(p string) string {
	if p == appModule {
		return "main"
	}
	if rel, ok := strings.CutPrefix(p, appModule+"/"); ok {
		return appGroup(rel)
	}
	if p == mygoModule || strings.HasPrefix(p, mygoModule+"/") {
		return "mygo"
	}
	if rel, ok := strings.CutPrefix(p, solaxModule+"/"); ok {
		switch elems := strings.Split(rel, "/"); {
		case elems[0] == "pkg" && len(elems) > 1:
			return "pkg/" + elems[1]
		case rel == "internal/localconfig":
			return "localconfig"
		}
		return "solax/" + rel
	}
	if first, _, _ := strings.Cut(p, "/"); !strings.Contains(first, ".") {
		return "std"
	}
	return "third-party"
}

func appGroup(rel string) string {
	elems := strings.Split(rel, "/")
	if elems[0] == "locales" {
		return "locales"
	}
	if elems[0] != "internal" || len(elems) < 2 {
		return rel
	}
	switch elems[1] {
	case "shell", "actions", "route":
		return elems[1]
	case "data", "kit", "feature":
		if len(elems) > 2 {
			return elems[1] + "/" + elems[2]
		}
	}
	return rel
}

func TestLayers(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go binary not found")
	}
	out, err := exec.Command("go", "list", "-json=ImportPath,Imports,TestImports,XTestImports", "./...").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("go list: %v\n%s", err, ee.Stderr)
		}
		t.Fatalf("go list: %v", err)
	}

	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p struct {
			ImportPath   string
			Imports      []string
			TestImports  []string
			XTestImports []string
		}
		if err := dec.Decode(&p); err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		if _, ok := layerRule(importGroup(p.ImportPath)); !ok {
			t.Errorf("%s is not in a known layer", p.ImportPath)
			continue
		}
		imports := slices.Concat(p.Imports, p.TestImports, p.XTestImports)
		slices.Sort(imports)
		for _, imp := range slices.Compact(imports) {
			if rule := layerViolation(p.ImportPath, imp); rule != "" {
				t.Errorf("%s imports %s (%s)", p.ImportPath, imp, rule)
			}
		}
	}
}

func TestLayerRules(t *testing.T) {
	const (
		app    = appModule + "/"
		pkg    = solaxModule + "/pkg/"
		mygo   = mygoModule
		config = solaxModule + "/internal/localconfig"
	)
	tests := []struct {
		pkg, imp string
		want     string
	}{
		{app + "internal/data/remote", "encoding/json", ""},
		{app + "internal/data/remote", pkg + "client", ""},
		{app + "internal/data/remote", app + "internal/data/profile", ""},
		{app + "internal/data/profile", config, ""},
		{app + "internal/data/remote", config, "data/remote must not import localconfig"},
		{app + "internal/data/remote", mygo + "/ui", "data/remote must not import mygo"},
		{app + "internal/data/remote", app + "locales", "data/remote must not import locales"},
		{app + "internal/data/remote", app + "internal/kit/theme", "data/remote must not import kit/theme"},
		{app + "internal/data/remote", app + "internal/shell", "data/remote must not import shell"},
		{app + "internal/data/remote", app + "internal/feature/tasks", "data/remote must not import feature/tasks"},
		{app + "internal/data/remote", app + "internal/actions", "data/remote must not import actions"},
		{app + "internal/data/remote", app + "internal/route", "data/remote must not import route"},
		{app + "internal/data/remote/remotetest", app + "internal/data/remote", ""},
		{app + "internal/data/remote/remotetest", pkg + "command", ""},
		{app + "internal/data/remote/remotetest", mygo + "/ui", "data/remote must not import mygo"},
		{app + "internal/data/remote/remotetest", app + "locales", "data/remote must not import locales"},
		{app + "internal/feature/tasks", app + "internal/data/remote/remotetest", ""},
		{appModule, app + "internal/data/remote/remotetest", ""},

		{app + "internal/kit/widget", mygo + "/ui", ""},
		{app + "internal/kit/widget", app + "internal/kit/theme", ""},
		{app + "internal/kit/text", app + "internal/actions", ""},
		{app + "internal/kit/text", app + "locales", ""},
		{app + "internal/kit/transcript", pkg + "command", ""},
		{app + "internal/kit/transcript", pkg + "acp/v2", ""},
		{app + "internal/kit/widget", pkg + "acp/v2/optional", ""},
		{app + "internal/kit/text", pkg + "protocol", ""},
		{app + "internal/kit/widget", app + "internal/route", ""},
		{app + "internal/kit/widget", pkg + "client", "kit/widget must not import pkg/client"},
		{app + "internal/kit/widget", app + "internal/data/remote", "kit/widget must not import data/remote"},
		{app + "internal/kit/widget", app + "internal/shell", "kit/widget must not import shell"},
		{app + "internal/kit/widget", app + "internal/feature/chat", "kit/widget must not import feature/chat"},
		{app + "internal/kit/transcript", "os/exec", "kit/transcript must not import os/exec"},
		{app + "internal/kit/transcript", "reflect", "kit/transcript must not import reflect"},

		{app + "internal/shell", mygo + "/ui", ""},
		{app + "internal/shell", pkg + "protocol", ""},
		{app + "internal/shell", app + "internal/data/remote", ""},
		{app + "internal/shell", app + "internal/kit/widget", ""},
		{app + "internal/shell", app + "internal/actions", ""},
		{app + "internal/shell", app + "internal/route", ""},
		{app + "internal/shell", pkg + "client", "shell must not import pkg/client"},
		{app + "internal/shell", app + "internal/data/profile", "shell must not import data/profile"},
		{app + "internal/shell", app + "internal/feature/tasks", "shell must not import feature/tasks"},

		{app + "internal/feature/tasks", mygo + "/ui", ""},
		{app + "internal/feature/tasks", app + "locales", ""},
		{app + "internal/feature/tasks", pkg + "client", ""},
		{app + "internal/feature/tasks", app + "internal/data/remote", ""},
		{app + "internal/feature/tasks", app + "internal/kit/widget", ""},
		{app + "internal/feature/tasks", app + "internal/route", ""},
		{app + "internal/feature/tasks/list", app + "internal/feature/tasks", ""},
		{app + "internal/feature/tasks", app + "internal/feature/chat", "feature/tasks must not import feature/chat"},
		{app + "internal/feature/tasks", app + "internal/shell", "feature/tasks must not import shell"},
		{app + "internal/feature/tasks", solaxModule + "/internal/server", "feature/tasks must not import solax/internal/server"},

		{app + "internal/actions", "runtime", ""},
		{app + "internal/route", "fmt", ""},
		{app + "internal/actions", pkg + "protocol", "actions may import only the standard library"},
		{app + "internal/actions", mygo, "actions may import only the standard library"},
		{app + "internal/actions", app + "internal/route", "actions may import only the standard library"},
		{app + "internal/route", app + "locales", "route may import only the standard library"},
		{app + "internal/route", app + "internal/data/remote", "route may import only the standard library"},

		{app + "locales", "embed", ""},
		{app + "locales", mygo + "/locales/zh-Hans", ""},
		{app + "locales", pkg + "protocol", "locales must not import pkg/protocol"},
		{app + "locales", app + "internal/actions", "locales must not import actions"},

		{appModule, mygo + "/ui/markdown", ""},
		{appModule, pkg + "client", ""},
		{appModule, app + "internal/data/profile", ""},
		{appModule, app + "internal/shell", ""},
		{appModule, app + "internal/feature/tasks", ""},
		{appModule, config, "main must not import localconfig"},
		{appModule, "github.com/stretchr/testify/require", "main must not import third-party"},
		{app + "internal/data/profile", "golang.org/x/sys/unix", "data/profile must not import third-party"},

		{app + "internal/profile", "os", "internal/profile is not in a known layer"},
		{app + "internal/data", "os", "internal/data is not in a known layer"},
	}
	for _, tt := range tests {
		if got := layerViolation(tt.pkg, tt.imp); got != tt.want {
			t.Errorf("layerViolation(%q, %q) = %q, want %q", tt.pkg, tt.imp, got, tt.want)
		}
	}
}
