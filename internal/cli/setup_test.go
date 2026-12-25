package cli

import (
	"net"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/svc"
)

func TestSetupLocal(t *testing.T) {
	bin := buildSolax(t)
	home := t.TempDir()
	p := localconfig.Paths{Dir: home}
	addr := "127.0.0.1:" + strconv.Itoa(freePort(t))

	solax := func(args ...string) string { return solaxIn(t, bin, home, args...) }
	t.Cleanup(func() { stopAll(t, bin, home) })
	creds := func() localconfig.Credentials {
		t.Helper()
		c, err := p.LoadCredentials()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	daemonPID := func() int {
		t.Helper()
		pid, ok, err := svc.Running(p.PID())
		if err != nil || !ok {
			t.Fatalf("daemon: running=%t, %v", ok, err)
		}
		return pid
	}

	out := solax("setup", "local", "--addr", addr)
	for _, want := range []string{
		"server  created", "server  started", "daemon  started",
		"solax machine list", "solax project add demo", "solax chat --project demo\n", "solax bot add reviewer",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("first run: no %q in:\n%s", want, out)
		}
	}
	first := creds()
	if first.ClientToken == "" || first.MachineID == "" {
		t.Fatalf("first run: credentials %+v; want a client token and a machine", first)
	}
	pid1 := daemonPID()
	if out := solax("machine", "list"); !strings.Contains(out, first.MachineID) || !strings.Contains(out, "approved") {
		t.Errorf("machine list:\n%s\nwant %s approved", out, first.MachineID)
	}

	out = solax("setup", "local", "--addr", addr)
	if strings.Contains(out, "created") || strings.Contains(out, "started") {
		t.Errorf("second run changed something:\n%s", out)
	}
	if c := creds(); c != first {
		t.Errorf("second run: credentials %+v, want %+v", c, first)
	}
	if pid := daemonPID(); pid != pid1 {
		t.Errorf("second run: daemon pid %d, want %d", pid, pid1)
	}

	bad := first
	bad.ClientToken = "sxc_bad"
	if err := p.SaveCredentials(bad); err != nil {
		t.Fatal(err)
	}
	solax("setup", "local", "--addr", addr)
	c := creds()
	if c.ClientToken == "sxc_bad" || c.ClientToken == first.ClientToken || c.MachineID != first.MachineID {
		t.Errorf("bad token: credentials %+v; want a new token and machine %s", c, first.MachineID)
	}
	if pid := daemonPID(); pid != pid1 {
		t.Errorf("bad token: daemon pid %d, want %d (no restart)", pid, pid1)
	}
	solax("machine", "list")

	solax("server", "stop")
	if err := os.RemoveAll(p.ServerDir()); err != nil {
		t.Fatal(err)
	}
	out = solax("setup", "local", "--addr", addr)
	if !strings.Contains(out, "server  created") {
		t.Errorf("new database: no %q in:\n%s", "server  created", out)
	}
	c = creds()
	if c.MachineID == "" || c.MachineID == first.MachineID {
		t.Errorf("new database: machine %q; want a new one", c.MachineID)
	}
	if pid := daemonPID(); pid == pid1 {
		t.Errorf("new database: daemon pid %d; want a restart", pid)
	}
	if out := solax("machine", "list"); !strings.Contains(out, c.MachineID) {
		t.Errorf("machine list:\n%s\nwant %s", out, c.MachineID)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "SOLAX_") {
			env = append(env, kv)
		}
	}
	return env
}
