package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/runtime"
	"github.com/austiecodes/solax/internal/assets"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/daemon/control"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/internal/svc"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

var Version = "dev"

const probeTimeout = 5 * time.Second

const runtimeWatch = 30 * time.Second

type Daemon struct {
	paths  localconfig.Paths
	creds  localconfig.Credentials
	log    *slog.Logger
	assets string
	bin    string

	mu  sync.RWMutex
	cfg localconfig.Config

	runtimes []agent.Runtime
	fpMu     sync.Mutex
	fp       string
	sup      *supervisor.Supervisor
	conn     *conn.Conn
	stop     context.CancelFunc
}

func New(paths localconfig.Paths, log *slog.Logger) (*Daemon, error) {
	cfg, err := paths.LoadEffective()
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	creds, err := paths.LoadCredentials()
	if err != nil {
		return nil, err
	}
	if creds.MachineToken == "" || creds.MachineID == "" {
		return nil, errors.New(`machine is not set up: run "solax daemon start"`)
	}

	state := cfg.Machine.StateDir
	assetsDir := filepath.Join(state, "assets")
	if err := assets.Release(assetsDir); err != nil {
		return nil, fmt.Errorf("release assets: %w", err)
	}
	bin := ""
	if exe, err := os.Executable(); err == nil {
		bin = filepath.Dir(exe)
	}
	ds, err := runtime.All(state, cfg.Runtimes.ClaudeCompatible...)
	if err != nil {
		return nil, err
	}
	d := &Daemon{paths: paths, cfg: cfg, creds: creds, log: log, assets: assetsDir, bin: bin, runtimes: ds}
	d.conn = conn.New(cfg.Backend.URL, creds.MachineToken, d.hello, d.heartbeat, d.handle, log)
	return d, nil
}

func (d *Daemon) config() localconfig.Config {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg
}

func (d *Daemon) Run(ctx context.Context) error {
	ctx, d.stop = context.WithCancel(ctx)
	defer d.stop()
	d.sup = supervisor.New(ctx, supervisor.Config{
		Runtimes: d.runtimes,
		Prompt:   func(role protocol.SessionRole) (string, error) { return assets.Prompt(d.assets, role) },
		Plugin:   func(kind ir.Kind) string { return assets.Plugin(d.assets, kind) },
		Env:      d.sessionEnv,
		Workspace: workspace.Sources{
			protocol.WorkspaceLocal:   workspace.Local{Expand: localconfig.ExpandHome},
			protocol.WorkspaceManaged: workspace.Managed{Root: d.paths.Projects()},
			protocol.WorkspaceSuper:   workspace.Fixed{Dir: d.paths.Super()},
		}.Prepare,
		MaxSlots: d.config().Machine.MaxSessions,
		Send:     d.conn.Send,
		Log:      d.log,
	})

	errc := make(chan error, 2)
	go func() { errc <- control.Serve(ctx, d.paths.Socket(), d) }()
	go func() { errc <- d.conn.Run(ctx) }()
	go d.watchRuntimes(ctx, runtimeWatch)

	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	return errors.Join(err, d.sup.Shutdown(context.WithoutCancel(ctx)))
}

func (d *Daemon) sessionEnv(e protocol.SessionEnsure) map[string]string {
	env := map[string]string{
		"SOLAX_SERVER":  d.config().Backend.URL,
		"SOLAX_TOKEN":   e.AgentToken,
		"SOLAX_AGENT":   e.Agent,
		"SOLAX_SESSION": e.SessionID,
		locale.EnvLang:  locale.English,
	}
	if e.Task != "" {
		env["SOLAX_TASK"] = e.Task
	}
	if d.bin != "" {
		env["PATH"] = d.bin + string(os.PathListSeparator) + os.Getenv("PATH")
	}
	return env
}

func (d *Daemon) Status() control.Status {
	cfg := d.config()
	st := control.Status{
		PID: os.Getpid(), Version: Version, Machine: cfg.Machine.Name, Backend: cfg.Backend.URL,
		Connected: d.conn.Connected(),
	}
	if d.sup != nil {
		st.FreeSlots, st.Sessions = d.sup.FreeSlots(), d.sup.States()
	}
	return st
}

func (d *Daemon) Reload(ctx context.Context) error {
	cfg, err := d.paths.LoadEffective()
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if d.config().Backend.URL != cfg.Backend.URL {
		return errors.New(`config: backend.url changed: run "solax daemon restart"`)
	}
	d.mu.Lock()
	d.cfg = cfg
	d.mu.Unlock()
	if d.sup != nil {
		d.sup.SetMaxSlots(cfg.Machine.MaxSessions)
	}
	return d.conn.Send(ctx, protocol.Envelope{Type: protocol.TypeHello, Payload: mustJSON(d.hello(ctx))})
}

func (d *Daemon) Stop() {
	if d.stop != nil {
		d.stop()
	}
}

func (d *Daemon) Logs(ctx context.Context, w io.Writer, follow bool) error {
	return svc.Tail(ctx, d.paths.Log(), w, follow)
}

func (d *Daemon) handle(ctx context.Context, env protocol.Envelope) protocol.Ack {
	return d.sup.Handle(ctx, env)
}

func (d *Daemon) hello(ctx context.Context) protocol.Hello {
	fp := d.fingerprints()
	d.fpMu.Lock()
	d.fp = fp
	d.fpMu.Unlock()
	cfg := d.config()
	h := protocol.Hello{MachineID: d.creds.MachineID, MachineName: cfg.Machine.Name, DaemonVersion: Version}
	if d.sup != nil {
		h.FreeSlots, h.Sessions = d.sup.FreeSlots(), d.sup.States()
	}
	for _, drv := range d.runtimes {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		p, err := drv.Probe(pctx)
		cancel()
		dp := protocol.RuntimeProbe{Kind: drv.Kind(), Version: p.Version, OK: p.OK && err == nil, Problem: p.Problem, Caps: p.Caps, Commands: p.Commands}
		if err != nil {
			dp.OK, dp.Problem = false, err.Error()
		}
		if !dp.OK {
			d.log.Info("agent CLI not available", "runtime", drv.Kind(), "problem", dp.Problem)
		}
		h.Runtimes = append(h.Runtimes, dp)
	}
	return h
}

func (d *Daemon) watchRuntimes(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		d.fpMu.Lock()
		last := d.fp
		d.fpMu.Unlock()
		if !d.conn.Connected() || d.fingerprints() == last {
			continue
		}
		d.log.Info("agent CLIs changed: probing again")
		if err := d.conn.Send(ctx, protocol.Envelope{Type: protocol.TypeHello, Payload: mustJSON(d.hello(ctx))}); err != nil {
			d.log.Warn("send hello", "err", err)
		}
	}
}

type fingerprinter interface {
	Fingerprint() string
}

func (d *Daemon) fingerprints() string {
	var b strings.Builder
	for _, drv := range d.runtimes {
		if f, ok := drv.(fingerprinter); ok {
			b.WriteString(f.Fingerprint())
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (d *Daemon) heartbeat() protocol.Heartbeat {
	return protocol.Heartbeat{FreeSlots: d.sup.FreeSlots(), Sessions: d.sup.States()}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return b
}
