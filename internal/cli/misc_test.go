package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRecallByType(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/objects/{type}/{id}", func(w http.ResponseWriter, r *http.Request) {
		obj := protocol.Object{Type: r.PathValue("type"), ID: r.PathValue("id"), Summary: "Found"}
		_ = json.NewEncoder(w).Encode(obj)
	})
	useTestServer(t, mux, "test")
	for _, kind := range []string{"bot", "machine", "project"} {
		out, err := run(t, "recall", "--"+kind, "123")
		if err != nil || out != "123 ("+kind+")\nFound\n" {
			t.Errorf("recall --%s 123 = %q, %v", kind, out, err)
		}
	}
	out, err := run(t, "--json", "recall", "--bot=bot_123")
	var obj protocol.Object
	if err != nil || json.Unmarshal([]byte(out), &obj) != nil || obj.Type != "bot" || obj.ID != "bot_123" {
		t.Fatalf("recall JSON = %q, %v", out, err)
	}
}

func TestRecallRequiresOneTypeAndID(t *testing.T) {
	useTestServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid input reached the server")
	}), "test")
	for _, args := range [][]string{
		{}, {"bot_123"}, {"--bot"}, {"--bot", " "}, {"--bot", "a", "extra"},
		{"--bot", "a", "--machine", "m"}, {"--unknown", "a"},
	} {
		if _, err := run(t, append([]string{"recall"}, args...)...); err == nil {
			t.Errorf("accepted recall %s", strings.Join(args, " "))
		}
	}
}

func TestMachineModels(t *testing.T) {
	machines := []protocol.Machine{
		{
			ID: "mch_mac", Name: "mac", State: protocol.MachineApproved, Online: true,
			Runtimes: []protocol.RuntimeProbe{
				{
					Kind: protocol.KindAgy, Version: "1.6.4", OK: true,
					Models: []protocol.ModelInfo{
						{
							ID: "gemini-4-neon", Name: "Gemini Neon",
							Efforts: []string{"xhigh", "low", "high", "medium"}, DefaultEffort: "high", Default: true,
						},
						{
							ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)",
							NoEffort: true,
						},
					},
				},
				{
					Kind: protocol.KindClaude, Version: "2.0.0", OK: true,
					Models: []protocol.ModelInfo{
						{ID: "claude-opus-5-5", Efforts: []string{"low", "medium", "high"}},
					},
				},
			},
		},
		{
			ID: "mch_linux", Name: "linux", State: protocol.MachineApproved, Online: true,
			Runtimes: []protocol.RuntimeProbe{
				{
					Kind: protocol.KindCodex, Version: "0.9.0", OK: true,
					Models: []protocol.ModelInfo{
						{ID: "gpt-5.5", Name: "GPT-5.5", DefaultEffort: "medium"},
					},
				},
				{Kind: protocol.KindPi, OK: false},
			},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/machines", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(machines)
	})
	useTestServer(t, mux, "test")

	out, err := run(t, "machine", "models")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"MACHINE", "RUNTIME", "MODEL", "NAME", "EFFORTS", "DEFAULT",
		"gemini-4-neon", "Gemini Neon", "low, medium, high*, xhigh", "*",
		"gemini-pro-orchestrator-neon", "Orchestrator (Neon)",
		"claude-opus-5-5", "low, medium, high",
		"gpt-5.5", "minimal, low, medium*, high, xhigh, max",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("machine models output missing %q:\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "gemini-pro-orchestrator-neon") {
			fields := strings.Fields(line)
			if fields[len(fields)-1] != "-" {
				t.Errorf("no-effort line = %q, want '-' effort column", line)
			}
		}
	}

	filtered, err := run(t, "machine", "models", "mac", "--runtime", "agy")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filtered, "gemini-4-neon") || strings.Contains(filtered, "claude-opus-5-5") || strings.Contains(filtered, "gpt-5.5") {
		t.Fatalf("filtered output =\n%s", filtered)
	}

	byID, err := run(t, "machine", "models", "mch_linux")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(byID, "gpt-5.5") || strings.Contains(byID, "gemini-4-neon") {
		t.Fatalf("machine ID filter output =\n%s", byID)
	}

	entries := runJSON[[]machineRuntimeModels](t, "machine", "models", "mac", "--runtime", "agy")
	if len(entries) != 1 || entries[0].MachineID != "mch_mac" || entries[0].Machine != "mac" || entries[0].Runtime != protocol.KindAgy || len(entries[0].Models) != 2 {
		t.Fatalf("machine models JSON = %+v", entries)
	}

	if _, err := run(t, "machine", "models", "missing"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing machine error = %v", err)
	}
	if _, err := run(t, "machine", "models", "--runtime", " "); err == nil {
		t.Fatal("empty --runtime should fail")
	}
}

func TestTryEffortFlagAndPrintEventConfig(t *testing.T) {
	cmd := tryCmd(&globals{})
	if cmd.Flags().Lookup("effort") == nil {
		t.Fatal("try command missing --effort flag")
	}

	var buf bytes.Buffer
	eBoth := protocol.Event{Seq: 1, Update: protocol.ConfigOptionUpdate("gemini-4-neon", "xhigh")}
	printEvent(&buf, eBoth, false, false)
	if got := buf.String(); !strings.Contains(got, "model=gemini-4-neon effort=xhigh") {
		t.Fatalf("printEvent both = %q", got)
	}

	buf.Reset()
	eModelOnly := protocol.Event{Seq: 2, Update: protocol.ConfigOptionUpdate("gemini-pro-orchestrator-neon", "")}
	printEvent(&buf, eModelOnly, false, false)
	if got := buf.String(); !strings.Contains(got, "model=gemini-pro-orchestrator-neon") || strings.Contains(got, "effort=") {
		t.Fatalf("printEvent model only = %q", got)
	}

	buf.Reset()
	eEmptyVals := protocol.Event{Seq: 3, Update: acp.SessionUpdateConfigOptionUpdate{
		ConfigOptions: protocol.SessionConfigState{Runtime: protocol.KindAgy}.Options(),
	}}
	printEvent(&buf, eEmptyVals, false, false)
	if got := buf.String(); strings.Contains(got, "model=") || strings.Contains(got, "effort=") {
		t.Fatalf("printEvent empty values = %q", got)
	}
}
