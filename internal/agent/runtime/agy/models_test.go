package agy

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
)

func TestParseAgyModelsCollapsesFamilies(t *testing.T) {
	raw := strings.Join([]string{
		"Fetching available models...",
		"gemini-4-neon-high\tGemini Neon (High)",
		"gemini-4-neon-xhigh\tGemini Neon (XHigh)",
		"gemini-4-neon-medium\tGemini Neon (Medium)",
		"gemini-4-neon-low\tGemini Neon (Low)",
		"gemini-4-neon-high\tDuplicate",
		"gemini-3.5-flash\tGemini 3.5 Flash (High)",
		"gemini-3.5-flash-low\tGemini 3.5 Flash (Low)",
		"gemini-pro-orchestrator-neon\tOrchestrator (Neon)",
		"gpt-oss-120b-medium\tGPT-OSS 120B (Medium)",
		"claude-opus-5-5-medium         Claude Opus 5.5 (Medium)",
		"claude-opus-5-5-high           Claude Opus 5.5 (High)",
		"magpie/copilot/gemini-4-neon\tmagpie/copilot/gemini-4-neon",
		"magpie/copilot/gemini-4-neon:low\tmagpie/copilot/gemini-4-neon:low",
		"magpie/copilot/gemini-4-neon:high\tmagpie/copilot/gemini-4-neon:high",
		"magpie/copilot/claude-opus:low\tmagpie/copilot/claude-opus:low",
		"magpie/copilot/claude-opus:xhigh\tmagpie/copilot/claude-opus:xhigh",
	}, "\n")

	cat := parseAgyModelCatalog([]byte(raw))
	got := cat.models
	if len(got) != 8 {
		t.Fatalf("got %d models: %+v, want 8", len(got), got)
	}

	if got[0].ID != "gemini-4-neon" || got[0].Name != "Gemini Neon" || !slices.Equal(got[0].Efforts, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("got[0] = %+v", got[0])
	}
	// Base model listed alongside -low keeps both entries separate.
	if got[1].ID != "gemini-3.5-flash" || len(got[1].Efforts) != 0 {
		t.Fatalf("got[1] = %+v", got[1])
	}
	if got[2].ID != "gemini-3.5-flash-low" || len(got[2].Efforts) != 0 {
		t.Fatalf("got[2] = %+v", got[2])
	}
	// Non-level and single-level entries stay as-is.
	if got[3].ID != "gemini-pro-orchestrator-neon" || got[3].Name != "Orchestrator (Neon)" {
		t.Fatalf("got[3] = %+v", got[3])
	}
	if got[4].ID != "gpt-oss-120b-medium" || got[4].Name != "GPT-OSS 120B (Medium)" {
		t.Fatalf("got[4] = %+v", got[4])
	}
	if got[5].ID != "claude-opus-5-5" || got[5].Name != "Claude Opus 5.5" || !slices.Equal(got[5].Efforts, []string{"medium", "high"}) {
		t.Fatalf("got[5] = %+v", got[5])
	}
	// Colon gateway variants collapse with or without a base entry.
	if got[6].ID != "magpie/copilot/gemini-4-neon" || !slices.Equal(got[6].Efforts, []string{"low", "high"}) {
		t.Fatalf("got[6] = %+v", got[6])
	}
	if got[7].ID != "magpie/copilot/claude-opus" || got[7].Name != "magpie/copilot/claude-opus" || !slices.Equal(got[7].Efforts, []string{"low", "xhigh"}) {
		t.Fatalf("got[7] = %+v", got[7])
	}

	// Launch resolution: hyphen families pass --model family --effort level;
	// conflicting leveled ID strips suffix; colon families resolve to family:level.
	if m, e := cat.resolveLaunch("gemini-4-neon", "xhigh"); m != "gemini-4-neon" || e != "xhigh" {
		t.Fatalf("resolveLaunch hyphen family = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("gemini-4-neon-high", "low"); m != "gemini-4-neon" || e != "low" {
		t.Fatalf("resolveLaunch conflicting leveled = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("magpie/copilot/gemini-4-neon", "high"); m != "magpie/copilot/gemini-4-neon:high" || e != "" {
		t.Fatalf("resolveLaunch colon variant = (%q, %q)", m, e)
	}

	// Reported init model splits back into family + effort.
	if m, e := cat.normalizeReported("gemini-4-neon-xhigh", ""); m != "gemini-4-neon" || e != "xhigh" {
		t.Fatalf("normalizeReported hyphen = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("magpie/copilot/claude-opus:xhigh", ""); m != "magpie/copilot/claude-opus" || e != "xhigh" {
		t.Fatalf("normalizeReported colon = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("gemini-3.5-flash-low", ""); m != "gemini-3.5-flash-low" || e != "" {
		t.Fatalf("normalizeReported standalone = (%q, %q)", m, e)
	}
}

func TestBuildArgsStripsConflictingHyphenLevel(t *testing.T) {
	args, err := buildArgs(agent.SessionSpec{Model: "gemini-4-neon-high", Effort: "low"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--model gemini-4-neon ") || !strings.Contains(joined, "--effort low") {
		t.Fatalf("args = %q, want --model gemini-4-neon --effort low", joined)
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
  printf 'gemini-4-neon-high\tGemini Neon (High)\n'
  printf 'gemini-4-neon-low\tGemini Neon (Low)\n'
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
	if len(p.Models) != 1 || p.Models[0].ID != "gemini-4-neon" || p.Models[0].Name != "Gemini Neon" || !slices.Equal(p.Models[0].Efforts, []string{"low", "high"}) {
		t.Fatalf("Models = %+v", p.Models)
	}
}
