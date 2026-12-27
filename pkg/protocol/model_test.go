package protocol

import (
	"slices"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

func TestSessionConfigStateOptionsRoundTrip(t *testing.T) {
	state := SessionConfigState{
		Model:          "claude-opus-4-6",
		Effort:         "high",
		DefaultModel:   "zai/glm-5.4",
		DefaultEffort:  "medium",
		ModelOverride:  true,
		EffortOverride: true,
	}
	opts := state.Options()
	if len(opts) != 2 {
		t.Fatalf("len(opts) = %d, want 2", len(opts))
	}
	u := acp.SessionUpdateConfigOptionUpdate{ConfigOptions: opts}
	if m, ok := ModelOf(u); !ok || m != "claude-opus-4-6" {
		t.Fatalf("ModelOf = %q (%v), want claude-opus-4-6", m, ok)
	}
	if e, ok := EffortOf(u); !ok || e != "high" {
		t.Fatalf("EffortOf = %q (%v), want high", e, ok)
	}
	mv, mMeta, hasMeta, ok := ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel)
	if !ok || !hasMeta || mv != "claude-opus-4-6" || !mMeta.Override || mMeta.Default != "zai/glm-5.4" {
		t.Fatalf("model config = %q %+v hasMeta=%v ok=%v", mv, mMeta, hasMeta, ok)
	}
	ev, eMeta, hasMeta, ok := ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel)
	if !ok || !hasMeta || ev != "high" || !eMeta.Override || eMeta.Default != "medium" {
		t.Fatalf("effort config = %q %+v hasMeta=%v ok=%v", ev, eMeta, hasMeta, ok)
	}
}

func TestMergeConfigOptionsPreservesUnchangedFields(t *testing.T) {
	base := ConfigOptions("m1", "high")
	overlay := ConfigOptions("m2", "")
	merged := MergeConfigOptions(base, overlay)
	u := acp.SessionUpdateConfigOptionUpdate{ConfigOptions: merged}
	if m, ok := ModelOf(u); !ok || m != "m2" {
		t.Fatalf("ModelOf = %q (%v), want m2", m, ok)
	}
	if e, ok := EffortOf(u); !ok || e != "high" {
		t.Fatalf("EffortOf = %q (%v), want high", e, ok)
	}
}

func TestFindModelAndModelEfforts(t *testing.T) {
	models := []ModelInfo{
		{ID: "zai/glm-5.4", Provider: "magpie", Name: "GLM-5.4"},
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Efforts: []string{"low", "high", "ultra"}},
		{ID: "openai-codex/gpt-6-astra", Provider: "openai-codex", Name: "GPT-6 Astra"},
	}
	if m, ok := FindModel(models, "magpie/zai/glm-5.4"); !ok || m.ID != "zai/glm-5.4" {
		t.Fatalf("FindModel provider/id = %+v (%v)", m, ok)
	}
	if m, ok := FindModel(models, "gpt-6-astra"); !ok || m.ID != "openai-codex/gpt-6-astra" {
		t.Fatalf("FindModel suffix = %+v (%v)", m, ok)
	}
	if got := ModelEfforts(KindCodex, models, "gpt-6.3-astra"); !slices.Equal(got, []string{"low", "high", "ultra"}) {
		t.Fatalf("ModelEfforts custom = %v", got)
	}
	if got := ModelEfforts(KindPi, models, "zai/glm-5.4"); !slices.Equal(got, KindPi.EffortLevels()) {
		t.Fatalf("ModelEfforts fallback = %v", got)
	}
	if got := OrderEfforts([]string{"high", "xhigh", "low", "medium", "custom"}); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "custom"}) {
		t.Fatalf("OrderEfforts = %v", got)
	}
	if got, changed := ReconcileEffort(models, "gpt-6.3-astra", "high"); changed || got != "high" {
		t.Fatalf("ReconcileEffort supported = (%q, %v)", got, changed)
	}
	if got, changed := ReconcileEffort(models, "gpt-6.3-astra", "xhigh"); !changed || got != "high" {
		t.Fatalf("ReconcileEffort step down = (%q, %v), want (high, true)", got, changed)
	}
	if got, changed := ReconcileEffort(models, "gpt-6.3-astra", "minimal"); !changed || got != "low" {
		t.Fatalf("ReconcileEffort floor = (%q, %v), want (low, true)", got, changed)
	}
	if got, changed := ReconcileEffort(models, "zai/glm-5.4", "xhigh"); changed || got != "xhigh" {
		t.Fatalf("ReconcileEffort unrestricted = (%q, %v), want (xhigh, false)", got, changed)
	}
	opts := SessionConfigState{
		Runtime: KindCodex,
		Model:   "gpt-6.3-astra",
		Effort:  "ultra",
		Models:  models,
	}.Options()
	modelOpt := opts[0].(acp.SessionConfigOptionSelect)
	modelChoices, err := modelOpt.Options.As[[]acp.SessionConfigSelectOption]()
	if err != nil || len(modelChoices) != 4 {
		t.Fatalf("model select options = %+v (err=%v), want default + 3 models", modelChoices, err)
	}
	effortOpt := opts[1].(acp.SessionConfigOptionSelect)
	effortChoices, err := effortOpt.Options.As[[]acp.SessionConfigSelectOption]()
	if err != nil || len(effortChoices) != 4 {
		t.Fatalf("effort select options = %+v (err=%v), want default + 3 efforts", effortChoices, err)
	}
}

func TestDefaultAndNoEffortModels(t *testing.T) {
	models := []ModelInfo{
		{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "high", Default: true},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
	}

	def, ok := DefaultModel(models)
	if !ok || def.ID != "gemini-4-neon" {
		t.Fatalf("DefaultModel = %+v (%v)", def, ok)
	}
	if got := ModelEfforts(KindAgy, models, ""); !slices.Equal(got, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("ModelEfforts(default) = %v", got)
	}
	if got := ModelDefaultEffort(models, ""); got != "high" {
		t.Fatalf("ModelDefaultEffort(default) = %q, want high", got)
	}
	if got := ModelEfforts(KindAgy, models, "gemini-pro-orchestrator-neon"); len(got) != 0 {
		t.Fatalf("ModelEfforts(no_effort) = %v, want empty", got)
	}
	if ModelSupportsEffort(KindAgy, models, "gemini-pro-orchestrator-neon") {
		t.Fatal("ModelSupportsEffort(no_effort) = true, want false")
	}
	if got := ModelDefaultEffort(models, "gemini-pro-orchestrator-neon"); got != "" {
		t.Fatalf("ModelDefaultEffort(no_effort) = %q, want empty", got)
	}
	if got, changed := ReconcileEffort(models, "gemini-pro-orchestrator-neon", "high"); !changed || got != "" {
		t.Fatalf("ReconcileEffort(no_effort) = (%q, %v), want (\"\", true)", got, changed)
	}
	if got, changed := ReconcileEffort(models, "", "max"); !changed || got != "xhigh" {
		t.Fatalf("ReconcileEffort(default, max) = (%q, %v), want (xhigh, true)", got, changed)
	}
	opts := SessionConfigState{
		Runtime: KindAgy,
		Model:   "gemini-pro-orchestrator-neon",
		Models:  models,
	}.Options()
	effortOpt := opts[1].(acp.SessionConfigOptionSelect)
	effortChoices, err := effortOpt.Options.As[[]acp.SessionConfigSelectOption]()
	if err != nil || len(effortChoices) != 1 || effortChoices[0].Value != "" {
		t.Fatalf("no_effort choices = %+v (err=%v), want only Default", effortChoices, err)
	}
}
