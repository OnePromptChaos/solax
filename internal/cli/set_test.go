package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSetRuntimeAndConfigMasking(t *testing.T) {
	home := t.TempDir()
	t.Setenv(localconfig.EnvHome, home)

	out, err := run(t, "set", "runtime", "agy",
		"--binary", "~/bin/agy-wrap",
		"--env", "HTTPS_PROXY=http://u:secret@127.0.0.1:7890",
		"--env", "NO_PROXY=10.0.0.0/8",
		"--env", "API_TOKEN=secret_token_9999",
		"--env", "ALL_PROXY=socks5://u:p@10.12.200.131:8504",
	)
	if err != nil {
		t.Fatalf("set runtime agy: %v", err)
	}
	if !strings.Contains(out, "runtime agy updated") {
		t.Fatalf("stdout = %q", out)
	}

	p := localconfig.Paths{Dir: home}
	cfg, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	rc := cfg.Runtimes.Config["agy"]
	if rc.Binary != "~/bin/agy-wrap" || rc.Env["HTTPS_PROXY"] != "http://u:secret@127.0.0.1:7890" || rc.Env["NO_PROXY"] != "10.0.0.0/8" || rc.Env["API_TOKEN"] != "secret_token_9999" {
		t.Fatalf("saved agy config = %+v", rc)
	}

	textOut, err := run(t, "config")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	for _, secret := range []string{"secret_token_9999", "u:secret", "u:p@"} {
		if strings.Contains(textOut, secret) {
			t.Errorf("solax config leaked %q:\n%s", secret, textOut)
		}
	}
	for _, want := range []string{
		"binary=~/bin/agy-wrap",
		"env.HTTPS_PROXY=http://****@127.0.0.1:7890",
		"env.NO_PROXY=10.0.0.0/8",
		"env.ALL_PROXY=socks5://****@10.12.200.131:8504",
	} {
		if !strings.Contains(textOut, want) {
			t.Errorf("solax config missing %q:\n%s", want, textOut)
		}
	}

	jsonOut, err := run(t, "--json", "config")
	if err != nil {
		t.Fatalf("config --json: %v", err)
	}
	for _, secret := range []string{"secret_token_9999", "u:secret", "u:p@"} {
		if strings.Contains(jsonOut, secret) {
			t.Errorf("solax config --json leaked %q:\n%s", secret, jsonOut)
		}
	}
	var view configView
	if err := json.Unmarshal([]byte(jsonOut), &view); err != nil {
		t.Fatalf("unmarshal config --json: %v", err)
	}
	if got := view.Config.Runtimes.Config["agy"].Env["HTTPS_PROXY"]; got != "http://****@127.0.0.1:7890" {
		t.Fatalf("json agy HTTPS_PROXY = %q", got)
	}

	if _, err := run(t, "set", "runtime", "agy", "--clear-binary",
		"--unset-env", "HTTPS_PROXY", "--unset-env", "NO_PROXY",
		"--unset-env", "API_TOKEN", "--unset-env", "ALL_PROXY"); err != nil {
		t.Fatalf("clear agy: %v", err)
	}
	cfg, err = p.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Runtimes.Config) != 0 {
		t.Fatalf("after clearing, Runtimes = %+v, want empty", cfg.Runtimes)
	}
}

func TestSetRuntimeValidationErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv(localconfig.EnvHome, home)

	cases := [][]string{
		{"set", "runtime", "agy"},
		{"set", "runtime", "agy", "--binary", "/bin/agy", "--clear-binary"},
		{"set", "runtime", "agy", "--env", "NO_EQUALS"},
		{"set", "runtime", "agy", "--env", "BAD KEY=1"},
		{"set", "runtime", "unknown-rt", "--env", "A=1"},
		{"set", "runtime", "BAD NAME", "--env", "A=1"},
	}
	for _, args := range cases {
		if _, err := run(t, args...); err == nil {
			t.Errorf("accepted invalid args %v", args)
		}
	}
}

func TestTryRuntimesUsesConfigTOML(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	home := t.TempDir()
	t.Setenv(localconfig.EnvHome, home)

	bin := filepath.Join(home, "fake-agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$HTTPS_PROXY|$NO_PROXY\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := localconfig.Paths{Dir: home}
	if err := p.Save(localconfig.Config{
		Backend: localconfig.Backend{URL: "http://10.0.1.5:8740"},
		Runtimes: localconfig.Runtimes{
			Config: map[string]localconfig.RuntimeConfig{
				"agy": {
					Binary: bin,
					Env:    map[string]string{"HTTPS_PROXY": "http://127.0.0.1:7890"},
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	ds, err := tryRuntimes()
	if err != nil {
		t.Fatalf("tryRuntimes: %v", err)
	}
	drv, err := agent.Find(ds, protocol.KindAgy)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := drv.Probe(t.Context())
	if err != nil || !pr.OK {
		t.Fatalf("Probe = %+v, err = %v", pr, err)
	}
	want := "http://127.0.0.1:7890|localhost,127.0.0.1,::1,10.0.1.5"
	if pr.Version != want {
		t.Fatalf("Version = %q, want %q", pr.Version, want)
	}
}
