package lsp

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const defaultIdleTimeout = 15 * time.Minute

// Config holds the resolved language server registry and idle policy.
type Config struct {
	IdleTimeout time.Duration
	Servers     map[string]ServerConfig

	extIndex map[string]string
}

// ServerConfig defines one language server entry in the registry.
type ServerConfig struct {
	Language              string
	Candidates            [][]string
	Extensions            []string
	RootMarkers           []string
	InitializationOptions any
	Settings              any
	Env                   map[string]string
	Disabled              bool
}

type fileConfig struct {
	IdleTimeout string                      `json:"idle_timeout,omitempty"`
	Servers     map[string]fileServerConfig `json:"servers,omitempty"`
}

type fileServerConfig struct {
	Command               []string          `json:"command,omitempty"`
	Extensions            []string          `json:"extensions,omitempty"`
	RootMarkers           []string          `json:"root_markers,omitempty"`
	InitializationOptions any               `json:"initialization_options,omitempty"`
	Settings              any               `json:"settings,omitempty"`
	Env                   map[string]string `json:"env,omitempty"`
	Disabled              *bool             `json:"disabled,omitempty"`
}

// DefaultConfig returns the built-in Neovim lspconfig-style server registry.
func DefaultConfig() Config {
	cfg := Config{
		IdleTimeout: defaultIdleTimeout,
		Servers: map[string]ServerConfig{
			"go": {
				Language:    "go",
				Candidates:  [][]string{{"gopls"}},
				Extensions:  []string{".go"},
				RootMarkers: []string{"go.work", "go.mod", ".git"},
			},
			"typescript": {
				Language: "typescript",
				Candidates: [][]string{
					{"vtsls", "--stdio"},
					{"typescript-language-server", "--stdio"},
				},
				Extensions:  []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"},
				RootMarkers: []string{"tsconfig.json", "jsconfig.json", "package.json", ".git"},
			},
			"python": {
				Language: "python",
				Candidates: [][]string{
					{"basedpyright-langserver", "--stdio"},
					{"pyright-langserver", "--stdio"},
					{"pylsp"},
				},
				Extensions:  []string{".py", ".pyi"},
				RootMarkers: []string{"pyproject.toml", "pyrightconfig.json", "setup.py", "requirements.txt", ".git"},
			},
			"rust": {
				Language:    "rust",
				Candidates:  [][]string{{"rust-analyzer"}},
				Extensions:  []string{".rs"},
				RootMarkers: []string{"Cargo.toml", ".git"},
			},
			"c_cpp": {
				Language:    "c_cpp",
				Candidates:  [][]string{{"clangd"}},
				Extensions:  []string{".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx"},
				RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", "Makefile", ".git"},
			},
		},
	}
	cfg.rebuildIndex(nil)
	return cfg
}

// LoadConfig loads optional JSON overrides from path and merges them with defaults.
// A missing file returns defaults. A malformed file logs a warning and returns defaults.
func LoadConfig(path string, log *slog.Logger) Config {
	return loadConfig(path, defaultIdleTimeout, log)
}

func loadConfig(path string, fallbackIdle time.Duration, log *slog.Logger) Config {
	if log == nil {
		log = slog.Default()
	}
	cfg := DefaultConfig()
	if fallbackIdle > 0 {
		cfg.IdleTimeout = fallbackIdle
	}
	if strings.TrimSpace(path) == "" {
		return cfg
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn("cannot read lsp config; using defaults", "path", path, "err", err)
		}
		return cfg
	}

	var fc fileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		log.Warn("invalid lsp config json; using defaults", "path", path, "err", err)
		return cfg
	}

	if s := strings.TrimSpace(fc.IdleTimeout); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 {
			log.Warn("invalid lsp idle_timeout; using default", "path", path, "value", fc.IdleTimeout)
		} else {
			cfg.IdleTimeout = d
		}
	}

	userDefined := make(map[string]bool, len(fc.Servers))
	for rawLang, override := range fc.Servers {
		lang := strings.TrimSpace(rawLang)
		if lang == "" {
			continue
		}
		userDefined[lang] = true
		entry, exists := cfg.Servers[lang]
		if !exists {
			entry = ServerConfig{Language: lang}
		} else {
			entry = cloneServerConfig(entry)
		}

		if len(override.Command) > 0 && strings.TrimSpace(override.Command[0]) != "" {
			entry.Candidates = [][]string{slices.Clone(override.Command)}
		}
		if len(override.Extensions) > 0 {
			entry.Extensions = normalizeExtensions(override.Extensions)
		}
		if len(override.RootMarkers) > 0 {
			entry.RootMarkers = cleanStrings(override.RootMarkers)
		}
		if override.InitializationOptions != nil {
			entry.InitializationOptions = override.InitializationOptions
		}
		if override.Settings != nil {
			entry.Settings = override.Settings
		}
		if len(override.Env) > 0 {
			if entry.Env == nil {
				entry.Env = make(map[string]string, len(override.Env))
			}
			maps.Copy(entry.Env, override.Env)
		}
		if override.Disabled != nil {
			entry.Disabled = *override.Disabled
		}
		cfg.Servers[lang] = entry
	}

	cfg.rebuildIndex(userDefined)
	return cfg
}

// ServerForPath returns the enabled server config matching the file extension.
func (c Config) ServerForPath(path string) (ServerConfig, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return ServerConfig{}, false
	}
	lang, ok := c.extIndex[ext]
	if !ok {
		return ServerConfig{}, false
	}
	srv, ok := c.Servers[lang]
	if !ok || srv.Disabled {
		return ServerConfig{}, false
	}
	return srv, true
}

// ResolveCommand finds the first installed server binary in Candidates.
func (s ServerConfig) ResolveCommand(lookPath func(string) (string, error)) (binPath string, args []string, serverName string, ok bool) {
	if s.Disabled {
		return "", nil, "", false
	}
	if lookPath == nil {
		lookPath = defaultLookPath
	}
	for _, candidate := range s.Candidates {
		if len(candidate) == 0 || strings.TrimSpace(candidate[0]) == "" {
			continue
		}
		found, err := lookPath(candidate[0])
		if err != nil {
			continue
		}
		return found, slices.Clone(candidate[1:]), filepath.Base(candidate[0]), true
	}
	return "", nil, "", false
}

// defaultLookPath resolves a binary via PATH and common user/system tool directories.
func defaultLookPath(name string) (string, error) {
	found, err := exec.LookPath(name)
	if err == nil {
		return found, nil
	}
	if strings.ContainsRune(name, filepath.Separator) || strings.ContainsRune(name, '/') {
		return "", err
	}
	for _, dir := range commonToolDirs() {
		candidate := filepath.Join(dir, name)
		if isExecutableFile(candidate) {
			return candidate, nil
		}
	}
	return "", err
}

// commonToolDirs returns standard user and system toolchain directories in priority order.
func commonToolDirs() []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if !seen[clean] {
			seen[clean] = true
			dirs = append(dirs, clean)
		}
	}

	if gopath := os.Getenv("GOPATH"); gopath != "" {
		for _, entry := range filepath.SplitList(gopath) {
			if strings.TrimSpace(entry) != "" {
				add(filepath.Join(entry, "bin"))
			}
		}
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		add(filepath.Join(home, "go", "bin"))
	}
	add("/usr/local/go/bin")
	if home != "" {
		add(filepath.Join(home, ".cargo", "bin"))
		add(filepath.Join(home, ".local", "bin"))
	}
	add("/opt/homebrew/bin")
	add("/usr/local/bin")
	return dirs
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func isExistingDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// LanguageIDForPath returns the LSP textDocument.languageId for a file path.
func LanguageIDForPath(serverLang, path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".ts", ".mts", ".cts":
		return "typescript"
	case ".tsx":
		return "typescriptreact"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".jsx":
		return "javascriptreact"
	case ".py", ".pyi":
		return "python"
	case ".rs":
		return "rust"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx":
		return "cpp"
	default:
		return serverLang
	}
}

func (c *Config) rebuildIndex(userDefined map[string]bool) {
	c.extIndex = make(map[string]string)

	// Index untouched built-in servers first so user overrides take priority.
	langs := make([]string, 0, len(c.Servers))
	for lang := range c.Servers {
		langs = append(langs, lang)
	}
	slices.Sort(langs)

	for _, lang := range langs {
		if userDefined[lang] {
			continue
		}
		srv := c.Servers[lang]
		if srv.Disabled {
			continue
		}
		for _, ext := range normalizeExtensions(srv.Extensions) {
			c.extIndex[ext] = lang
		}
	}
	for _, lang := range langs {
		if !userDefined[lang] {
			continue
		}
		srv := c.Servers[lang]
		if srv.Disabled {
			continue
		}
		for _, ext := range normalizeExtensions(srv.Extensions) {
			c.extIndex[ext] = lang
		}
	}
}

func cloneServerConfig(s ServerConfig) ServerConfig {
	out := s
	if len(s.Candidates) > 0 {
		out.Candidates = make([][]string, len(s.Candidates))
		for i, c := range s.Candidates {
			out.Candidates[i] = slices.Clone(c)
		}
	}
	out.Extensions = slices.Clone(s.Extensions)
	out.RootMarkers = slices.Clone(s.RootMarkers)
	if s.Env != nil {
		out.Env = maps.Clone(s.Env)
	}
	return out
}

func normalizeExtensions(exts []string) []string {
	out := make([]string, 0, len(exts))
	seen := make(map[string]bool, len(exts))
	for _, raw := range exts {
		ext := strings.ToLower(strings.TrimSpace(raw))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if !seen[ext] {
			seen[ext] = true
			out = append(out, ext)
		}
	}
	return out
}

func cleanStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
