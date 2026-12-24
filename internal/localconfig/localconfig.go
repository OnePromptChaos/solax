package localconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/internal/netproxy"
)

const EnvHome = "SOLAX_HOME"

const (
	configFile      = "config.toml"
	credentialsFile = "credentials.toml"
)

func Home() (string, error) {
	if h := os.Getenv(EnvHome); h != "" {
		return h, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".solax"), nil
}

type Paths struct{ Dir string }

func (p Paths) Config() string      { return filepath.Join(p.Dir, configFile) }
func (p Paths) Credentials() string { return filepath.Join(p.Dir, credentialsFile) }
func (p Paths) Socket() string      { return filepath.Join(p.Dir, "daemon.sock") }
func (p Paths) PID() string         { return filepath.Join(p.Dir, "daemon.pid") }
func (p Paths) Log() string         { return filepath.Join(p.Dir, "daemon.log") }
func (p Paths) State() string       { return filepath.Join(p.Dir, "state") }

func (p Paths) Projects() string { return filepath.Join(p.Dir, "projects") }

func (p Paths) ServerDir() string { return filepath.Join(p.Dir, "server") }
func (p Paths) ServerDB() string  { return filepath.Join(p.ServerDir(), "solax.db") }

type Config struct {
	Backend  Backend  `toml:"backend,omitempty" json:"backend"`
	Machine  Machine  `toml:"machine,omitempty" json:"machine"`
	Runtimes Runtimes `toml:"runtimes,omitempty" json:"runtimes"`
	Lang     string   `toml:"lang,omitempty" json:"lang,omitempty"`
}

type Runtimes struct {
	ClaudeCompatible []string                 `toml:"claude_compatible,omitempty" json:"claude_compatible,omitempty"`
	Proxy            string                   `toml:"proxy,omitempty" json:"proxy,omitempty"`
	Config           map[string]RuntimeConfig `toml:"config,omitempty" json:"config,omitempty"`
}

type RuntimeConfig struct {
	Binary string            `toml:"binary,omitempty" json:"binary,omitempty"`
	Proxy  string            `toml:"proxy,omitempty" json:"proxy,omitempty"`
	Env    map[string]string `toml:"env,omitempty" json:"env,omitempty"`
}

var runtimeNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidRuntimeName reports whether name is a valid runtime identifier.
func ValidRuntimeName(name string) bool { return runtimeNameRE.MatchString(name) }

// IsZero reports whether c carries no overrides.
func (c RuntimeConfig) IsZero() bool {
	return strings.TrimSpace(c.Binary) == "" && strings.TrimSpace(c.Proxy) == "" && len(c.Env) == 0
}

// Resolve returns the effective configuration for the named runtime, falling
// back to the default runtimes.proxy when the runtime sets no proxy of its own.
func (r Runtimes) Resolve(kind string) RuntimeConfig {
	rc := r.Config[kind]
	out := RuntimeConfig{
		Binary: strings.TrimSpace(rc.Binary),
		Proxy:  strings.TrimSpace(rc.Proxy),
	}
	if out.Proxy == "" {
		out.Proxy = strings.TrimSpace(r.Proxy)
	}
	if len(rc.Env) > 0 {
		out.Env = maps.Clone(rc.Env)
	}
	return out
}

// Validate checks default and per-runtime proxy and environment settings.
func (r Runtimes) Validate() error {
	if err := netproxy.Validate(r.Proxy); err != nil {
		return fmt.Errorf("runtimes.proxy: %w", err)
	}
	for _, name := range slices.Sorted(maps.Keys(r.Config)) {
		if !ValidRuntimeName(name) {
			return fmt.Errorf("runtimes.config.%s: runtime name must match %s", name, runtimeNameRE)
		}
		rc := r.Config[name]
		if err := netproxy.Validate(rc.Proxy); err != nil {
			return fmt.Errorf("runtimes.config.%s.proxy: %w", name, err)
		}
		for _, k := range slices.Sorted(maps.Keys(rc.Env)) {
			if k == "" || strings.ContainsRune(k, '=') {
				return fmt.Errorf("runtimes.config.%s.env: invalid variable name %q", name, k)
			}
		}
	}
	return nil
}

type Backend struct {
	URL string `toml:"url,omitempty" json:"url,omitempty"`
}

type Machine struct {
	Name     string `toml:"name,omitempty" json:"name,omitempty"`
	StateDir string `toml:"state_dir,omitempty" json:"state_dir,omitempty"`
}

type Credentials struct {
	ClientToken  string `toml:"client_token,omitempty" json:"client_token,omitempty"`
	MachineID    string `toml:"machine_id,omitempty" json:"machine_id,omitempty"`
	MachineToken string `toml:"machine_token,omitempty" json:"machine_token,omitempty"`
}

func (p Paths) Load() (Config, error) {
	var c Config
	return c, readTOML(p.Config(), &c)
}

func (p Paths) LoadEffective() (Config, error) {
	c, err := p.Load()
	if err != nil {
		return Config{}, err
	}
	return c.withDefaults(p), nil
}

func (p Paths) Save(c Config) error { return writeTOML(p.Config(), c, 0o600) }

func (p Paths) LoadCredentials() (Credentials, error) {
	var c Credentials
	return c, readTOML(p.Credentials(), &c)
}

func (p Paths) SaveCredentials(c Credentials) error { return writeTOML(p.Credentials(), c, 0o600) }

func (c Config) withDefaults(p Paths) Config {
	if c.Machine.Name == "" {
		c.Machine.Name, _ = os.Hostname()
	}
	c.Machine.StateDir = ExpandHome(c.Machine.StateDir)
	if c.Machine.StateDir == "" {
		c.Machine.StateDir = p.State()
	}
	return c
}

func ExpandHome(p string) string {
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[2:])
}

func (c Config) Validate() error {
	if c.Backend.URL == "" {
		return errors.New(locale.T(`no backend: run "solax set backend --url URL"`))
	}
	return c.Runtimes.Validate()
}

func readTOML(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := toml.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeTOML(path string, v any, mode fs.FileMode) error {
	b, err := toml.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".solax-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
