package lsp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	clientStartTimeout  = 30 * time.Second
	maxReapInterval     = time.Minute
	minReapInterval     = 10 * time.Millisecond
	maxPreviewFileBytes = 2 << 20
	maxPreviewRunes     = 200
)

// Options configures a Manager instance.
type Options struct {
	ConfigPath      string
	IdleTimeout     time.Duration
	DiagWaitTimeout time.Duration
	Log             *slog.Logger
	LookPath        func(string) (string, error)
	Now             func() time.Time
}

type poolKey struct {
	root     string
	language string
}

type poolEntry struct {
	client   *client
	lastUsed time.Time
	inFlight int
}

type pendingClient struct {
	done chan struct{}
	err  error
}

// Manager pools language server child processes by workspace root and language.
type Manager struct {
	cfg             Config
	diagWaitTimeout time.Duration
	log             *slog.Logger
	lookPath        func(string) (string, error)
	now             func() time.Time

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	closed   bool
	clients  map[poolKey]*poolEntry
	starting map[poolKey]*pendingClient

	reapDone chan struct{}
}

// NewManager creates a language server manager with lazy process pooling.
func NewManager(opts Options) *Manager {
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = defaultLookPath
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	diagWait := opts.DiagWaitTimeout
	if diagWait <= 0 {
		diagWait = defaultDiagWaitTimeout
	}

	cfg := loadConfig(opts.ConfigPath, opts.IdleTimeout, log)
	ctx, cancel := context.WithCancel(context.Background())

	m := &Manager{
		cfg:             cfg,
		diagWaitTimeout: diagWait,
		log:             log,
		lookPath:        lookPath,
		now:             nowFn,
		ctx:             ctx,
		cancel:          cancel,
		clients:         make(map[poolKey]*poolEntry),
		starting:        make(map[poolKey]*pendingClient),
		reapDone:        make(chan struct{}),
	}
	go m.reapLoop()
	return m
}

// Definition finds target definitions for a symbol at the requested position.
func (m *Manager) Definition(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	if err := validatePositionRequest(req); err != nil {
		return protocol.LSPLocationsResult{}, err
	}
	var out protocol.LSPLocationsResult
	err := m.withResolvedClient(ctx, req.Path,
		func(lang string) { out = protocol.LSPLocationsResult{Available: false, Language: lang} },
		func(c *client, lang, server string) error {
			locs, err := c.Definition(ctx, req.Path, req.Line, req.Character)
			if err != nil {
				return err
			}
			populateLocationPreviews(locs)
			out = protocol.LSPLocationsResult{
				Available: true,
				Language:  lang,
				Server:    server,
				Locations: locs,
			}
			return nil
		},
	)
	return out, err
}

// References finds all references to a symbol at the requested position.
func (m *Manager) References(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	if err := validatePositionRequest(req); err != nil {
		return protocol.LSPLocationsResult{}, err
	}
	var out protocol.LSPLocationsResult
	err := m.withResolvedClient(ctx, req.Path,
		func(lang string) { out = protocol.LSPLocationsResult{Available: false, Language: lang} },
		func(c *client, lang, server string) error {
			locs, err := c.References(ctx, req.Path, req.Line, req.Character, req.IncludeDeclaration)
			if err != nil {
				return err
			}
			populateLocationPreviews(locs)
			out = protocol.LSPLocationsResult{
				Available: true,
				Language:  lang,
				Server:    server,
				Locations: locs,
			}
			return nil
		},
	)
	return out, err
}

// Implementation finds implementations of a symbol at the requested position.
func (m *Manager) Implementation(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	if err := validatePositionRequest(req); err != nil {
		return protocol.LSPLocationsResult{}, err
	}
	var out protocol.LSPLocationsResult
	err := m.withResolvedClient(ctx, req.Path,
		func(lang string) { out = protocol.LSPLocationsResult{Available: false, Language: lang} },
		func(c *client, lang, server string) error {
			locs, err := c.Implementation(ctx, req.Path, req.Line, req.Character)
			if err != nil {
				return err
			}
			populateLocationPreviews(locs)
			out = protocol.LSPLocationsResult{
				Available: true,
				Language:  lang,
				Server:    server,
				Locations: locs,
			}
			return nil
		},
	)
	return out, err
}

// Hover returns hover documentation for a symbol at the requested position.
func (m *Manager) Hover(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	if err := validatePositionRequest(req); err != nil {
		return protocol.LSPHoverResult{}, err
	}
	var out protocol.LSPHoverResult
	err := m.withResolvedClient(ctx, req.Path,
		func(lang string) { out = protocol.LSPHoverResult{Available: false, Language: lang} },
		func(c *client, lang, server string) error {
			md, rng, err := c.Hover(ctx, req.Path, req.Line, req.Character)
			if err != nil {
				return err
			}
			out = protocol.LSPHoverResult{
				Available: true,
				Language:  lang,
				Server:    server,
				Markdown:  md,
				Range:     rng,
			}
			return nil
		},
	)
	return out, err
}

// DocumentSymbols returns the outline symbol tree for a document.
func (m *Manager) DocumentSymbols(ctx context.Context, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	if err := validateDocumentRequest(req); err != nil {
		return protocol.LSPSymbolsResult{}, err
	}
	var out protocol.LSPSymbolsResult
	err := m.withResolvedClient(ctx, req.Path,
		func(lang string) { out = protocol.LSPSymbolsResult{Available: false, Language: lang} },
		func(c *client, lang, server string) error {
			syms, err := c.DocumentSymbols(ctx, req.Path)
			if err != nil {
				return err
			}
			out = protocol.LSPSymbolsResult{
				Available: true,
				Language:  lang,
				Server:    server,
				Symbols:   syms,
			}
			return nil
		},
	)
	return out, err
}

// Diagnostics returns cached or pulled diagnostics for a document.
func (m *Manager) Diagnostics(ctx context.Context, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	if err := validateDocumentRequest(req); err != nil {
		return protocol.LSPDiagnosticsResult{}, err
	}
	var out protocol.LSPDiagnosticsResult
	err := m.withResolvedClient(ctx, req.Path,
		func(lang string) { out = protocol.LSPDiagnosticsResult{Available: false, Language: lang} },
		func(c *client, lang, server string) error {
			diags, err := c.Diagnostics(ctx, req.Path)
			if err != nil {
				return err
			}
			out = protocol.LSPDiagnosticsResult{
				Available:   true,
				Language:    lang,
				Server:      server,
				Diagnostics: diags,
			}
			return nil
		},
	)
	return out, err
}

// ActiveCount returns the number of pooled language server processes.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.clients)
}

// Close shuts down all running language server processes and stops idle reaping.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-m.reapDone
		return nil
	}
	m.closed = true
	entries := make([]*poolEntry, 0, len(m.clients))
	for key, entry := range m.clients {
		entries = append(entries, entry)
		delete(m.clients, key)
	}
	pending := make([]*pendingClient, 0, len(m.starting))
	for _, p := range m.starting {
		pending = append(pending, p)
	}
	m.mu.Unlock()

	m.cancel()
	<-m.reapDone

	for _, p := range pending {
		<-p.done
	}

	var wg sync.WaitGroup
	var errMu sync.Mutex
	var errsOut []error
	for _, entry := range entries {
		wg.Add(1)
		go func(c *client) {
			defer wg.Done()
			if err := c.Close(); err != nil {
				errMu.Lock()
				errsOut = append(errsOut, err)
				errMu.Unlock()
			}
		}(entry.client)
	}
	wg.Wait()
	return errors.Join(errsOut...)
}

func (m *Manager) withResolvedClient(
	ctx context.Context,
	path string,
	onUnavailable func(language string),
	run func(c *client, language, server string) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	srvCfg, ok := m.cfg.ServerForPath(path)
	if !ok {
		onUnavailable("")
		return nil
	}
	binPath, args, serverName, ok := srvCfg.ResolveCommand(m.lookPath)
	if !ok {
		onUnavailable(srvCfg.Language)
		return nil
	}

	root := findWorkspaceRoot(path, srvCfg.RootMarkers)
	key := poolKey{root: root, language: srvCfg.Language}
	spec := clientSpec{
		workspaceRoot:   root,
		language:        srvCfg.Language,
		serverName:      serverName,
		binPath:         binPath,
		args:            args,
		cfg:             srvCfg,
		diagWaitTimeout: m.diagWaitTimeout,
		log:             m.log,
	}

	for attempt := 0; attempt < 2; attempt++ {
		entry, err := m.acquire(ctx, key, spec)
		if err != nil {
			return err
		}
		err = run(entry.client, srvCfg.Language, serverName)
		m.release(key, entry)
		if err == nil {
			return nil
		}
		if attempt == 0 && ctx.Err() == nil && errors.Is(err, ErrClientClosed) && !m.isClosed() {
			m.log.Warn("language server exited; restarting", "language", srvCfg.Language, "server", serverName, "root", root)
			m.evictEntry(key, entry)
			continue
		}
		return err
	}
	return ErrClientClosed
}

func (m *Manager) acquire(ctx context.Context, key poolKey, spec clientSpec) (*poolEntry, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, ErrClientClosed
		}
		if entry, ok := m.clients[key]; ok {
			if entry.client.Alive() {
				entry.inFlight++
				entry.lastUsed = m.now()
				m.mu.Unlock()
				return entry, nil
			}
			delete(m.clients, key)
			dead := entry.client
			m.mu.Unlock()
			go func() { _ = dead.Close() }()
			continue
		}

		if wait, ok := m.starting[key]; ok {
			m.mu.Unlock()
			select {
			case <-wait.done:
				if wait.err != nil {
					return nil, wait.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		wait := &pendingClient{done: make(chan struct{})}
		m.starting[key] = wait
		m.mu.Unlock()

		go m.startPooledClient(key, spec, wait)

		select {
		case <-wait.done:
			if wait.err != nil {
				return nil, wait.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (m *Manager) startPooledClient(key poolKey, spec clientSpec, wait *pendingClient) {
	startCtx, cancel := context.WithTimeout(m.ctx, clientStartTimeout)
	c, err := startClient(startCtx, spec)
	cancel()

	var closeAfter *client
	m.mu.Lock()
	delete(m.starting, key)
	switch {
	case err != nil:
		wait.err = err
	case m.closed:
		wait.err = ErrClientClosed
		closeAfter = c
	default:
		m.clients[key] = &poolEntry{
			client:   c,
			lastUsed: m.now(),
		}
		m.log.Info("language server started", "language", key.language, "server", spec.serverName, "root", key.root)
	}
	m.mu.Unlock()

	if closeAfter != nil {
		_ = closeAfter.Close()
	}
	close(wait.done)
}

func (m *Manager) release(key poolKey, entry *poolEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.inFlight > 0 {
		entry.inFlight--
	}
	entry.lastUsed = m.now()
	if !entry.client.Alive() && m.clients[key] == entry {
		delete(m.clients, key)
		dead := entry.client
		go func() { _ = dead.Close() }()
	}
}

func (m *Manager) evictEntry(key poolKey, entry *poolEntry) {
	m.mu.Lock()
	removed := false
	if m.clients[key] == entry {
		delete(m.clients, key)
		removed = true
	}
	m.mu.Unlock()
	if removed || !entry.client.Alive() {
		_ = entry.client.Close()
	}
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *Manager) reapLoop() {
	defer close(m.reapDone)

	interval := m.cfg.IdleTimeout / 2
	if interval > maxReapInterval {
		interval = maxReapInterval
	}
	if interval < minReapInterval {
		interval = minReapInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.evictIdle()
		}
	}
}

func (m *Manager) evictIdle() {
	now := m.now()
	var victims []*client

	m.mu.Lock()
	for key, entry := range m.clients {
		if !entry.client.Alive() {
			delete(m.clients, key)
			victims = append(victims, entry.client)
			continue
		}
		if entry.inFlight == 0 && now.Sub(entry.lastUsed) >= m.cfg.IdleTimeout {
			delete(m.clients, key)
			victims = append(victims, entry.client)
			m.log.Info("evicting idle language server", "language", key.language, "root", key.root)
		}
	}
	m.mu.Unlock()

	for _, c := range victims {
		_ = c.Close()
	}
}

func validatePositionRequest(req protocol.LSPPositionRequest) error {
	if err := validatePath(req.Path); err != nil {
		return err
	}
	if req.Line < 0 || req.Character < 0 {
		return errs.ErrInvalid
	}
	return nil
}

func validateDocumentRequest(req protocol.LSPDocumentRequest) error {
	return validatePath(req.Path)
}

func validatePath(path string) error {
	if path == "" || !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return errs.ErrInvalid
	}
	return nil
}

// findWorkspaceRoot locates the nearest parent directory matching the ordered root markers.
// It falls back to the file's parent directory when no marker exists.
func findWorkspaceRoot(filePath string, markers []string) string {
	startDir := filepath.Clean(filepath.Dir(filePath))
	for _, marker := range markers {
		dir := startDir
		for {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return startDir
}

// pathToURI converts an absolute OS file path to a file:// URI.
func pathToURI(path string) string {
	slash := filepath.ToSlash(filepath.Clean(path))
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

// uriToPath converts a file:// URI to an OS file path.
func uriToPath(rawURI string) (string, bool) {
	u, err := url.Parse(rawURI)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	p := u.Path
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		p = "//" + u.Host + p
	}
	if len(p) >= 3 && p[0] == '/' && isASCIIAlpha(p[1]) && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", false
	}
	return filepath.Clean(filepath.FromSlash(p)), true
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// populateLocationPreviews fills each location's Preview with the trimmed line at Range.Start.Line.
func populateLocationPreviews(locs []protocol.LSPLocation) {
	if len(locs) == 0 {
		return
	}

	needed := make(map[string]map[int]struct{})
	maxLine := make(map[string]int)
	for _, loc := range locs {
		if loc.Path == "" || loc.Range.Start.Line < 0 {
			continue
		}
		lines, ok := needed[loc.Path]
		if !ok {
			lines = make(map[int]struct{})
			needed[loc.Path] = lines
		}
		line := loc.Range.Start.Line
		lines[line] = struct{}{}
		if line > maxLine[loc.Path] {
			maxLine[loc.Path] = line
		}
	}

	previews := make(map[string]map[int]string, len(needed))
	for path, lines := range needed {
		previews[path] = readPreviewLines(path, lines, maxLine[path])
	}

	for i := range locs {
		if fileLines, ok := previews[locs[i].Path]; ok {
			locs[i].Preview = fileLines[locs[i].Range.Start.Line]
		}
	}
}

func readPreviewLines(path string, targetLines map[int]struct{}, maxLine int) map[int]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	out := make(map[int]string, len(targetLines))
	scanner := bufio.NewScanner(io.LimitReader(f, maxPreviewFileBytes))
	scanner.Buffer(make([]byte, 4096), 256<<10)

	for lineNum := 0; scanner.Scan(); lineNum++ {
		if _, want := targetLines[lineNum]; want {
			out[lineNum] = trimPreviewLine(scanner.Text())
		}
		if lineNum >= maxLine {
			break
		}
	}
	return out
}

func trimPreviewLine(line string) string {
	trimmed := strings.TrimSpace(line)
	runes := []rune(trimmed)
	if len(runes) > maxPreviewRunes {
		return string(runes[:maxPreviewRunes]) + "…"
	}
	return trimmed
}
