package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/svc"
)

func buildSolax(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs the solax binary")
	}
	bin := filepath.Join(t.TempDir(), "solax")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/austiecodes/solax/cmd/solax").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func solaxIn(t *testing.T, bin, home string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(cleanEnv(), localconfig.EnvHome+"="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("solax %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func stopAll(t *testing.T, bin, home string) {
	t.Helper()
	for _, s := range []string{"daemon", "server"} {
		cmd := exec.Command(bin, s, "stop")
		cmd.Env = append(cleanEnv(), localconfig.EnvHome+"="+home)
		_ = cmd.Run()
	}
}

func machineRow(t *testing.T, list, id string) []string {
	t.Helper()
	for line := range strings.SplitSeq(list, "\n") {
		if strings.Contains(line, id) {
			return strings.Fields(line)
		}
	}
	t.Fatalf("machine %s not in:\n%s", id, list)
	return nil
}

func pairCode(t *testing.T, out string) string {
	t.Helper()
	m := regexp.MustCompile(`solax machine approve (\S+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no pairing code in:\n%s", out)
	}
	return m[1]
}

func TestDaemonStartWithServer(t *testing.T) {
	bin := buildSolax(t)
	serverHome, machineHome := t.TempDir(), t.TempDir()
	addr := "127.0.0.1:" + strconv.Itoa(freePort(t))
	url := "http://" + addr
	t.Cleanup(func() {
		stopAll(t, bin, serverHome)
		stopAll(t, bin, machineHome)
	})
	solaxIn(t, bin, serverHome, "setup", "local", "--addr", addr)

	out := solaxIn(t, bin, machineHome, "daemon", "start", "--server", url)
	code := pairCode(t, out)

	p := localconfig.Paths{Dir: machineHome}
	cfg, err := p.LoadEffective()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Backend.URL != url {
		t.Errorf("config backend.url %q, want %q", cfg.Backend.URL, url)
	}
	creds, err := p.LoadCredentials()
	if err != nil || creds.MachineID == "" {
		t.Fatalf("credentials %+v, %v; want a machine", creds, err)
	}
	if _, ok, err := svc.Running(p.PID()); err != nil || !ok {
		log, _ := os.ReadFile(p.Log())
		t.Fatalf("daemon on the new machine: running=%t, %v\nlog:\n%s", ok, err, log)
	}
	list := solaxIn(t, bin, serverHome, "machine", "list")
	if row := machineRow(t, list, creds.MachineID); len(row) < 4 || row[2] != "pending" {
		t.Errorf("before approval: row %q, want %s pending", row, creds.MachineID)
	}

	solaxIn(t, bin, serverHome, "machine", "approve", code)

	deadline := time.Now().Add(30 * time.Second)
	for {
		row := machineRow(t, solaxIn(t, bin, serverHome, "machine", "list"), creds.MachineID)
		if len(row) >= 4 && row[2] == "approved" && row[3] == "true" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after approval: row %q, want %s approved and online", row, creds.MachineID)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
