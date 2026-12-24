package proc

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestEnvBuildProxyAndBypass(t *testing.T) {
	base := []string{
		"HOME=/home/work",
		"HTTP_PROXY=http://old:1",
		"https_proxy=http://old:2",
		"NO_PROXY=.corp.local",
		"FOO=base",
	}
	e := Env{
		Proxy:  "socks5://user:pass@10.12.200.130:8504",
		Bypass: []string{"10.0.1.5"},
		Vars: map[string]string{
			"FOO":      "runtime",
			"NO_PROXY": "10.0.0.0/8",
		},
	}
	extra := map[string]string{
		"SOLAX_SERVER":  "http://10.0.1.9:8740",
		"SOLAX_SESSION": "ses_1",
		"FOO":           "session",
	}
	got, err := e.Build(base, extra)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	m := envMap(got)
	wantProxy := "socks5://user:pass@10.12.200.130:8504"
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		if m[k] != wantProxy {
			t.Errorf("%s = %q, want %q", k, m[k], wantProxy)
		}
	}
	wantNoProxy := "localhost,127.0.0.1,::1,10.0.1.5,10.0.1.9,.corp.local,10.0.0.0/8"
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if m[k] != wantNoProxy {
			t.Errorf("%s = %q, want %q", k, m[k], wantNoProxy)
		}
	}
	if m["FOO"] != "session" {
		t.Errorf("FOO = %q, want session (extra should win over Vars and base)", m["FOO"])
	}
	if m["SOLAX_SESSION"] != "ses_1" {
		t.Errorf("SOLAX_SESSION = %q, want ses_1", m["SOLAX_SESSION"])
	}
}

func TestEnvBuildDirectStripsProxy(t *testing.T) {
	base := []string{
		"HOME=/home/work",
		"HTTP_PROXY=http://old:1",
		"http_proxy=http://old:1",
		"HTTPS_PROXY=http://old:1",
		"https_proxy=http://old:1",
		"ALL_PROXY=socks5://old:1",
		"all_proxy=socks5://old:1",
		"NO_PROXY=localhost",
		"no_proxy=localhost",
	}
	got, err := (Env{Proxy: "direct"}).Build(base, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	m := envMap(got)
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		if _, ok := m[k]; ok {
			t.Errorf("direct kept %s=%q", k, m[k])
		}
	}
	if m["HOME"] != "/home/work" {
		t.Errorf("HOME = %q, want /home/work", m["HOME"])
	}
}

func TestEnvBuildVarsProxyProtectsBypass(t *testing.T) {
	base := []string{"HOME=/home/work"}
	e := Env{
		Bypass: []string{"10.0.1.5"},
		Vars:   map[string]string{"ALL_PROXY": "socks5://10.12.200.130:8504"},
	}
	got, err := e.Build(base, map[string]string{"SOLAX_SERVER": "http://10.0.1.9:8740"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	m := envMap(got)
	if m["ALL_PROXY"] != "socks5://10.12.200.130:8504" {
		t.Errorf("ALL_PROXY = %q", m["ALL_PROXY"])
	}
	wantNoProxy := "localhost,127.0.0.1,::1,10.0.1.5,10.0.1.9"
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if m[k] != wantNoProxy {
			t.Errorf("%s = %q, want %q", k, m[k], wantNoProxy)
		}
	}
}

func TestEnvBuildRejectsInvalidProxy(t *testing.T) {
	_, err := (Env{Proxy: "ftp://user:secret@127.0.0.1:21"}).Build(nil, nil)
	if err == nil {
		t.Fatal("expected error for invalid proxy")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaked credentials: %v", err)
	}
}

func TestEnvLookup(t *testing.T) {
	t.Setenv("SOLAX_TEST_KEY", "from-os")
	e := Env{Vars: map[string]string{"SOLAX_TEST_KEY": "from-runtime", "ONLY_RUNTIME": "rt"}}
	if got := e.Lookup("SOLAX_TEST_KEY", map[string]string{"SOLAX_TEST_KEY": "from-session"}); got != "from-session" {
		t.Fatalf("Lookup(extra) = %q, want from-session", got)
	}
	if got := e.Lookup("SOLAX_TEST_KEY", nil); got != "from-runtime" {
		t.Fatalf("Lookup(vars) = %q, want from-runtime", got)
	}
	if got := (Env{}).Lookup("SOLAX_TEST_KEY", nil); got != "from-os" {
		t.Fatalf("Lookup(os) = %q, want from-os", got)
	}
	if got := e.Lookup("ONLY_RUNTIME", nil); got != "rt" {
		t.Fatalf("Lookup(only runtime) = %q, want rt", got)
	}
}

func TestEnvSubprocessVersionStdoutStart(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-agent")
	writeScript(t, bin, "#!/bin/sh\necho \"$HTTPS_PROXY|$ALL_PROXY|$NO_PROXY|$CUSTOM_VAR\"\n")

	env := Env{
		Proxy:  "socks5://u:p@10.12.200.130:8504",
		Bypass: []string{"10.0.1.5"},
		Vars:   map[string]string{"CUSTOM_VAR": "from-runtime"},
	}
	want := "socks5://u:p@10.12.200.130:8504|socks5://u:p@10.12.200.130:8504|localhost,127.0.0.1,::1,10.0.1.5|from-runtime"

	v, err := env.Version(t.Context(), bin)
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if v != want {
		t.Fatalf("Version = %q, want %q", v, want)
	}

	out, err := env.Stdout(t.Context(), bin, "models")
	if err != nil {
		t.Fatalf("Stdout: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("Stdout = %q, want %q", got, want)
	}

	p, err := Start(Config{
		Binary:  bin,
		BaseEnv: env,
		Env:     map[string]string{"CUSTOM_VAR": "from-session"},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	b, _ := io.ReadAll(p.Stdout)
	if code, _ := p.Wait(); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	wantStart := "socks5://u:p@10.12.200.130:8504|socks5://u:p@10.12.200.130:8504|localhost,127.0.0.1,::1,10.0.1.5|from-session"
	if got := strings.TrimSpace(string(b)); got != wantStart {
		t.Fatalf("Start stdout = %q, want %q", got, wantStart)
	}
}
