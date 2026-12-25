package daemon

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/runtime/claude"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/localconfig"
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

func TestSessionEnvPreservesRuntimePath(t *testing.T) {
	d := &Daemon{
		bin: "/opt/solax/bin",
		cfg: localconfig.Config{
			Backend: localconfig.Backend{URL: "http://127.0.0.1:8740"},
			Runtimes: localconfig.Runtimes{
				Config: map[string]localconfig.RuntimeConfig{
					"agy": {Env: map[string]string{"PATH": "/custom/bin:/usr/bin"}},
				},
			},
		},
	}
	env := d.sessionEnv(protocol.SessionStart{Runtime: protocol.KindAgy})
	want := "/opt/solax/bin" + string(os.PathListSeparator) + "/custom/bin:/usr/bin"
	if env["PATH"] != want {
		t.Fatalf("PATH = %q, want %q", env["PATH"], want)
	}
}

func TestReloadUpdatesRuntimes(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$HTTPS_PROXY|$NO_PROXY\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := localconfig.Paths{Dir: dir}
	initial := localconfig.Config{
		Backend: localconfig.Backend{URL: "http://10.0.1.5:8740"},
		Runtimes: localconfig.Runtimes{
			Config: map[string]localconfig.RuntimeConfig{
				"agy": {Binary: bin},
			},
		},
	}
	if err := p.Save(initial); err != nil {
		t.Fatal(err)
	}
	eff, err := p.LoadEffective()
	if err != nil {
		t.Fatal(err)
	}
	ds, err := buildRuntimes(eff, "")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := &Daemon{
		paths:    p,
		cfg:      eff,
		runtimes: ds,
		log:      log,
	}
	d.conn = conn.New(eff.Backend.URL, "tok", d.hello, log)

	updated := initial
	updated.Runtimes.Config["agy"] = localconfig.RuntimeConfig{
		Binary: bin,
		Env:    map[string]string{"HTTPS_PROXY": "http://127.0.0.1:7890"},
	}
	if err := p.Save(updated); err != nil {
		t.Fatal(err)
	}
	if err := d.reload(t.Context()); err != nil {
		t.Fatalf("reload: %v", err)
	}

	agyRT, err := agent.Find(d.currentRuntimes(), protocol.KindAgy)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := agyRT.Probe(t.Context())
	if err != nil || !probe.OK {
		t.Fatalf("Probe = %+v, err = %v", probe, err)
	}
	want := "http://127.0.0.1:7890|localhost,127.0.0.1,::1,10.0.1.5"
	if probe.Version != want {
		t.Fatalf("Version = %q, want %q", probe.Version, want)
	}

	bad := updated
	bad.Runtimes.Config["agy"] = localconfig.RuntimeConfig{Binary: bin, Env: map[string]string{"BAD KEY": "1"}}
	if err := p.Save(bad); err != nil {
		t.Fatal(err)
	}
	if err := d.reload(t.Context()); err == nil || !strings.Contains(err.Error(), "runtimes.config.agy.env") {
		t.Fatalf("reload(invalid) = %v", err)
	}
	agyRT2, _ := agent.Find(d.currentRuntimes(), protocol.KindAgy)
	if probe2, _ := agyRT2.Probe(t.Context()); probe2.Version != want {
		t.Fatalf("after failed reload, Version = %q, want %q", probe2.Version, want)
	}
}

func TestGetAndUpdateRuntimeConfig(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$HTTPS_PROXY|$CUSTOM_ENV|$NO_PROXY\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := localconfig.Paths{Dir: dir}
	initial := localconfig.Config{
		Backend: localconfig.Backend{URL: "http://10.0.1.5:8740"},
		Runtimes: localconfig.Runtimes{
			Config: map[string]localconfig.RuntimeConfig{
				"agy": {Binary: bin},
			},
		},
	}
	if err := p.Save(initial); err != nil {
		t.Fatal(err)
	}
	eff, err := p.LoadEffective()
	if err != nil {
		t.Fatal(err)
	}
	ds, err := buildRuntimes(eff, "")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := &Daemon{paths: p, cfg: eff, runtimes: ds, log: log}
	d.conn = conn.New(eff.Backend.URL, "tok", d.hello, log)

	got, err := d.GetRuntimeConfigs(t.Context())
	if err != nil {
		t.Fatalf("GetRuntimeConfigs: %v", err)
	}
	if got.Runtimes[protocol.KindAgy].Binary != bin {
		t.Fatalf("initial binary = %q, want %q", got.Runtimes[protocol.KindAgy].Binary, bin)
	}

	res, err := d.UpdateRuntimeConfig(t.Context(), protocol.UpdateRuntimeConfigRequest{
		Runtime: protocol.KindAgy,
		Binary:  bin,
		Env: map[string]string{
			"HTTPS_PROXY": "http://127.0.0.1:7890",
			"CUSTOM_ENV":  "hello",
		},
	})
	if err != nil {
		t.Fatalf("UpdateRuntimeConfig: %v", err)
	}
	if res.Runtime != protocol.KindAgy || res.Config.Env["CUSTOM_ENV"] != "hello" {
		t.Fatalf("UpdateRuntimeConfig response = %+v", res)
	}
	var agyProbe protocol.RuntimeProbe
	for _, pr := range res.Runtimes {
		if pr.Kind == protocol.KindAgy {
			agyProbe = pr
		}
	}
	wantVer := "http://127.0.0.1:7890|hello|localhost,127.0.0.1,::1,10.0.1.5"
	if !agyProbe.OK || agyProbe.Version != wantVer {
		t.Fatalf("agy probe = %+v, want version %q", agyProbe, wantVer)
	}

	if _, err := d.UpdateRuntimeConfig(t.Context(), protocol.UpdateRuntimeConfigRequest{
		Runtime: protocol.KindAgy,
	}); err != nil {
		t.Fatalf("clear agy: %v", err)
	}
	after, err := d.GetRuntimeConfigs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Runtimes) != 0 {
		t.Fatalf("after clear, runtimes = %+v, want empty", after.Runtimes)
	}

	if _, err := d.UpdateRuntimeConfig(t.Context(), protocol.UpdateRuntimeConfigRequest{
		Runtime: "unknown-rt",
		Env:     map[string]string{"A": "1"},
	}); err == nil {
		t.Fatal("expected error for unknown runtime")
	}
	if _, err := d.UpdateRuntimeConfig(t.Context(), protocol.UpdateRuntimeConfigRequest{
		Runtime: protocol.KindAgy,
		Env:     map[string]string{"A=B": "1"},
	}); err == nil {
		t.Fatal("expected error for invalid env key")
	}
}
