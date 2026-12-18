package daemon

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/localconfig"
)

func TestControlSocket(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopped, stop := context.WithCancel(t.Context())
	defer stop()
	d := &Daemon{paths: localconfig.Paths{Dir: "."}, conn: &conn.Conn{}, stop: stop}
	d.cfg.Machine.Name = "machine"
	if err := os.WriteFile(d.paths.Log(), []byte("ready\n"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.serveControl(ctx) }()
	c := NewClient(d.paths.Socket())
	defer c.hc.CloseIdleConnections()
	for {
		status, err := c.Status(ctx)
		if err == nil {
			if status.PID != os.Getpid() || status.Machine != "machine" {
				t.Fatalf("unexpected status: %+v", status)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatalf("control server exited: %v", err)
		case <-ctx.Done():
			t.Fatalf("no status: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := c.Reload(ctx); err == nil {
		t.Fatal("reload accepted a missing backend")
	}
	var logs strings.Builder
	if err := c.Logs(ctx, &logs, false); err != nil || logs.String() != "ready\n" {
		t.Fatalf("logs = %q, %v", logs.String(), err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped.Done():
	case <-ctx.Done():
		t.Fatal("stop did not cancel the daemon")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
