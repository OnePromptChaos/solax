package pi

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildPiModelsDisambiguatesDuplicateIDs(t *testing.T) {
	models := buildPiModels([]probeModel{
		{ID: "zai/glm-5.4", Name: "GLM-5.4", Provider: "magpie", Reasoning: true},
		{ID: "gpt-6-astra", Name: "GPT-6 Astra", Provider: "openai", Reasoning: true},
		{ID: "gpt-6-astra", Name: "GPT-6 Astra", Provider: "openai-codex", Reasoning: true},
		{ID: "gpt-4o", Name: "GPT-4o", Provider: "openai", Reasoning: false},
	})
	if len(models) != 4 {
		t.Fatalf("got %d models, want 4: %+v", len(models), models)
	}
	if models[0].ID != "zai/glm-5.4" || models[0].Provider != "magpie" || len(models[0].Efforts) != 0 {
		t.Fatalf("unique model = %+v", models[0])
	}
	if models[1].ID != "openai/gpt-6-astra" || models[2].ID != "openai-codex/gpt-6-astra" {
		t.Fatalf("duplicate models = %+v, %+v", models[1], models[2])
	}
	if models[3].ID != "gpt-4o" || len(models[3].Efforts) != 1 || models[3].Efforts[0] != "off" {
		t.Fatalf("non-reasoning model = %+v", models[3])
	}
}

func TestProbeDiscoversModels(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-pi")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "1.10.0"
  exit 0
fi
while IFS= read -r line; do
  case "$line" in
    *get_available_models*)
      printf '%s\n' '{"id":"probe","type":"response","success":true,"data":{"models":[{"id":"zai/glm-5.4","name":"GLM-5.4","provider":"magpie","reasoning":true}]}}'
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
	if len(p.Models) != 1 || p.Models[0].ID != "zai/glm-5.4" || p.Models[0].Provider != "magpie" {
		t.Fatalf("Models = %+v", p.Models)
	}
}
