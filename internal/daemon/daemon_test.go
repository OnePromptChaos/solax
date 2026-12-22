package daemon

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/runtime/claude"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestHelloInstalledRuntime(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fork")
	ds := []agent.Runtime{claude.New(claude.Config{Kind: "fork", Binary: bin})}
	d := &Daemon{runtimes: ds, log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	h := d.hello(t.Context())
	if len(h.Runtimes) != 1 || h.Runtimes[0].Kind != "fork" || h.Runtimes[0].OK {
		t.Fatalf("runtimes = %+v, want the fork as not working", h.Runtimes)
	}
	before := d.fingerprints()
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 1.2.3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if d.fingerprints() == before {
		t.Fatal("fingerprints did not change after the install")
	}
	h = d.hello(t.Context())
	if len(h.Runtimes) != 1 || h.Runtimes[0].Kind != protocol.Kind("fork") || !h.Runtimes[0].OK || h.Runtimes[0].Version != "1.2.3" {
		t.Fatalf("runtimes = %+v, want the fork as working", h.Runtimes)
	}
	if d.fp != d.fingerprints() {
		t.Fatal("hello did not keep the fingerprints it probed")
	}
}

func TestSessionTargetEnvironment(t *testing.T) {
	d := &Daemon{}
	for _, bot := range []string{"", "coder"} {
		env := d.sessionEnv(protocol.SessionStart{Bot: bot, Runtime: "custom-fork"})
		name, hasBot := env["SOLAX_BOT"]
		if env["SOLAX_RUNTIME"] != "custom-fork" || hasBot != (bot != "") || name != bot {
			t.Errorf("target environment = %v", env)
		}
		if _, ok := env["SOLAX_AGENT"]; ok {
			t.Error("the session has a retired variable")
		}
	}
}
