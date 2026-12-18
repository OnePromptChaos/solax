package agy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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
