package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/agent/runtime"
	"github.com/austiecodes/solax/internal/assets"
	"github.com/austiecodes/solax/internal/buildinfo"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/daemon/lsp"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/pkg/protocol"
)

var Version = buildinfo.Effective()

const probeTimeout = 10 * time.Second

const runtimeWatch = 30 * time.Second

type Daemon struct {
	paths  localconfig.Paths
	creds  localconfig.Credentials
	log    *slog.Logger
	assets string
	bin    string

	cfgOpMu  sync.Mutex
	mu       sync.RWMutex
	cfg      localconfig.Config
	runtimes []agent.Runtime

	fpMu sync.Mutex
	fp   string
	sup  *supervisor.Supervisor
	conn *conn.Conn
	stop context.CancelFunc
}

func New(paths localconfig.Paths, log *slog.Logger) (*Daemon, error) {
	if log == nil {
		log = slog.Default()
	}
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
	ds, err := buildRuntimes(cfg)
	if err != nil {
		return nil, err
	}
	d := &Daemon{paths: paths, cfg: cfg, creds: creds, log: log, assets: assetsDir, bin: bin, runtimes: ds}
	d.conn = conn.New(cfg.Backend.URL, creds.MachineToken, d.hello, log)
	return d, nil
}

func buildRuntimes(cfg localconfig.Config) ([]agent.Runtime, error) {
	var bypass []string
	if h := proc.BypassHost(cfg.Backend.URL); h != "" {
		bypass = []string{h}
	}
	return runtime.Build(runtime.Options{
		StateDir: cfg.Machine.StateDir,
		Runtimes: cfg.Runtimes,
		Bypass:   bypass,
	})
}

func (d *Daemon) config() localconfig.Config {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg
}

func (d *Daemon) currentRuntimes() []agent.Runtime {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.runtimes
}

func (d *Daemon) Run(ctx context.Context) error {
	ctx, d.stop = context.WithCancel(ctx)
	defer d.stop()
	lspMgr := lsp.NewManager(lsp.Options{
		ConfigPath: filepath.Join(d.paths.Dir, "lsp.json"),
		Log:        d.log,
	})
	d.sup = supervisor.New(ctx, supervisor.Config{
		LookupRuntimes: d.currentRuntimes,
		Prompt:         func(role protocol.SessionRole) (string, error) { return assets.Prompt(d.assets, role) },
		Plugin:         func(kind protocol.Kind) string { return assets.Plugin(d.assets, kind) },
		Env:            d.sessionEnv,
		Workspace: workspace.Sources{
			protocol.WorkspaceLocal:   workspace.Local{Expand: localconfig.ExpandHome},
			protocol.WorkspaceManaged: workspace.Managed{Root: d.paths.Projects()},
		}.Prepare,
		LSP:            lspMgr,
		RuntimeConfigs: d,
		Send:           d.conn.Send,
		Log:            d.log,
	})

	errc := make(chan error, 2)
	go func() { errc <- d.serveControl(ctx) }()
	go func() { errc <- d.conn.Run(ctx, d.sup) }()
	go d.watchRuntimes(ctx, runtimeWatch)

	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	return errors.Join(err, d.sup.Shutdown(context.WithoutCancel(ctx)), lspMgr.Close())
}

func (d *Daemon) sessionEnv(e protocol.SessionStart) map[string]string {
	cfg := d.config()
	env := map[string]string{
		"SOLAX_SERVER":  cfg.Backend.URL,
		"SOLAX_TOKEN":   e.AgentToken,
		"SOLAX_RUNTIME": string(e.Runtime),
		"SOLAX_SESSION": e.SessionID,
		locale.EnvLang:  locale.English,
	}
	if e.Bot != "" {
		env["SOLAX_BOT"] = e.Bot
	}
	if e.Task != "" {
		env["SOLAX_TASK"] = e.Task
	}
	if d.bin != "" {
		basePath := cfg.Runtimes.Resolve(string(e.Runtime)).Env["PATH"]
		if basePath == "" {
			basePath = os.Getenv("PATH")
		}
		env["PATH"] = d.bin + string(os.PathListSeparator) + basePath
	}
	return env
}

func (d *Daemon) status() Status {
	cfg := d.config()
	st := Status{
		PID: os.Getpid(), Version: Version, Machine: cfg.Machine.Name, Backend: cfg.Backend.URL,
		Connected: d.conn.Connected(),
	}
	if d.sup != nil {
		st.Sessions = d.sup.States()
	}
	return st
}

func (d *Daemon) reload(ctx context.Context) error {
	d.cfgOpMu.Lock()
	defer d.cfgOpMu.Unlock()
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
	ds, err := buildRuntimes(cfg)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.cfg = cfg
	d.runtimes = ds
	d.mu.Unlock()
	return d.conn.Refresh(ctx)
}

func (d *Daemon) GetRuntimeConfigs(_ context.Context) (protocol.MachineRuntimeConfigs, error) {
	d.cfgOpMu.Lock()
	defer d.cfgOpMu.Unlock()
	var cfg localconfig.Config
	if d.paths.Dir != "" {
		var err error
		cfg, err = d.paths.Load()
		if err != nil {
			return protocol.MachineRuntimeConfigs{}, err
		}
	} else {
		cfg = d.config()
	}
	out := protocol.MachineRuntimeConfigs{
		Runtimes: make(map[protocol.Kind]protocol.RuntimeConfig, len(cfg.Runtimes.Config)),
	}
	for name, rc := range cfg.Runtimes.Config {
		if rc.IsZero() {
			continue
		}
		item := protocol.RuntimeConfig{Binary: strings.TrimSpace(rc.Binary)}
		if len(rc.Env) > 0 {
			item.Env = maps.Clone(rc.Env)
		}
		out.Runtimes[protocol.Kind(name)] = item
	}
	return out, nil
}

func (d *Daemon) UpdateRuntimeConfig(ctx context.Context, req protocol.UpdateRuntimeConfigRequest) (protocol.UpdateRuntimeConfigResponse, error) {
	d.cfgOpMu.Lock()
	defer d.cfgOpMu.Unlock()

	kind := strings.TrimSpace(string(req.Runtime))
	if !localconfig.ValidRuntimeName(kind) {
		return protocol.UpdateRuntimeConfigResponse{}, fmt.Errorf("%w: invalid runtime name %q", errs.ErrInvalid, req.Runtime)
	}
	rc := localconfig.RuntimeConfig{Binary: strings.TrimSpace(req.Binary)}
	if len(req.Env) > 0 {
		rc.Env = make(map[string]string, len(req.Env))
		for k, v := range req.Env {
			if !localconfig.ValidEnvKey(k) {
				return protocol.UpdateRuntimeConfigResponse{}, fmt.Errorf("%w: invalid environment variable name %q", errs.ErrInvalid, k)
			}
			if !localconfig.ValidEnvValue(v) {
				return protocol.UpdateRuntimeConfigResponse{}, fmt.Errorf("%w: invalid environment variable value for %q", errs.ErrInvalid, k)
			}
			rc.Env[k] = v
		}
	}

	if d.paths.Dir == "" {
		return protocol.UpdateRuntimeConfigResponse{}, errors.New("daemon has no config path")
	}
	cfg, err := d.paths.Load()
	if err != nil {
		return protocol.UpdateRuntimeConfigResponse{}, err
	}
	nextConfig := make(map[string]localconfig.RuntimeConfig, len(cfg.Runtimes.Config)+1)
	maps.Copy(nextConfig, cfg.Runtimes.Config)
	if rc.IsZero() {
		delete(nextConfig, kind)
	} else {
		nextConfig[kind] = rc
	}
	if len(nextConfig) == 0 {
		nextConfig = nil
	}
	cfg.Runtimes.Config = nextConfig
	if err := cfg.Runtimes.Validate(); err != nil {
		return protocol.UpdateRuntimeConfigResponse{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}

	eff := cfg
	cur := d.config()
	if eff.Backend.URL == "" {
		eff.Backend.URL = cur.Backend.URL
	}
	if eff.Machine.Name == "" {
		eff.Machine.Name = cur.Machine.Name
	}
	eff.Machine.StateDir = localconfig.ExpandHome(eff.Machine.StateDir)
	if eff.Machine.StateDir == "" {
		eff.Machine.StateDir = cur.Machine.StateDir
	}
	if eff.Machine.StateDir == "" {
		eff.Machine.StateDir = d.paths.State()
	}

	ds, err := buildRuntimes(eff)
	if err != nil {
		return protocol.UpdateRuntimeConfigResponse{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	if err := d.paths.Save(cfg); err != nil {
		return protocol.UpdateRuntimeConfigResponse{}, err
	}
	d.mu.Lock()
	d.cfg = eff
	d.runtimes = ds
	d.mu.Unlock()

	hello := d.hello(ctx)
	if d.conn != nil {
		if err := d.conn.RefreshRuntimes(hello.Runtimes); err != nil {
			d.log.Warn("report updated runtimes", "err", err)
		}
	}
	saved := protocol.RuntimeConfig{Binary: rc.Binary}
	if len(rc.Env) > 0 {
		saved.Env = maps.Clone(rc.Env)
	}
	return protocol.UpdateRuntimeConfigResponse{
		Runtime:  protocol.Kind(kind),
		Config:   saved,
		Runtimes: hello.Runtimes,
	}, nil
}

func (d *Daemon) hello(ctx context.Context) protocol.MachineInfo {
	runtimes := d.currentRuntimes()
	fp := fingerprintsOf(runtimes)
	d.fpMu.Lock()
	d.fp = fp
	d.fpMu.Unlock()
	cfg := d.config()
	h := protocol.MachineInfo{MachineID: d.creds.MachineID, MachineName: cfg.Machine.Name, DaemonVersion: Version}
	h.Home, _ = os.UserHomeDir()
	h.DataDir, _ = filepath.Abs(d.paths.Dir)
	h.Runtimes = make([]protocol.RuntimeProbe, len(runtimes))
	var wg sync.WaitGroup
	for i, drv := range runtimes {
		wg.Add(1)
		go func(i int, drv agent.Runtime) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, probeTimeout)
			p, err := drv.Probe(pctx)
			cancel()
			dp := protocol.RuntimeProbe{
				Kind: drv.Kind(), Version: p.Version, OK: p.OK && err == nil,
				Problem: p.Problem, Caps: p.Caps, Commands: p.Commands, Models: p.Models,
			}
			if err != nil {
				dp.OK, dp.Problem = false, err.Error()
			}
			if !dp.OK {
				d.log.Info("runtime CLI not available", "runtime", drv.Kind(), "problem", dp.Problem)
			}
			h.Runtimes[i] = dp
		}(i, drv)
	}
	wg.Wait()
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
		d.log.Info("runtime CLIs changed: probing again")
		if err := d.conn.Refresh(ctx); err != nil {
			d.log.Warn("report runtimes", "err", err)
		}
	}
}

type fingerprinter interface {
	Fingerprint() string
}

func (d *Daemon) fingerprints() string {
	return fingerprintsOf(d.currentRuntimes())
}

func fingerprintsOf(runtimes []agent.Runtime) string {
	var b strings.Builder
	for _, drv := range runtimes {
		if f, ok := drv.(fingerprinter); ok {
			b.WriteString(f.Fingerprint())
			b.WriteByte('\n')
		}
	}
	return b.String()
}
