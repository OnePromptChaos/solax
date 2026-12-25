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

func TestEnvBuildPrecedenceAndNoProxyBypass(t *testing.T) {
	base := []string{
		"HOME=/home/work",
		"HTTP_PROXY=http://old:1",
		"NO_PROXY=.corp.local",
		"FOO=base",
	}
	e := Env{
		Bypass: []string{"10.0.1.5"},
		Vars: map[string]string{
			"HTTP_PROXY":  "http://127.0.0.1:7890",
			"HTTPS_PROXY": "http://127.0.0.1:7890",
			"FOO":         "runtime",
			"NO_PROXY":    "10.0.0.0/8",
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
	if m["HTTP_PROXY"] != "http://127.0.0.1:7890" || m["HTTPS_PROXY"] != "http://127.0.0.1:7890" {
		t.Errorf("proxy vars = (%q, %q)", m["HTTP_PROXY"], m["HTTPS_PROXY"])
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

func TestEnvBuildEmptyVarOverridesInherited(t *testing.T) {
	base := []string{
		"HOME=/home/work",
		"HTTPS_PROXY=http://inherited:8080",
	}
	got, err := (Env{Vars: map[string]string{"HTTPS_PROXY": ""}}).Build(base, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	m := envMap(got)
	if m["HTTPS_PROXY"] != "" {
		t.Errorf("HTTPS_PROXY = %q, want empty override", m["HTTPS_PROXY"])
	}
	if _, ok := m["NO_PROXY"]; ok {
		t.Errorf("empty HTTPS_PROXY should not inject NO_PROXY, got %q", m["NO_PROXY"])
	}
}

func TestBypassHost(t *testing.T) {
	cases := map[string]string{
		"http://10.0.1.5:8740":   "10.0.1.5",
		"https://solax.corp:443": "solax.corp",
		"127.0.0.1:8740":         "127.0.0.1",
		"":                       "",
	}
	for in, want := range cases {
		if got := BypassHost(in); got != want {
			t.Errorf("BypassHost(%q) = %q, want %q", in, got, want)
		}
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
	writeScript(t, bin, "#!/bin/sh\necho \"$HTTPS_PROXY|$NO_PROXY|$CUSTOM_VAR\"\n")

	env := Env{
		Bypass: []string{"10.0.1.5"},
		Vars: map[string]string{
			"HTTPS_PROXY": "http://127.0.0.1:7890",
			"CUSTOM_VAR":  "from-runtime",
		},
	}
	want := "http://127.0.0.1:7890|localhost,127.0.0.1,::1,10.0.1.5|from-runtime"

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
	wantStart := "http://127.0.0.1:7890|localhost,127.0.0.1,::1,10.0.1.5|from-session"
	if got := strings.TrimSpace(string(b)); got != wantStart {
		t.Fatalf("Start stdout = %q, want %q", got, wantStart)
	}
}
