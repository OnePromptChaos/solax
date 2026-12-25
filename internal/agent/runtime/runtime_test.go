package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestBuildClaudeCompatible(t *testing.T) {
	ds, err := Build(Options{Runtimes: localconfig.Runtimes{ClaudeCompatible: []string{"mycc", "/opt/tools/other-cc"}}})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []protocol.Kind
	for _, d := range ds {
		kinds = append(kinds, d.Kind())
	}
	want := []protocol.Kind{protocol.KindPi, protocol.KindCodex, protocol.KindClaude, protocol.KindAgy, "mycc", "other-cc"}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", kinds, want)
		}
	}
	for _, bad := range [][]string{{"My CC"}, {"/x/codex"}, {"pi"}, {"/x/agy"}, {"claude"}, {"/opt/real/claude"}, {"mycc", "/y/mycc"}} {
		if _, err := Build(Options{Runtimes: localconfig.Runtimes{ClaudeCompatible: bad}}); err == nil {
			t.Errorf("Build(%q) has no error", bad)
		}
	}
}

func TestBuildRuntimeOverrides(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	agyBin := filepath.Join(dir, "custom-agy")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo \"agy:$HTTPS_PROXY|$NO_PROXY|$CUSTOM\"; exit 0; fi\n" +
		"if [ \"$1\" = \"models\" ]; then printf 'm1\\tModel %s\\n' \"$HTTPS_PROXY\"; exit 0; fi\n" +
		"exit 1\n"
	if err := os.WriteFile(agyBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	claudeBin := filepath.Join(dir, "custom-claude")
	if err := os.WriteFile(claudeBin, []byte("#!/bin/sh\necho \"cl:$HTTPS_PROXY\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ds, err := Build(Options{
		Bypass: []string{"10.0.1.5"},
		Runtimes: localconfig.Runtimes{
			Config: map[string]localconfig.RuntimeConfig{
				"agy": {
					Binary: agyBin,
					Env: map[string]string{
						"HTTPS_PROXY": "http://127.0.0.1:7890",
						"CUSTOM":      "ok",
						"NO_PROXY":    "10.0.0.0/8",
					},
				},
				"claude": {
					Binary: claudeBin,
					Env:    map[string]string{"HTTPS_PROXY": ""},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	agyRT, err := agent.Find(ds, protocol.KindAgy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := agyRT.Probe(t.Context())
	if err != nil || !p.OK {
		t.Fatalf("agy Probe = %+v, err = %v", p, err)
	}
	wantVer := "agy:http://127.0.0.1:7890|localhost,127.0.0.1,::1,10.0.1.5,10.0.0.0/8|ok"
	if p.Version != wantVer {
		t.Fatalf("agy Version = %q, want %q", p.Version, wantVer)
	}
	if len(p.Models) != 1 || p.Models[0].Name != "Model http://127.0.0.1:7890" {
		t.Fatalf("agy Models = %+v", p.Models)
	}

	claudeRT, err := agent.Find(ds, protocol.KindClaude)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := claudeRT.Probe(t.Context())
	if err != nil || !cp.OK {
		t.Fatalf("claude Probe = %+v, err = %v", cp, err)
	}
	if cp.Version != "cl:" {
		t.Fatalf("claude Version = %q, want empty HTTPS_PROXY", cp.Version)
	}

	if _, err := Build(Options{Runtimes: localconfig.Runtimes{
		Config: map[string]localconfig.RuntimeConfig{"unknown-rt": {Binary: "/bin/x"}},
	}}); err == nil || !strings.Contains(err.Error(), "unknown runtime") {
		t.Fatalf("Build(unknown runtime) = %v, want unknown runtime error", err)
	}
}

func TestBuildForkUsesClaudePlugin(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	forkBin := filepath.Join(dir, "mycc")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"" + argsFile + "\"\ncat >/dev/null\n"
	if err := os.WriteFile(forkBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ds, err := Build(Options{
		Runtimes: localconfig.Runtimes{ClaudeCompatible: []string{forkBin}},
		Plugin:   func(k protocol.Kind) string { return "/plugins/" + string(k) },
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	fork, err := agent.Find(ds, "mycc")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := fork.Start(t.Context(), agent.SessionSpec{SessionID: "ses_1", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Close(t.Context())
	for range sess.Events() {
	}
	b, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "--plugin-dir /plugins/claude") {
		t.Fatalf("fork args = %q, want --plugin-dir /plugins/claude", string(b))
	}
}
