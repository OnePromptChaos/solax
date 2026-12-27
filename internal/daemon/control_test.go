package daemon

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/localconfig"
)

func TestControlSocket(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d := &Daemon{paths: localconfig.Paths{Dir: "."}, conn: &conn.Conn{}}
	d.cfg.Machine.Name = "machine"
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
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
