package router_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/daemon"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMachineRuntimeConfigEndToEnd(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	saveServiceHooks(t)

	app := server.New([]byte("secret"), nil)
	defer app.Close()
	srv := httptest.NewServer(app.Handler)
	defer srv.Close()

	if _, err := service.InitOwner(ctx); err != nil {
		t.Fatal(err)
	}
	clientToken, _, err := auth.CreateClient(ctx, "", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(srv.URL, clientToken)

	machineToken, _ := auth.NewToken(auth.PrefixMachine)
	reg, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "dev-box", TokenHash: auth.Hash(machineToken)})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.MachineRuntimeConfigs(ctx, reg.MachineID); status(t, err) != http.StatusServiceUnavailable {
		t.Fatalf("offline get status = %v, want 503", err)
	}

	home, err := os.MkdirTemp("/tmp", "solax-rt-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	fakeAgy := filepath.Join(home, "fake-agy")
	if err := os.WriteFile(fakeAgy, []byte("#!/bin/sh\necho \"$HTTPS_PROXY|$CUSTOM_FLAG|$NO_PROXY\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(home, "missing-bin")
	paths := localconfig.Paths{Dir: home}
	if err := paths.Save(localconfig.Config{
		Backend: localconfig.Backend{URL: srv.URL},
		Machine: localconfig.Machine{Name: "dev-box"},
		Runtimes: localconfig.Runtimes{
			Config: map[string]localconfig.RuntimeConfig{
				"agy":    {Binary: fakeAgy},
				"pi":     {Binary: missing},
				"codex":  {Binary: missing},
				"claude": {Binary: missing},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := paths.SaveCredentials(localconfig.Credentials{
		MachineID:    reg.MachineID,
		MachineToken: machineToken,
	}); err != nil {
		t.Fatal(err)
	}

	testLog := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := daemon.New(paths, testLog)
	if err != nil {
		t.Fatalf("daemon.New: %v", err)
	}
	dCtx, stopDaemon := context.WithCancel(ctx)
	dDone := make(chan error, 1)
	go func() {
		err := d.Run(dCtx)
		dDone <- err
	}()
	defer func() {
		stopDaemon()
		<-dDone
	}()

	waitOnline := func(id string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			ms, err := c.Machines(ctx)
			for _, m := range ms {
				if m.ID == id && m.Online {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("machine %s did not come online: %+v, %v", id, ms, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitOnline(reg.MachineID)

	got, err := c.MachineRuntimeConfigs(ctx, reg.MachineID)
	if err != nil {
		t.Fatalf("MachineRuntimeConfigs: %v", err)
	}
	if got.Runtimes[protocol.KindAgy].Binary != fakeAgy {
		t.Fatalf("initial agy config = %+v, want binary %q", got.Runtimes[protocol.KindAgy], fakeAgy)
	}

	updated, err := c.UpdateMachineRuntimeConfig(ctx, reg.MachineID, protocol.KindAgy, protocol.UpdateRuntimeConfigRequest{
		Binary: fakeAgy,
		Env: map[string]string{
			"HTTPS_PROXY": "http://127.0.0.1:7890",
			"CUSTOM_FLAG": "enabled",
		},
	})
	if err != nil {
		t.Fatalf("UpdateMachineRuntimeConfig: %v", err)
	}
	if updated.Runtime != protocol.KindAgy || updated.Config.Env["CUSTOM_FLAG"] != "enabled" {
		t.Fatalf("updated = %+v", updated)
	}
	var agyVersion string
	for _, pr := range updated.Runtimes {
		if pr.Kind == protocol.KindAgy && pr.OK {
			agyVersion = pr.Version
		}
	}
	if !strings.HasPrefix(agyVersion, "http://127.0.0.1:7890|enabled|localhost,127.0.0.1,::1") {
		t.Fatalf("reloaded agy probe version = %q", agyVersion)
	}

	ms, err := c.Machines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundUpdated := false
	for _, m := range ms {
		if m.ID != reg.MachineID {
			continue
		}
		for _, pr := range m.Runtimes {
			if pr.Kind == protocol.KindAgy && pr.Version == agyVersion {
				foundUpdated = true
			}
		}
	}
	if !foundUpdated {
		t.Fatalf("server machines did not persist updated agy probe: %+v", ms)
	}

	if _, err := c.UpdateMachineRuntimeConfig(ctx, reg.MachineID, protocol.KindAgy, protocol.UpdateRuntimeConfigRequest{
		Env: map[string]string{"BAD KEY": "1"},
	}); status(t, err) != http.StatusBadRequest {
		t.Fatalf("invalid env key status = %v, want 400", err)
	}
	if _, err := c.UpdateMachineRuntimeConfig(ctx, reg.MachineID, "unknown-rt", protocol.UpdateRuntimeConfigRequest{
		Env: map[string]string{"A": "1"},
	}); status(t, err) != http.StatusBadRequest {
		t.Fatalf("unknown runtime status = %v, want 400", err)
	}

	oldToken, _ := auth.NewToken(auth.PrefixMachine)
	oldReg, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "old-box", TokenHash: auth.Hash(oldToken)})
	if err != nil {
		t.Fatal(err)
	}
	oldSup := supervisor.New(ctx, supervisor.Config{
		Send: func(context.Context, protocol.Event) error { return nil },
	})
	defer func() { _ = oldSup.Shutdown(context.Background()) }()
	oldConn := conn.New(srv.URL, oldToken, func(context.Context) protocol.MachineInfo {
		return protocol.MachineInfo{MachineID: oldReg.MachineID, Home: "/Users/dev"}
	}, nil)
	oldCtx, stopOld := context.WithCancel(ctx)
	oldDone := make(chan error, 1)
	go func() { oldDone <- oldConn.Run(oldCtx, oldSup.Handle) }()
	defer func() {
		stopOld()
		<-oldDone
	}()
	waitOnline(oldReg.MachineID)

	if _, err := c.MachineRuntimeConfigs(ctx, oldReg.MachineID); status(t, err) != http.StatusNotImplemented {
		t.Fatalf("unsupported daemon status = %v, want 501", err)
	}
}
