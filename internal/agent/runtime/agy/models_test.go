package agy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
)

func TestParseAgyModels(t *testing.T) {
	raw := "Fetching available models...\n" +
		"gemini-4-neon-high\tGemini 4 Neon (High)\n" +
		"claude-opus-5-5-medium         Claude Opus 5.5 (Medium)\n" +
		"gemini-4-neon-high\tDuplicate\n"
	got := parseAgyModels([]byte(raw))
	if len(got) != 2 {
		t.Fatalf("got %+v, want 2", got)
	}
	if got[0].ID != "gemini-4-neon-high" || got[0].Name != "Gemini 4 Neon (High)" {
		t.Fatalf("got[0] = %+v", got[0])
	}
	if got[1].ID != "claude-opus-5-5-medium" || got[1].Name != "Claude Opus 5.5 (Medium)" {
		t.Fatalf("got[1] = %+v", got[1])
	}
}

func TestProbeDiscoversModels(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.5.30"
  exit 0
fi
if [ "$1" = "models" ]; then
  echo "Fetching available models..." >&2
  printf 'gemini-4-neon-high\tGemini 4 Neon (High)\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := New(Config{Binary: bin}).Probe(ctx)
	if err != nil || !p.OK {
		t.Fatalf("Probe = %+v, err = %v", p, err)
	}
	if len(p.Models) != 1 || p.Models[0].ID != "gemini-4-neon-high" {
		t.Fatalf("Models = %+v", p.Models)
	}
}

func TestProbeAndStartApplyProxyEnv(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	envOut := filepath.Join(dir, "start.env")
	bin := filepath.Join(dir, "fake-agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.5.30"
  exit 0
fi
if [ "$1" = "models" ]; then
  if [ "$HTTPS_PROXY" = "socks5://u:p@10.12.200.130:8504" ] && [ "$all_proxy" = "socks5://u:p@10.12.200.130:8504" ]; then
    printf 'proxied-model\tProxied Model\n'
    exit 0
  fi
  exit 2
fi
printf '%s|%s|%s|%s\n' "$HTTPS_PROXY" "$all_proxy" "$NO_PROXY" "$SOLAX_SERVER" > "` + envOut + `"
printf '{"event":"init","conversation_id":"conv-proxy","init":{"model":"m1"}}\n'
read _line
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	rt := New(Config{
		Binary: bin,
		Env: proc.Env{
			Proxy:  "socks5://u:p@10.12.200.130:8504",
			Bypass: []string{"10.0.1.5"},
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	p, err := rt.Probe(ctx)
	if err != nil || !p.OK {
		t.Fatalf("Probe = %+v, err = %v", p, err)
	}
	if len(p.Models) != 1 || p.Models[0].ID != "proxied-model" {
		t.Fatalf("Models = %+v, want proxied-model", p.Models)
	}

	sess, err := rt.Start(ctx, agent.SessionSpec{
		SessionID: "ses_proxy",
		Dir:       dir,
		Env:       map[string]string{"SOLAX_SERVER": "http://10.0.1.9:8740"},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sess.Close(ctx)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(envOut); err == nil && len(b) > 0 {
			got := strings.TrimSpace(string(b))
			want := "socks5://u:p@10.12.200.130:8504|socks5://u:p@10.12.200.130:8504|localhost,127.0.0.1,::1,10.0.1.5,10.0.1.9|http://10.0.1.9:8740"
			if got != want {
				t.Fatalf("start env = %q, want %q", got, want)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for fake agy to write start env")
}
