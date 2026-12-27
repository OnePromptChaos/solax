package agy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestParseAgyModelsCollapsesFamilies(t *testing.T) {
	raw := strings.Join([]string{
		"Fetching available models...",
		"gemini-4-neon-high\tGemini Neon (High)",
		"gemini-4-neon-xhigh\tGemini Neon (XHigh)",
		"gemini-4-neon-medium\tGemini Neon (Medium)",
		"gemini-4-neon-low\tGemini Neon (Low)",
		"gemini-4-neon-high\tDuplicate",
		"gemini-3.5-flash-extra-low\tGemini 3.5 Flash (Low)",
		"gemini-3.5-flash-low\tGemini 3.5 Flash (Medium)",
		"gemini-3.5-flash\tGemini 3.5 Flash (High)",
		"gemini-3.7-flash\tGemini 3.7 Flash",
		"gemini-3.7-flash-low\tGemini 3.7 Flash (Low)",
		"gemini-3.7-flash-high\tGemini 3.7 Flash (High)",
		"gemini-3.7-flash-tiered\t",
		"gemini-3.8-flash-low\tGemini 3.8 Flash (Low)",
		"gemini-3.8-flash-high\tGemini 3.8 Flash (High)",
		"gemini-3.8-flash-tiered\tgemini-3.8-flash-tiered",
		"gemini-3.5-flash-lite-low\tGemini 3.5 Flash Lite (Low)",
		"gemini-3.5-flash-lite-high\tGemini 3.5 Flash Lite (High)",
		"gemini-2.5-flash\tGemini 3.5 Flash Lite",
		"gemini-2.5-flash-lite\tGemini 3.5 Flash Lite",
		"gemini-pro-orchestrator-neon\tOrchestrator (Neon)",
		"gpt-oss-120b-medium\tGPT-OSS 120B (Medium)",
		"gemini-3-flash-agent\tGemini 3.5 Flash (High)",
		"claude-opus-5-5-medium         Claude Opus 5.5 (Medium)",
		"claude-opus-5-5-high           Claude Opus 5.5 (High)",
		"magpie/copilot/gemini-4-neon\tmagpie/copilot/gemini-4-neon",
		"magpie/copilot/gemini-4-neon:low\tmagpie/copilot/gemini-4-neon:low",
		"magpie/copilot/gemini-4-neon:high\tmagpie/copilot/gemini-4-neon:high",
		"magpie/copilot/claude-opus:low\tmagpie/copilot/claude-opus:low",
		"magpie/copilot/claude-opus:xhigh\tmagpie/copilot/claude-opus:xhigh",
		"extra-suffix-extra-low\tExtra Suffix",
		"extra-suffix-extra-high\tExtra Suffix",
	}, "\n")

	cat := parseAgyModelCatalog([]byte(raw))
	byID := make(map[string]protocol.ModelInfo, len(cat.models))
	for _, m := range cat.models {
		byID[m.ID] = m
	}
	if len(cat.models) != 16 {
		t.Fatalf("got %d models: %+v, want 16", len(cat.models), cat.models)
	}

	if m := byID["gemini-4-neon"]; m.Name != "Gemini Neon" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("gemini-4-neon = %+v", m)
	}
	if m := byID["gemini-3.5-flash"]; m.Name != "Gemini 3.5 Flash" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "medium", "high"}) {
		t.Fatalf("gemini-3.5-flash = %+v", m)
	}
	if m := byID["gemini-3.7-flash"]; m.Name != "Gemini 3.7 Flash" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "high"}) {
		t.Fatalf("gemini-3.7-flash = %+v", m)
	}
	if m := byID["gemini-3.7-flash-tiered"]; m.Name != "Gemini 3.7 Flash (Tiered)" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "high"}) {
		t.Fatalf("gemini-3.7-flash-tiered = %+v", m)
	}
	if m := byID["gemini-3.8-flash-tiered"]; m.Name != "Gemini 3.8 Flash (Tiered)" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "high"}) {
		t.Fatalf("gemini-3.8-flash-tiered = %+v", m)
	}
	if m := byID["gemini-3.5-flash-lite"]; m.Name != "Gemini 3.5 Flash Lite" {
		t.Fatalf("gemini-3.5-flash-lite = %+v", m)
	}
	if m := byID["gemini-2.5-flash"]; m.Name != "Gemini 2.5 Flash" || !m.NoEffort {
		t.Fatalf("gemini-2.5-flash = %+v", m)
	}
	if m := byID["gemini-2.5-flash-lite"]; m.Name != "Gemini 2.5 Flash Lite" || !m.NoEffort {
		t.Fatalf("gemini-2.5-flash-lite = %+v", m)
	}
	if m := byID["gemini-pro-orchestrator-neon"]; m.Name != "Orchestrator (Neon)" || !m.NoEffort {
		t.Fatalf("gemini-pro-orchestrator-neon = %+v", m)
	}
	if m := byID["gpt-oss-120b-medium"]; m.Name != "GPT-OSS 120B (Medium)" || !m.NoEffort {
		t.Fatalf("gpt-oss-120b-medium = %+v", m)
	}
	if m := byID["gemini-3-flash-agent"]; m.Name != "Gemini 3.5 Flash (High)" || !m.NoEffort {
		t.Fatalf("gemini-3-flash-agent = %+v", m)
	}
	if m := byID["claude-opus-5-5"]; m.Name != "Claude Opus 5.5" || m.NoEffort || !slices.Equal(m.Efforts, []string{"medium", "high"}) {
		t.Fatalf("claude-opus-5-5 = %+v", m)
	}
	if m := byID["magpie/copilot/gemini-4-neon"]; m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "high"}) {
		t.Fatalf("magpie/copilot/gemini-4-neon = %+v", m)
	}
	if m := byID["magpie/copilot/claude-opus"]; m.Name != "magpie/copilot/claude-opus" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "xhigh"}) {
		t.Fatalf("magpie/copilot/claude-opus = %+v", m)
	}
	if m := byID["extra-suffix"]; m.NoEffort || !slices.Equal(m.Efforts, []string{"minimal", "xhigh"}) {
		t.Fatalf("extra-suffix = %+v", m)
	}

	if m, e := cat.resolveLaunch("gemini-4-neon", "xhigh"); m != "gemini-4-neon" || e != "xhigh" {
		t.Fatalf("resolveLaunch hyphen family = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("gemini-4-neon-high", "low"); m != "gemini-4-neon" || e != "low" {
		t.Fatalf("resolveLaunch conflicting leveled = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("magpie/copilot/gemini-4-neon", "high"); m != "magpie/copilot/gemini-4-neon:high" || e != "" {
		t.Fatalf("resolveLaunch colon variant = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("gemini-3.5-flash", "low"); m != "gemini-3.5-flash-extra-low" || e != "" {
		t.Fatalf("resolveLaunch displayName-mapped low = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("gemini-3.5-flash", "medium"); m != "gemini-3.5-flash-low" || e != "" {
		t.Fatalf("resolveLaunch displayName-mapped medium = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("gemini-3.5-flash", "high"); m != "gemini-3.5-flash" || e != "" {
		t.Fatalf("resolveLaunch bare base high = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("extra-suffix", "minimal"); m != "extra-suffix-extra-low" || e != "" {
		t.Fatalf("resolveLaunch extra-low minimal = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("extra-suffix", "xhigh"); m != "extra-suffix-extra-high" || e != "" {
		t.Fatalf("resolveLaunch extra-high xhigh = (%q, %q)", m, e)
	}

	if m, e := cat.normalizeReported("gemini-4-neon-xhigh", ""); m != "gemini-4-neon" || e != "xhigh" {
		t.Fatalf("normalizeReported hyphen = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("gemini-3.5-flash-extra-low", ""); m != "gemini-3.5-flash" || e != "low" {
		t.Fatalf("normalizeReported displayName-mapped = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("gemini-3.5-flash-low", ""); m != "gemini-3.5-flash" || e != "medium" {
		t.Fatalf("normalizeReported displayName-mapped medium = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("magpie/copilot/claude-opus:xhigh", ""); m != "magpie/copilot/claude-opus" || e != "xhigh" {
		t.Fatalf("normalizeReported colon = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("gpt-oss-120b-medium", ""); m != "gpt-oss-120b-medium" || e != "" {
		t.Fatalf("normalizeReported standalone = (%q, %q)", m, e)
	}
}

func TestResolveLaunchSafety(t *testing.T) {
	cat := agyModelCatalog{
		models: []protocol.ModelInfo{
			{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "high", Default: true},
			{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "medium"},
			{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
			{ID: "magpie/copilot/gemini-4-neon", Name: "magpie/copilot/gemini-4-neon", Efforts: []string{"low", "high"}},
		},
		hyphenFamilies: map[string]bool{
			"gemini-4-neon":   true,
			"claude-opus-5-5": true,
		},
		variants: map[string]map[string]string{
			"gemini-4-neon": {
				"low":    "gemini-4-neon-low",
				"medium": "gemini-4-neon-medium",
				"high":   "gemini-4-neon-high",
				"xhigh":  "gemini-4-neon-xhigh",
			},
			"magpie/copilot/gemini-4-neon": {
				"low":  "magpie/copilot/gemini-4-neon:low",
				"high": "magpie/copilot/gemini-4-neon:high",
			},
		},
		concreteToFamily: map[string]concreteModelRef{
			"gemini-4-neon-high":                {family: "gemini-4-neon", effort: "high"},
			"magpie/copilot/gemini-4-neon:high": {family: "magpie/copilot/gemini-4-neon", effort: "high"},
		},
	}

	cases := []struct {
		name      string
		model     string
		effort    string
		wantModel string
		wantEff   string
	}{
		{"no_effort_strips", "gemini-pro-orchestrator-neon", "high", "gemini-pro-orchestrator-neon", ""},
		{"clamp_xhigh_to_high", "claude-opus-5-5", "xhigh", "claude-opus-5-5", "high"},
		{"clamp_max_to_xhigh", "gemini-4-neon", "max", "gemini-4-neon", "xhigh"},
		{"clamp_minimal_to_low", "gemini-4-neon", "minimal", "gemini-4-neon", "low"},
		{"default_model_clamp_max", "", "max", "", "xhigh"},
		{"concrete_hyphen_with_new_effort", "gemini-4-neon-high", "low", "gemini-4-neon", "low"},
		{"concrete_colon_with_new_effort", "magpie/copilot/gemini-4-neon:high", "low", "magpie/copilot/gemini-4-neon:low", ""},
		{"colon_clamped_effort", "magpie/copilot/gemini-4-neon", "xhigh", "magpie/copilot/gemini-4-neon:high", ""},
		{"unknown_model_drops_minimal", "custom-unknown", "minimal", "custom-unknown", ""},
		{"unindexed_concrete_clamps", "claude-opus-5-5-high", "xhigh", "claude-opus-5-5", "high"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotM, gotE := cat.resolveLaunch(tc.model, tc.effort)
			if gotM != tc.wantModel || gotE != tc.wantEff {
				t.Fatalf("resolveLaunch(%q, %q) = (%q, %q), want (%q, %q)", tc.model, tc.effort, gotM, gotE, tc.wantModel, tc.wantEff)
			}
		})
	}

	noEffDefault := agyModelCatalog{
		models: []protocol.ModelInfo{
			{ID: "gemini-pro-orchestrator-neon", NoEffort: true, Default: true},
		},
	}
	if m, e := noEffDefault.resolveLaunch("", "high"); m != "" || e != "" {
		t.Fatalf("default NoEffort model = (%q, %q), want empty", m, e)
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

func TestProbeACPConfigOptionsAndPerModelEfforts(t *testing.T) {
	tmpHome := t.TempDir()
	srcGemini := filepath.Join(tmpHome, ".gemini")
	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(srcGemini, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("antigravity-cli/settings.json", `{"theme":"dark"}`)
	mustWrite("config/config.json", `{"gateway":"local"}`)
	mustWrite("antigravity-unified-session", "1")
	mustWrite("antigravity-oauth-token", "tok-a")
	mustWrite("antigravity-oauth-token-unified", "tok-b")
	mustWrite("conversations/secret.db", "must-not-copy")
	mustWrite("brain/conv1/note.md", "must-not-copy")
	mustWrite("log/debug.log", "must-not-copy")
	mustWrite("cache/models.json", "must-not-copy")

	binDir := t.TempDir()
	reportFile := filepath.Join(binDir, "report.json")
	pyFile := filepath.Join(binDir, "server.py")
	bin := filepath.Join(binDir, "fake-agy")

	pySrc := `import json, os, sys

gdir = sys.argv[1]
auto_update = sys.argv[2]
report_file = sys.argv[3]
cli_args = sys.argv[4:]

staged = []
if gdir and os.path.isdir(gdir):
    for root, dirs, files in os.walk(gdir):
        for f in files:
            staged.append(os.path.relpath(os.path.join(root, f), gdir))
staged.sort()

report = {
    "cwd": os.getcwd(),
    "args": cli_args,
    "auto_update": auto_update,
    "staged": staged,
    "methods": [],
    "session_new_cwd": "",
}

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

model_options = [
    {"value": "gemini-4-neon", "name": "Gemini Neon", "description": "Fast flagship"},
    {
        "group": "partner",
        "name": "Partner",
        "options": [
            {"value": "claude-opus-5-5", "name": "Claude Opus 5.5"},
            {"value": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"},
            {"value": "silent-reject-model", "name": "Silent Reject"},
            {"value": "rpc-error-model", "name": "RPC Error"},
            {"value": "gemini-3.5-flash", "name": "Gemini 3.5 Flash"},
            {"value": "magpie/copilot/claude", "name": "magpie/copilot/claude"},
        ],
    },
]

def config_for(model_id, efforts, current_effort):
    opts = [
        {"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": model_id, "options": model_options},
        {"id": "safe_mode", "name": "Safe", "category": "other", "type": "boolean", "currentValue": True},
    ]
    if efforts is not None:
        opts.append({
            "id": "thought_level",
            "name": "Thinking Level",
            "category": "thought_level",
            "type": "select",
            "currentValue": current_effort,
            "options": [{"value": lv, "name": lv.title()} for lv in efforts],
        })
    return opts

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method", "")
    params = msg.get("params") or {}
    report["methods"].append(method)

    if method == "initialize":
        send({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "protocolVersion": 1,
                "agentCapabilities": {"sessionCapabilities": {"close": {}}},
            },
        })
    elif method == "session/new":
        report["session_new_cwd"] = params.get("cwd", "")
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionUpdate": "available_commands_update"}})
        send({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "sessionId": "sid-acp-1",
                "configOptions": config_for("gemini-4-neon", ["high", "low", "xhigh", "medium"], "high"),
                "models": {
                    "currentModelId": "gemini-4-neon-high",
                    "availableModels": [
                        {"modelId": "gemini-4-neon-low", "name": "Gemini Neon (Low)"},
                        {"modelId": "gemini-4-neon-medium", "name": "Gemini Neon (Medium)"},
                        {"modelId": "gemini-4-neon-high", "name": "Gemini Neon (High)"},
                        {"modelId": "gemini-4-neon-xhigh", "name": "Gemini Neon (XHigh)"},
                        {"modelId": "gemini-3.5-flash-extra-low", "name": "Gemini 3.5 Flash (Low)"},
                        {"modelId": "gemini-3.5-flash-low", "name": "Gemini 3.5 Flash (Medium)"},
                        {"modelId": "gemini-3.5-flash", "name": "Gemini 3.5 Flash (High)"},
                        {"modelId": "magpie/copilot/claude:low", "name": "magpie/copilot/claude:low"},
                        {"modelId": "magpie/copilot/claude:high", "name": "magpie/copilot/claude:high"},
                    ],
                },
            },
        })
    elif method == "session/set_config_option":
        val = params.get("value", "")
        if val == "claude-opus-5-5":
            send({"jsonrpc": "2.0", "id": mid, "result": {"configOptions": config_for("claude-opus-5-5", ["medium", "low", "high"], "medium")}})
        elif val == "gemini-pro-orchestrator-neon":
            send({"jsonrpc": "2.0", "id": mid, "result": {"configOptions": config_for("gemini-pro-orchestrator-neon", None, "")}})
        elif val == "silent-reject-model":
            send({"jsonrpc": "2.0", "id": mid, "result": {"configOptions": config_for("gemini-4-neon", ["low", "high"], "high")}})
        elif val == "rpc-error-model":
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "not entitled"}})
        elif val == "gemini-3.5-flash":
            send({"jsonrpc": "2.0", "id": mid, "result": {"configOptions": config_for("gemini-3.5-flash", ["low", "medium", "high"], "high")}})
        elif val == "magpie/copilot/claude":
            send({"jsonrpc": "2.0", "id": mid, "result": {"configOptions": config_for("magpie/copilot/claude", ["low", "high"], "high")}})
    elif method == "session/close":
        with open(report_file, "w") as f:
            json.dump(report, f)
        send({"jsonrpc": "2.0", "id": mid, "result": {}})

with open(report_file, "w") as f:
    json.dump(report, f)
`
	if err := os.WriteFile(pyFile, []byte(pySrc), 0o600); err != nil {
		t.Fatal(err)
	}

	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.6.4"
  exit 0
fi
if [ "$1" != "acp" ]; then
  exit 1
fi
gdir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--gemini-dir" ]; then
    gdir="$arg"
    break
  fi
  prev="$arg"
done
exec python3 "` + pyFile + `" "$gdir" "$AGY_CLI_DISABLE_AUTO_UPDATE" "` + reportFile + `" "$@"
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	callerVars := map[string]string{"HOME": tmpHome, "KEEP_ME": "yes"}
	rt := New(Config{
		Binary: bin,
		Env:    proc.Env{Vars: callerVars},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := rt.Probe(ctx)
	if err != nil || !p.OK || p.Version != "agy 1.6.4" {
		t.Fatalf("Probe = %+v, err = %v", p, err)
	}
	if _, mutated := callerVars["AGY_CLI_DISABLE_AUTO_UPDATE"]; mutated {
		t.Fatalf("caller env map was mutated: %v", callerVars)
	}

	rawReport, err := os.ReadFile(reportFile)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Cwd           string   `json:"cwd"`
		Args          []string `json:"args"`
		AutoUpdate    string   `json:"auto_update"`
		Staged        []string `json:"staged"`
		Methods       []string `json:"methods"`
		SessionNewCwd string   `json:"session_new_cwd"`
	}
	if err := json.Unmarshal(rawReport, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.AutoUpdate != "true" {
		t.Fatalf("AGY_CLI_DISABLE_AUTO_UPDATE = %q, want true", rep.AutoUpdate)
	}
	if rep.Cwd == "" || rep.SessionNewCwd != rep.Cwd {
		t.Fatalf("cwd mismatch: proc=%q session/new=%q", rep.Cwd, rep.SessionNewCwd)
	}
	if !slices.Contains(rep.Methods, "session/close") {
		t.Fatalf("methods = %v, want session/close", rep.Methods)
	}
	wantStaged := []string{
		"antigravity-cli/settings.json",
		"antigravity-oauth-token",
		"antigravity-oauth-token-unified",
		"antigravity-unified-session",
		"config/config.json",
	}
	if !slices.Equal(rep.Staged, wantStaged) {
		t.Fatalf("staged files = %v, want %v", rep.Staged, wantStaged)
	}

	byID := make(map[string]protocol.ModelInfo, len(p.Models))
	for _, m := range p.Models {
		byID[m.ID] = m
	}
	if len(p.Models) != 7 {
		t.Fatalf("len(Models) = %d (%+v), want 7", len(p.Models), p.Models)
	}
	if m := byID["gemini-4-neon"]; !m.Default || m.DefaultEffort != "high" || m.NoEffort || m.Description != "Fast flagship" || !slices.Equal(m.Efforts, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("gemini-4-neon = %+v", m)
	}
	if m := byID["claude-opus-5-5"]; m.Default || m.DefaultEffort != "medium" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "medium", "high"}) {
		t.Fatalf("claude-opus-5-5 = %+v", m)
	}
	if m := byID["gemini-pro-orchestrator-neon"]; !m.NoEffort || len(m.Efforts) != 0 || m.DefaultEffort != "" {
		t.Fatalf("gemini-pro-orchestrator-neon = %+v", m)
	}
	if m := byID["silent-reject-model"]; m.NoEffort || len(m.Efforts) != 0 || m.DefaultEffort != "" {
		t.Fatalf("silent-reject-model was contaminated: %+v", m)
	}
	if m := byID["rpc-error-model"]; m.NoEffort || len(m.Efforts) != 0 || m.DefaultEffort != "" {
		t.Fatalf("rpc-error-model should stay clean after error: %+v", m)
	}

	cat := rt.modelCatalog()
	if m, e := cat.resolveLaunch("magpie/copilot/claude", "high"); m != "magpie/copilot/claude:high" || e != "" {
		t.Fatalf("ACP indexed colon launch = (%q, %q)", m, e)
	}
	if m, e := cat.resolveLaunch("gemini-3.5-flash", "low"); m != "gemini-3.5-flash-extra-low" || e != "" {
		t.Fatalf("ACP indexed displayName launch = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("gemini-4-neon-xhigh", ""); m != "gemini-4-neon" || e != "xhigh" {
		t.Fatalf("ACP indexed normalizeReported = (%q, %q)", m, e)
	}
	if m, e := cat.normalizeReported("gemini-3.5-flash-extra-low", ""); m != "gemini-3.5-flash" || e != "low" {
		t.Fatalf("ACP indexed normalizeReported extra-low = (%q, %q)", m, e)
	}
}

func TestProbeACPPrefersSessionDeleteOverClose(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "methods.log")
	pyFile := filepath.Join(dir, "server.py")
	bin := filepath.Join(dir, "fake-agy")
	pySrc := `import json, sys
log_file = sys.argv[1]
methods = []
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method", "")
    methods.append(method)
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1, "agentCapabilities": {"sessionCapabilities": {"delete": {}, "close": {}}}}})
    elif method == "session/new":
        send({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "sessionId": "sid-del-1",
                "configOptions": [
                    {"id": "model", "category": "model", "type": "select", "currentValue": "m1", "options": [{"value": "m1", "name": "Model 1"}]},
                ],
            },
        })
    elif method in ("session/delete", "session/close"):
        with open(log_file, "w") as f:
            f.write("\n".join(methods))
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
with open(log_file, "w") as f:
    f.write("\n".join(methods))
`
	if err := os.WriteFile(pyFile, []byte(pySrc), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.7.0"
  exit 0
fi
exec python3 "` + pyFile + `" "` + logFile + `"
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := New(Config{Binary: bin}).Probe(ctx)
	if err != nil || !p.OK || len(p.Models) != 1 || !p.Models[0].NoEffort {
		t.Fatalf("Probe = %+v, err = %v", p, err)
	}
	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	methods := strings.Split(strings.TrimSpace(string(b)), "\n")
	if !slices.Contains(methods, "session/delete") || slices.Contains(methods, "session/close") {
		t.Fatalf("methods = %v, want session/delete and not session/close", methods)
	}
}

func TestProbeACPFallbackToLegacyAvailableModels(t *testing.T) {
	dir := t.TempDir()
	pyFile := filepath.Join(dir, "server.py")
	bin := filepath.Join(dir, "fake-agy")
	pySrc := `import json, sys
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method", "")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif method == "session/new":
        send({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "sessionId": "sid-legacy",
                "models": {
                    "currentModelId": "gemini-4-neon-xhigh",
                    "availableModels": [
                        {"modelId": "gemini-4-neon-low", "name": "Gemini Neon (Low)"},
                        {"modelId": "gemini-4-neon-xhigh", "name": "Gemini Neon (XHigh)"},
                        {"modelId": "gemini-pro-orchestrator", "name": "Orchestrator"},
                    ],
                },
            },
        })
`
	if err := os.WriteFile(pyFile, []byte(pySrc), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.5.9"
  exit 0
fi
exec python3 "` + pyFile + `"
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
	if p.Models[0].ID != "gemini-4-neon" || !p.Models[0].Default || p.Models[0].DefaultEffort != "xhigh" || !slices.Equal(p.Models[0].Efforts, []string{"low", "xhigh"}) {
		t.Fatalf("Models[0] = %+v", p.Models[0])
	}
	if p.Models[1].ID != "gemini-pro-orchestrator" || !p.Models[1].NoEffort {
		t.Fatalf("Models[1] = %+v", p.Models[1])
	}
}

func TestProbeDiscoversModelsFallbackCLI(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env.txt")
	bin := filepath.Join(dir, "fake-agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.5.30"
  exit 0
fi
if [ "$1" = "models" ]; then
  echo "$AGY_CLI_DISABLE_AUTO_UPDATE" > "` + envFile + `"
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
	b, err := os.ReadFile(envFile)
	if err != nil || strings.TrimSpace(string(b)) != "true" {
		t.Fatalf("AGY_CLI_DISABLE_AUTO_UPDATE = %q, err = %v", string(b), err)
	}
}

func TestProbePreservesLastGoodCatalogAndClearsOnKeyChange(t *testing.T) {
	dir := t.TempDir()
	failFlag := filepath.Join(dir, "fail")
	bin := filepath.Join(dir, "fake-agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 1.6.4"
  exit 0
fi
if [ -f "` + failFlag + `" ]; then
  exit 1
fi
if [ "$1" = "models" ]; then
  printf 'gemini-4-neon-low\tGemini Neon (Low)\n'
  printf 'gemini-4-neon-high\tGemini Neon (High)\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	rt := New(Config{Binary: bin, Env: proc.Env{Vars: map[string]string{"ACCOUNT": "a"}}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	p1, err := rt.Probe(ctx)
	if err != nil || !p1.OK || len(p1.Models) != 1 || p1.Models[0].ID != "gemini-4-neon" {
		t.Fatalf("first Probe = %+v, err = %v", p1, err)
	}

	if err := os.WriteFile(failFlag, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	p2, err := rt.Probe(ctx)
	if err != nil || !p2.OK || len(p2.Models) != 1 || p2.Models[0].ID != "gemini-4-neon" {
		t.Fatalf("transient-failure Probe = %+v, err = %v, want preserved catalog", p2, err)
	}

	rt.cfg.Env = proc.Env{Vars: map[string]string{"ACCOUNT": "b"}}
	p3, err := rt.Probe(ctx)
	if err != nil || !p3.OK || len(p3.Models) != 0 {
		t.Fatalf("key-changed Probe = %+v, err = %v, want cleared catalog", p3, err)
	}
}

func TestProbeCacheInvalidatesOnFingerprintAndVersionChange(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	failModels := filepath.Join(dir, "fail-models")
	failVersion := filepath.Join(dir, "fail-version")
	verFile := filepath.Join(dir, "version.txt")
	if err := os.WriteFile(verFile, []byte("agy 1.6.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "fake-agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  if [ -f "` + failVersion + `" ]; then
    echo "broken binary" >&2
    exit 1
  fi
  cat "` + verFile + `"
  exit 0
fi
if [ -f "` + failModels + `" ]; then
  exit 1
fi
if [ "$1" = "models" ]; then
  printf 'gemini-4-neon-low\tGemini Neon (Low)\n'
  printf 'gemini-4-neon-high\tGemini Neon (High)\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	rt := New(Config{Binary: bin, Env: proc.Env{Vars: map[string]string{"HOME": home}}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	p1, err := rt.Probe(ctx)
	if err != nil || !p1.OK || len(p1.Models) != 1 {
		t.Fatalf("probe 1 = %+v, err = %v", p1, err)
	}

	if err := os.WriteFile(failModels, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	p2, err := rt.Probe(ctx)
	if err != nil || !p2.OK || len(p2.Models) != 1 {
		t.Fatalf("same-fingerprint transient failure = %+v, err = %v, want preserved", p2, err)
	}

	oauthPath := filepath.Join(home, ".gemini", "antigravity-oauth-token-unified")
	if err := os.MkdirAll(filepath.Dir(oauthPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oauthPath, []byte("switched-account"), 0o600); err != nil {
		t.Fatal(err)
	}
	p3, err := rt.Probe(ctx)
	if err != nil || !p3.OK || len(p3.Models) != 0 {
		t.Fatalf("auth-changed failure = %+v, err = %v, want cleared catalog", p3, err)
	}

	_ = os.Remove(failModels)
	p4, err := rt.Probe(ctx)
	if err != nil || !p4.OK || len(p4.Models) != 1 {
		t.Fatalf("probe 4 = %+v, err = %v", p4, err)
	}

	if err := os.WriteFile(failModels, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(verFile, []byte("agy 1.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p5, err := rt.Probe(ctx)
	if err != nil || !p5.OK || len(p5.Models) != 0 {
		t.Fatalf("version-changed failure = %+v, err = %v, want cleared catalog", p5, err)
	}

	_ = os.Remove(failModels)
	p6, err := rt.Probe(ctx)
	if err != nil || !p6.OK || len(p6.Models) != 1 {
		t.Fatalf("probe 6 = %+v, err = %v", p6, err)
	}

	if err := os.WriteFile(failVersion, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	p7, err := rt.Probe(ctx)
	if err != nil || p7.OK || len(p7.Models) != 0 {
		t.Fatalf("version-failed probe = %+v, err = %v, want OK=false and empty", p7, err)
	}
	if got := rt.modelCatalog().models; len(got) != 0 {
		t.Fatalf("cached catalog after version failure = %+v, want empty", got)
	}
}

func TestDiscoverModelCatalogCLIFastExitAndLargeOutput(t *testing.T) {
	dir := t.TempDir()
	fastBin := filepath.Join(dir, "fast-agy")
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	for i := range 30 {
		n := string(rune('a' + (i % 26)))
		b.WriteString("printf 'model-" + n + "-" + string(rune('0'+(i/10))) + string(rune('0'+(i%10))) + "-low\\tModel " + n + " (Low)\\n'\n")
		b.WriteString("printf 'model-" + n + "-" + string(rune('0'+(i/10))) + string(rune('0'+(i%10))) + "-high\\tModel " + n + " (High)\\n'\n")
	}
	if err := os.WriteFile(fastBin, []byte(b.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	for iter := range 20 {
		cat := discoverModelCatalogCLI(context.Background(), fastBin, agyEnv(proc.Env{}))
		if len(cat.models) != 30 {
			t.Fatalf("iter %d: got %d models, want 30", iter, len(cat.models))
		}
	}

	largeBin := filepath.Join(dir, "large-agy")
	largeScript := `#!/bin/sh
python3 -c '
import sys
sys.stdout.write("gemini-4-neon-low\tGemini Neon (Low)\n")
sys.stdout.write("gemini-4-neon-high\tGemini Neon (High)\n")
pad = "ignored-line-without-tab\n" * 4096
for _ in range(60):
    sys.stdout.write(pad)
sys.stdout.flush()
'
`
	if err := os.WriteFile(largeBin, []byte(largeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cat := discoverModelCatalogCLI(ctx, largeBin, agyEnv(proc.Env{}))
	if len(cat.models) != 1 || cat.models[0].ID != "gemini-4-neon" {
		t.Fatalf("large-output models = %+v, want gemini-4-neon", cat.models)
	}

	hangBin := filepath.Join(dir, "hang-agy")
	if err := os.WriteFile(hangBin, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hctx, hcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer hcancel()
	t0 := time.Now()
	hung := discoverModelCatalogCLI(hctx, hangBin, agyEnv(proc.Env{}))
	if len(hung.models) != 0 {
		t.Fatalf("hung models = %+v, want empty", hung.models)
	}
	if elapsed := time.Since(t0); elapsed > 2*time.Second {
		t.Fatalf("hung CLI took %s to abort, want < 2s", elapsed)
	}
}

func TestCollapseBareBaseUnnamedWithRemappedSiblings(t *testing.T) {
	raw := strings.Join([]string{
		"gemini-3.6-flash\tGemini 3.6 Flash",
		"gemini-3.6-flash-extra-low\tGemini 3.6 Flash (Low)",
		"gemini-3.6-flash-low\tGemini 3.6 Flash (Medium)",
		"gemini-3.6-flash-high\tGemini 3.6 Flash (High)",
	}, "\n")
	cat := parseAgyModelCatalog([]byte(raw))
	if len(cat.models) != 1 {
		t.Fatalf("models = %+v, want 1", cat.models)
	}
	m := cat.models[0]
	if m.ID != "gemini-3.6-flash" || m.Name != "Gemini 3.6 Flash" || m.NoEffort || !slices.Equal(m.Efforts, []string{"low", "medium", "high"}) {
		t.Fatalf("model = %+v", m)
	}
	if lm, le := cat.resolveLaunch("gemini-3.6-flash", "low"); lm != "gemini-3.6-flash-extra-low" || le != "" {
		t.Fatalf("resolveLaunch(low) = (%q, %q), want (gemini-3.6-flash-extra-low, \"\")", lm, le)
	}
	if lm, le := cat.resolveLaunch("gemini-3.6-flash", "medium"); lm != "gemini-3.6-flash-low" || le != "" {
		t.Fatalf("resolveLaunch(medium) = (%q, %q), want (gemini-3.6-flash-low, \"\")", lm, le)
	}
	if lm, le := cat.resolveLaunch("gemini-3.6-flash", "high"); lm != "gemini-3.6-flash" || le != "high" {
		t.Fatalf("resolveLaunch(high) = (%q, %q), want (gemini-3.6-flash, high)", lm, le)
	}
	if nm, ne := cat.normalizeReported("gemini-3.6-flash-extra-low", ""); nm != "gemini-3.6-flash" || ne != "low" {
		t.Fatalf("normalizeReported(extra-low) = (%q, %q)", nm, ne)
	}
	if nm, ne := cat.normalizeReported("gemini-3.6-flash-low", ""); nm != "gemini-3.6-flash" || ne != "medium" {
		t.Fatalf("normalizeReported(low) = (%q, %q)", nm, ne)
	}
	if nm, ne := cat.normalizeReported("gemini-3.6-flash", ""); nm != "gemini-3.6-flash" || ne != "" {
		t.Fatalf("normalizeReported(bare) = (%q, %q)", nm, ne)
	}
}
