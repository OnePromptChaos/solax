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
		"--proxy", "socks5://83uf9ebx:YA6W1o7srYwS@10.12.200.130:8504",
		"--binary", "~/bin/agy-wrap",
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

	out, err = run(t, "set", "runtime", "default", "--proxy", "http://u:secret@127.0.0.1:7890")
	if err != nil {
		t.Fatalf("set runtime default: %v", err)
	}
	if strings.Contains(out, "secret") || !strings.Contains(out, "http://****@127.0.0.1:7890") {
		t.Fatalf("default proxy output leaked or missed redaction: %q", out)
	}

	// Verify raw config.toml holds the exact unredacted values.
	p := localconfig.Paths{Dir: home}
	cfg, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtimes.Proxy != "http://u:secret@127.0.0.1:7890" {
		t.Fatalf("saved default proxy = %q", cfg.Runtimes.Proxy)
	}
	rc := cfg.Runtimes.Config["agy"]
	if rc.Proxy != "socks5://83uf9ebx:YA6W1o7srYwS@10.12.200.130:8504" || rc.Binary != "~/bin/agy-wrap" || rc.Env["NO_PROXY"] != "10.0.0.0/8" || rc.Env["API_TOKEN"] != "secret_token_9999" {
		t.Fatalf("saved agy config = %+v", rc)
	}

	// Verify `solax config` text output masks secrets.
	textOut, err := run(t, "config")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	for _, secret := range []string{"YA6W1o7srYwS", "83uf9ebx", "secret_token_9999", "u:secret", "u:p@"} {
		if strings.Contains(textOut, secret) {
			t.Errorf("solax config leaked %q:\n%s", secret, textOut)
		}
	}
	for _, want := range []string{
		"http://****@127.0.0.1:7890",
		"proxy=socks5://****@10.12.200.130:8504",
		"binary=~/bin/agy-wrap",
		"env.NO_PROXY=10.0.0.0/8",
		"env.ALL_PROXY=socks5://****@10.12.200.131:8504",
	} {
		if !strings.Contains(textOut, want) {
			t.Errorf("solax config missing %q:\n%s", want, textOut)
		}
	}

	// Verify `solax config --json` also masks secrets.
	jsonOut, err := run(t, "--json", "config")
	if err != nil {
		t.Fatalf("config --json: %v", err)
	}
	for _, secret := range []string{"YA6W1o7srYwS", "83uf9ebx", "secret_token_9999", "u:secret", "u:p@"} {
		if strings.Contains(jsonOut, secret) {
			t.Errorf("solax config --json leaked %q:\n%s", secret, jsonOut)
		}
	}
	var view configView
	if err := json.Unmarshal([]byte(jsonOut), &view); err != nil {
		t.Fatalf("unmarshal config --json: %v", err)
	}
	if view.Config.Runtimes.Proxy != "http://****@127.0.0.1:7890" {
		t.Fatalf("json default proxy = %q", view.Config.Runtimes.Proxy)
	}
	if got := view.Config.Runtimes.Config["agy"].Proxy; got != "socks5://****@10.12.200.130:8504" {
		t.Fatalf("json agy proxy = %q", got)
	}

	// Clearing all settings prunes the runtime table cleanly.
	if _, err := run(t, "set", "runtime", "agy", "--clear-proxy", "--clear-binary", "--unset-env", "NO_PROXY", "--unset-env", "API_TOKEN", "--unset-env", "ALL_PROXY"); err != nil {
		t.Fatalf("clear agy: %v", err)
	}
	if _, err := run(t, "set", "runtime", "default", "--clear-proxy"); err != nil {
		t.Fatalf("clear default: %v", err)
	}
	cfg, err = p.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtimes.Proxy != "" || len(cfg.Runtimes.Config) != 0 {
		t.Fatalf("after clearing, Runtimes = %+v, want empty", cfg.Runtimes)
	}
}

func TestSetRuntimeValidationErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv(localconfig.EnvHome, home)

	cases := [][]string{
		{"set", "runtime", "agy"},
		{"set", "runtime", "agy", "--proxy", "http://127.0.0.1:7890", "--clear-proxy"},
		{"set", "runtime", "agy", "--binary", "/bin/agy", "--clear-binary"},
		{"set", "runtime", "agy", "--proxy", "ftp://user:secret@bad:21"},
		{"set", "runtime", "agy", "--env", "NO_EQUALS"},
		{"set", "runtime", "default", "--binary", "/bin/x"},
		{"set", "runtime", "default", "--env", "A=1"},
		{"set", "runtime", "unknown-rt", "--proxy", "direct"},
		{"set", "runtime", "BAD NAME", "--proxy", "direct"},
	}
	for _, args := range cases {
		_, err := run(t, args...)
		if err == nil {
			t.Errorf("accepted invalid args %v", args)
			continue
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("error for %v leaked secret: %v", args, err)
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
					Proxy:  "socks5://u:p@10.12.200.130:8504",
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
	want := "socks5://u:p@10.12.200.130:8504|localhost,127.0.0.1,::1,10.0.1.5"
	if pr.Version != want {
		t.Fatalf("Version = %q, want %q", pr.Version, want)
	}
}
