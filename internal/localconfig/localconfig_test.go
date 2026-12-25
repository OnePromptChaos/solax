package localconfig

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestWithDefaultsExpandsHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory: %v", err)
	}
	p := Paths{Dir: t.TempDir()}
	c := Config{
		Machine: Machine{StateDir: "~/x"},
	}
	got := c.withDefaults(p)

	if want := filepath.Join(home, "x"); got.Machine.StateDir != want {
		t.Errorf("StateDir = %q, want %q", got.Machine.StateDir, want)
	}
	if want := filepath.Join(home, "codes", "api"); ExpandHome("~/codes/api") != want {
		t.Errorf("ExpandHome = %q, want %q", ExpandHome("~/codes/api"), want)
	}
	if ExpandHome("/srv/code") != "/srv/code" {
		t.Errorf("absolute path changed")
	}
}

func TestLoadIgnoresLegacyMaxSessions(t *testing.T) {
	p := Paths{Dir: t.TempDir()}
	raw := "[backend]\nurl = 'https://example.com'\n\n[machine]\nname = 'dev'\nmax_sessions = 4\n"
	if err := os.WriteFile(p.Config(), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := p.LoadEffective()
	if err != nil {
		t.Fatalf("LoadEffective: %v", err)
	}
	if cfg.Machine.Name != "dev" || cfg.Backend.URL != "https://example.com" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestSaveConcurrent(t *testing.T) {
	p := Paths{Dir: t.TempDir()}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := p.Save(Config{Backend: Backend{URL: "https://example.com"}}); err != nil {
				t.Errorf("Save: %v", err)
			}
		})
	}
	wg.Wait()

	b, err := os.ReadFile(p.Config())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "https://example.com") {
		t.Fatalf("config.toml does not hold the value:\n%s", b)
	}
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".solax-") {
			t.Fatalf("left temp file %q", e.Name())
		}
	}
}

func TestWriteTOMLMode(t *testing.T) {
	p := Paths{Dir: t.TempDir()}
	if err := p.Save(Config{Backend: Backend{URL: "https://example.com"}}); err != nil {
		t.Fatal(err)
	}
	if err := p.SaveCredentials(Credentials{ClientToken: "sxc_x"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{p.Config(), p.Credentials()} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := st.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s mode = %o, want 600", path, mode)
		}
	}
}

func TestRuntimesConfigRoundTripAndValidate(t *testing.T) {
	p := Paths{Dir: t.TempDir()}
	want := Config{
		Backend: Backend{URL: "http://10.0.1.5:8740"},
		Runtimes: Runtimes{
			ClaudeCompatible: []string{"mycc"},
			Config: map[string]protocol.RuntimeConfig{
				"agy": {
					Binary: "~/bin/agy-wrap",
					Env: map[string]string{
						"HTTPS_PROXY": "http://127.0.0.1:7890",
						"NO_PROXY":    "10.0.0.0/8",
						"CUSTOM":      "1",
					},
				},
				"claude": {
					Env: map[string]string{"HTTPS_PROXY": ""},
				},
			},
		},
	}
	if err := want.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := p.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := p.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	agy := got.Runtimes.Resolve("agy")
	if agy.Binary != "~/bin/agy-wrap" || agy.Env["HTTPS_PROXY"] != "http://127.0.0.1:7890" || agy.Env["NO_PROXY"] != "10.0.0.0/8" {
		t.Fatalf("Resolve(agy) = %+v", agy)
	}
	if cl := got.Runtimes.Resolve("claude"); len(cl.Env) != 1 || cl.Env["HTTPS_PROXY"] != "" {
		t.Fatalf("Resolve(claude) = %+v, want empty HTTPS_PROXY override", cl)
	}
	if cx := got.Runtimes.Resolve("codex"); !cx.IsZero() {
		t.Fatalf("Resolve(codex) = %+v, want zero", cx)
	}

	bad := []Runtimes{
		{Config: map[string]protocol.RuntimeConfig{"BAD": {Binary: "/bin/x"}}},
		{Config: map[string]protocol.RuntimeConfig{"agy": {Env: map[string]string{"": "1"}}}},
		{Config: map[string]protocol.RuntimeConfig{"agy": {Env: map[string]string{"A=B": "1"}}}},
		{Config: map[string]protocol.RuntimeConfig{"agy": {Env: map[string]string{"A B": "1"}}}},
		{Config: map[string]protocol.RuntimeConfig{"agy": {Env: map[string]string{"A": "x\x00y"}}}},
	}
	for _, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want error", r)
		}
	}
}
