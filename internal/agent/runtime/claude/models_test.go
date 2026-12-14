package claude

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestProbeDiscoversModels(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-claude")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "2.1.322 (Claude Code)"
  exit 0
fi
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"probe","response":{"models":[{"value":"default","displayName":"Default"},{"value":"opus","displayName":"Opus 5.5","description":"For complex work","supportedEffortLevels":["low","high","max"]}]}}}'
      exit 0
      ;;
  esac
done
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
	if len(p.Models) != 1 || p.Models[0].ID != "opus" || p.Models[0].Name != "Opus 5.5" || !slices.Equal(p.Models[0].Efforts, []string{"low", "high", "max"}) {
		t.Fatalf("Models = %+v", p.Models)
	}
}
