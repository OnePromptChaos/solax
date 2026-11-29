package localconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/austiecodes/solax/internal/locale"
)

const EnvHome = "SOLAX_HOME"

const (
	configFile      = "config.yaml"
	credentialsFile = "credentials.yaml"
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

func (p Paths) Super() string { return filepath.Join(p.Dir, "super") }

func (p Paths) ServerDir() string { return filepath.Join(p.Dir, "server") }
func (p Paths) ServerDB() string  { return filepath.Join(p.ServerDir(), "solax.db") }

type Config struct {
	Backend  Backend  `yaml:"backend,omitempty" json:"backend"`
	Machine  Machine  `yaml:"machine,omitempty" json:"machine"`
	Runtimes Runtimes `yaml:"runtimes,omitempty" json:"runtimes"`
	Lang     string   `yaml:"lang,omitempty" json:"lang,omitempty"`
}

type Runtimes struct {
	ClaudeCompatible []string `yaml:"claude_compatible,omitempty" json:"claude_compatible,omitempty"`
}

type Backend struct {
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
}

type Machine struct {
	Name        string `yaml:"name,omitempty" json:"name,omitempty"`
	MaxSessions int    `yaml:"max_sessions,omitempty" json:"max_sessions,omitempty"`
	StateDir    string `yaml:"state_dir,omitempty" json:"state_dir,omitempty"`
}

type Credentials struct {
	ClientToken  string `yaml:"client_token,omitempty" json:"client_token,omitempty"`
	MachineID    string `yaml:"machine_id,omitempty" json:"machine_id,omitempty"`
	MachineToken string `yaml:"machine_token,omitempty" json:"machine_token,omitempty"`
}

func (p Paths) Load() (Config, error) {
	var c Config
	return c, readYAML(p.Config(), &c)
}

func (p Paths) LoadEffective() (Config, error) {
	c, err := p.Load()
	if err != nil {
		return Config{}, err
	}
	return c.withDefaults(p), nil
}

func (p Paths) Save(c Config) error { return writeYAML(p.Config(), c, 0o644) }

func (p Paths) LoadCredentials() (Credentials, error) {
	var c Credentials
	return c, readYAML(p.Credentials(), &c)
}

func (p Paths) SaveCredentials(c Credentials) error { return writeYAML(p.Credentials(), c, 0o600) }

func (c Config) withDefaults(p Paths) Config {
	if c.Machine.Name == "" {
		c.Machine.Name, _ = os.Hostname()
	}
	if c.Machine.MaxSessions <= 0 {
		c.Machine.MaxSessions = 4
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
	return nil
}

func readYAML(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeYAML(path string, v any, mode fs.FileMode) error {
	b, err := yaml.Marshal(v)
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
