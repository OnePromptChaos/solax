package codex

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestProbeDiscoversModelsWithPagination(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-codex")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "codex-cli 0.177.4"
  exit 0
fi
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      printf '%s\n' '{"id":1,"result":{"userAgent":"fake"}}'
      ;;
    *'"cursor":"p2"'*)
      printf '%s\n' '{"id":3,"result":{"data":[{"id":"m2","model":"gpt-6-sol","displayName":"GPT-6 Sol","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]}],"nextCursor":""}}'
      exit 0
      ;;
    *'"method":"model/list"'*)
      printf '%s\n' '{"method":"account/rateLimits/updated","params":{}}'
      printf '%s\n' '{"id":2,"result":{"data":[{"id":"m1","model":"gpt-6.3-astra","displayName":"GPT-6.3 Astra","isDefault":true,"defaultReasoningEffort":"medium","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"max"}]},{"id":"hid","model":"secret","hidden":true}],"nextCursor":"p2"}}'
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
	if len(p.Models) != 2 {
		t.Fatalf("Models = %+v, want 2", p.Models)
	}
	if p.Models[0].ID != "gpt-6.3-astra" || !p.Models[0].Default || p.Models[0].DefaultEffort != "medium" || !slices.Equal(p.Models[0].Efforts, []string{"low", "max"}) {
		t.Fatalf("Models[0] = %+v", p.Models[0])
	}
	if p.Models[1].ID != "gpt-6-sol" || p.Models[1].Name != "GPT-6 Sol" || p.Models[1].DefaultEffort != "" {
		t.Fatalf("Models[1] = %+v", p.Models[1])
	}
}
