package codex

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
)

func prepareProfileHome(stateDir string, baseEnv proc.Env, spec agent.SessionSpec) (map[string]string, string, error) {
	profile := strings.TrimSpace(spec.Option("profile", ""))
	if profile == "" {
		return spec.Env, "", nil
	}
	if strings.ContainsAny(profile, "/\\") || profile == "." || profile == ".." || strings.Contains(profile, "..") {
		return nil, "", fmt.Errorf("codex: invalid profile %q: %w", profile, errs.ErrInvalid)
	}
	baseHome := strings.TrimSpace(baseEnv.Lookup("CODEX_HOME", spec.Env))
	if baseHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, "", fmt.Errorf("codex: resolve home dir: %w", err)
		}
		baseHome = filepath.Join(home, ".codex")
	}
	baseHome, err := filepath.Abs(baseHome)
	if err != nil {
		return nil, "", err
	}
	base, err := readProfileConfig(filepath.Join(baseHome, "config.toml"), true)
	if err != nil {
		return nil, "", err
	}
	overrides, err := readProfileConfig(filepath.Join(baseHome, profile+".config.toml"), false)
	if err != nil {
		return nil, "", err
	}
	mergeProfileConfig(base, overrides)
	config, err := toml.Marshal(base)
	if err != nil {
		return nil, "", fmt.Errorf("codex: encode profile config: %w", err)
	}
	var profileHome, tempDir string
	if stateDir != "" {
		profileHome = filepath.Join(stateDir, "codex-home")
		if err := os.MkdirAll(profileHome, 0o700); err != nil {
			return nil, "", fmt.Errorf("codex: create profile home: %w", err)
		}
	} else {
		var err error
		tempDir, err = os.MkdirTemp("", "solax-codex-*")
		if err != nil {
			return nil, "", fmt.Errorf("codex: create temp profile home: %w", err)
		}
		profileHome = tempDir
	}
	cleanup := func() {
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
	}
	if err := writeProfileConfig(profileHome, config); err != nil {
		cleanup()
		return nil, "", err
	}
	for _, name := range []string{"AGENTS.md", "AGENTS.override.md", "skills", "auth.json", "rules", "plugins", "hooks", "hooks.json"} {
		if err := linkProfileResource(baseHome, profileHome, name); err != nil {
			cleanup()
			return nil, "", fmt.Errorf("codex: link profile resource %s: %w", name, err)
		}
	}
	env := make(map[string]string, len(spec.Env)+1)
	maps.Copy(env, spec.Env)
	env["CODEX_HOME"] = profileHome
	return env, tempDir, nil
}

func readProfileConfig(path string, optional bool) (map[string]any, error) {
	out := make(map[string]any)
	data, err := os.ReadFile(path)
	if optional && errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("codex: read config %s: %w", path, err)
	}
	if err := toml.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("codex: parse config %s: %w", path, err)
	}
	return out, nil
}

func mergeProfileConfig(base, overrides map[string]any) {
	for key, value := range overrides {
		parent, parentOK := base[key].(map[string]any)
		child, childOK := value.(map[string]any)
		if parentOK && childOK {
			mergeProfileConfig(parent, child)
		} else {
			base[key] = value
		}
	}
}

func writeProfileConfig(dir string, config []byte) error {
	f, err := os.CreateTemp(dir, "config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(config)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "config.toml"))
}

func linkProfileResource(base, home, name string) error {
	src, dst := filepath.Join(base, name), filepath.Join(home, name)
	if _, err := os.Lstat(src); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Symlink(src, dst)
}
