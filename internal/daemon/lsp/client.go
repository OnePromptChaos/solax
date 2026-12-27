package lsp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	maxSyncFileBytes       = 16 << 20
	defaultDiagWaitTimeout = 800 * time.Millisecond
	shutdownRPCWait        = 2 * time.Second
	processExitWait        = 1500 * time.Millisecond
	racyMtimeWindow        = 2 * time.Second
	maxStderrTailLines     = 8
)

type clientSpec struct {
	workspaceRoot   string
	language        string
	serverName      string
	binPath         string
	args            []string
	cfg             serverConfig
	diagWaitTimeout time.Duration
	log             *slog.Logger
}

type docState struct {
	uri     string
	version int
	mtime   int64
	size    int64
	sum     [32]byte
}

type diagCacheEntry struct {
	diagnostics []protocol.LSPDiagnostic
	resultID    string
	seq         uint64
}

type client struct {
	spec    clientSpec
	cmd     *exec.Cmd
	tr      *transport
	stderrR *os.File

	exited     chan struct{}
	stderrDone chan struct{}
	stderrOnce sync.Once
	stderrMu   sync.Mutex
	stderr     []string

	supportsPullDiagnostics bool

	docMu sync.Mutex
	docs  map[string]*docState

	diagMu      sync.Mutex
	diags       map[string]*diagCacheEntry
	diagWaiters map[string][]chan struct{}

	closeOnce sync.Once
}

func startClient(ctx context.Context, spec clientSpec) (*client, error) {
	if spec.log == nil {
		spec.log = slog.Default()
	}
	if spec.diagWaitTimeout <= 0 {
		spec.diagWaitTimeout = defaultDiagWaitTimeout
	}

	cmd := exec.Command(spec.binPath, spec.args...)
	cmd.Dir = spec.workspaceRoot
	cmd.Env = ensureChildPATH(mergeEnv(os.Environ(), spec.cfg.Env), spec.binPath)

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("lsp stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, fmt.Errorf("lsp stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, fmt.Errorf("lsp stderr pipe: %w", err)
	}

	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, fmt.Errorf("start %s: %w", spec.serverName, err)
	}

	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	c := &client{
		spec:        spec,
		cmd:         cmd,
		stderrR:     stderrR,
		exited:      make(chan struct{}),
		stderrDone:  make(chan struct{}),
		docs:        make(map[string]*docState),
		diags:       make(map[string]*diagCacheEntry),
		diagWaiters: make(map[string][]chan struct{}),
	}

	go c.drainStderr(stderrR)
	c.tr = newTransport(stdoutR, stdinW, c.handleNotification, c.handleRequest)
	go c.waitProcess()

	if err := c.initialize(ctx); err != nil {
		_ = c.Close()
		tail := c.stderrTail()
		if tail != "" {
			return nil, fmt.Errorf("initialize %s: %w (stderr: %s)", spec.serverName, err, tail)
		}
		return nil, fmt.Errorf("initialize %s: %w", spec.serverName, err)
	}
	return c, nil
}

func (c *client) Alive() bool {
	select {
	case <-c.tr.Done():
		return false
	case <-c.exited:
		return false
	default:
		return true
	}
}

func (c *client) Close() error {
	c.closeOnce.Do(func() {
		if c.Alive() {
			ctx, cancel := context.WithTimeout(context.Background(), shutdownRPCWait)
			_ = c.tr.Call(ctx, "shutdown", nil, nil)
			cancel()
			_ = c.tr.Notify("exit", nil)
		}

		_ = c.tr.Close()

		timer := time.NewTimer(processExitWait)
		select {
		case <-c.exited:
			timer.Stop()
		case <-timer.C:
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			<-c.exited
		}
		select {
		case <-c.tr.Done():
		case <-time.After(200 * time.Millisecond):
			c.tr.closeReader()
		}
		select {
		case <-c.stderrDone:
		case <-time.After(200 * time.Millisecond):
			c.closeStderrReader()
		}
	})
	return nil
}

func (c *client) initialize(ctx context.Context) error {
	rootURI := pathToURI(c.spec.workspaceRoot)
	params := map[string]any{
		"processId": os.Getpid(),
		"clientInfo": map[string]any{
			"name":    "solax",
			"version": "1",
		},
		"rootUri":  rootURI,
		"rootPath": c.spec.workspaceRoot,
		"workspaceFolders": []map[string]any{
			{
				"uri":  rootURI,
				"name": filepath.Base(c.spec.workspaceRoot),
			},
		},
		"capabilities": map[string]any{
			"general": map[string]any{
				"positionEncodings": []string{"utf-16"},
			},
			"textDocument": map[string]any{
				"synchronization": map[string]any{
					"dynamicRegistration": false,
				},
				"definition": map[string]any{
					"dynamicRegistration": false,
					"linkSupport":         true,
				},
				"implementation": map[string]any{
					"dynamicRegistration": false,
					"linkSupport":         true,
				},
				"references": map[string]any{
					"dynamicRegistration": false,
				},
				"hover": map[string]any{
					"dynamicRegistration": false,
					"contentFormat":       []string{"markdown", "plaintext"},
				},
				"documentSymbol": map[string]any{
					"dynamicRegistration":               false,
					"hierarchicalDocumentSymbolSupport": true,
				},
				"publishDiagnostics": map[string]any{
					"relatedInformation": false,
					"versionSupport":     true,
				},
				"diagnostic": map[string]any{
					"dynamicRegistration": false,
				},
			},
			"workspace": map[string]any{
				"workspaceFolders": true,
				"configuration":    true,
			},
		},
	}
	if c.spec.cfg.InitializationOptions != nil {
		params["initializationOptions"] = c.spec.cfg.InitializationOptions
	}

	var initRes lspInitializeResult
	if err := c.tr.Call(ctx, "initialize", params, &initRes); err != nil {
		return err
	}
	c.supportsPullDiagnostics = hasCapability(initRes.Capabilities.DiagnosticProvider)

	if err := c.tr.Notify("initialized", map[string]any{}); err != nil {
		return err
	}
	if c.spec.cfg.Settings != nil {
		_ = c.tr.Notify("workspace/didChangeConfiguration", map[string]any{
			"settings": c.spec.cfg.Settings,
		})
	}
	return nil
}

func (c *client) queryDocument(ctx context.Context, path, method string, params func(uri string) any) (json.RawMessage, bool, error) {
	uri, _, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, false, err
	}
	var raw json.RawMessage
	if err := c.tr.Call(ctx, method, params(uri), &raw); err != nil {
		if isMethodNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return raw, true, nil
}

func (c *client) Definition(ctx context.Context, path string, line, character int) ([]protocol.LSPLocation, error) {
	raw, ok, err := c.queryDocument(ctx, path, "textDocument/definition", func(uri string) any {
		return lspTextDocumentPositionParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
			Position:     lspPosition{Line: line, Character: character},
		}
	})
	if err != nil || !ok {
		return nil, err
	}
	return parseLocations(raw)
}

func (c *client) Implementation(ctx context.Context, path string, line, character int) ([]protocol.LSPLocation, error) {
	raw, ok, err := c.queryDocument(ctx, path, "textDocument/implementation", func(uri string) any {
		return lspTextDocumentPositionParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
			Position:     lspPosition{Line: line, Character: character},
		}
	})
	if err != nil || !ok {
		return nil, err
	}
	return parseLocations(raw)
}

func (c *client) References(ctx context.Context, path string, line, character int, includeDeclaration bool) ([]protocol.LSPLocation, error) {
	raw, ok, err := c.queryDocument(ctx, path, "textDocument/references", func(uri string) any {
		return lspReferenceParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
			Position:     lspPosition{Line: line, Character: character},
			Context:      lspReferenceContext{IncludeDeclaration: includeDeclaration},
		}
	})
	if err != nil || !ok {
		return nil, err
	}
	return parseLocations(raw)
}

func (c *client) Hover(ctx context.Context, path string, line, character int) (string, *protocol.LSPRange, error) {
	raw, ok, err := c.queryDocument(ctx, path, "textDocument/hover", func(uri string) any {
		return lspTextDocumentPositionParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
			Position:     lspPosition{Line: line, Character: character},
		}
	})
	if err != nil || !ok {
		return "", nil, err
	}
	return parseHover(raw)
}

func (c *client) DocumentSymbols(ctx context.Context, path string) ([]protocol.LSPDocumentSymbol, error) {
	raw, ok, err := c.queryDocument(ctx, path, "textDocument/documentSymbol", func(uri string) any {
		return lspDocumentSymbolParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
		}
	})
	if err != nil || !ok {
		return nil, err
	}
	return parseDocumentSymbols(raw)
}

func (c *client) Diagnostics(ctx context.Context, path string) ([]protocol.LSPDiagnostic, error) {
	key := canonicalDiagKey(pathToURI(path))
	prevSeq := c.diagSeq(key)

	uri, changed, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}

	if c.supportsPullDiagnostics {
		diags, ok, err := c.pullDiagnostics(ctx, uri, key, changed)
		if err == nil && ok {
			return diags, nil
		}
		if err != nil && (errors.Is(err, ErrClientClosed) || ctx.Err() != nil) {
			return nil, err
		}
	}

	if changed || prevSeq == 0 {
		c.waitForDiagnostics(ctx, key, prevSeq, c.spec.diagWaitTimeout)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.Alive() {
		return nil, ErrClientClosed
	}
	return c.cachedDiagnostics(key), nil
}

func (c *client) pullDiagnostics(ctx context.Context, uri, key string, changed bool) ([]protocol.LSPDiagnostic, bool, error) {
	params := map[string]any{
		"textDocument": lspTextDocumentIdentifier{URI: uri},
	}
	if !changed {
		if prevID := c.cachedDiagResultID(key); prevID != "" {
			params["previousResultId"] = prevID
		}
	}

	var report lspDocumentDiagnosticReport
	if err := c.tr.Call(ctx, "textDocument/diagnostic", params, &report); err != nil {
		return nil, false, err
	}
	switch report.Kind {
	case "unchanged":
		return c.cachedDiagnostics(key), true, nil
	case "full":
		diags := convertDiagnostics(report.Items)
		c.storeDiagnostics(key, diags, report.ResultID)
		return slices.Clone(diags), true, nil
	default:
		if report.Items != nil {
			diags := convertDiagnostics(report.Items)
			c.storeDiagnostics(key, diags, report.ResultID)
			return slices.Clone(diags), true, nil
		}
		return nil, false, nil
	}
}

func (c *client) syncDocument(ctx context.Context, path string) (uri string, changed bool, err error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, errs.ErrNotFound
		}
		return "", false, err
	}
	if info.IsDir() {
		return "", false, errs.ErrInvalid
	}
	if info.Size() > maxSyncFileBytes {
		return "", false, fmt.Errorf("%w: file exceeds lsp sync limit", errs.ErrInvalid)
	}

	uri = pathToURI(path)
	mtime := info.ModTime().UnixNano()
	size := info.Size()

	c.docMu.Lock()
	defer c.docMu.Unlock()

	doc, open := c.docs[uri]
	if open && doc.mtime == mtime && doc.size == size && time.Since(info.ModTime()) > racyMtimeWindow {
		return uri, false, nil
	}

	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, errs.ErrNotFound
		}
		return "", false, err
	}
	sum := sha256.Sum256(content)

	if !open {
		params := lspDidOpenParams{
			TextDocument: lspTextDocumentItem{
				URI:        uri,
				LanguageID: languageIDForPath(c.spec.language, path),
				Version:    1,
				Text:       string(content),
			},
		}
		if err := c.tr.Notify("textDocument/didOpen", params); err != nil {
			return "", false, err
		}
		c.docs[uri] = &docState{
			uri:     uri,
			version: 1,
			mtime:   mtime,
			size:    int64(len(content)),
			sum:     sum,
		}
		return uri, true, nil
	}

	if doc.sum == sum {
		doc.mtime = mtime
		doc.size = int64(len(content))
		return uri, false, nil
	}

	nextVersion := doc.version + 1
	params := lspDidChangeParams{
		TextDocument: lspVersionedTextDocumentIdentifier{
			URI:     uri,
			Version: nextVersion,
		},
		ContentChanges: []lspTextDocumentContentChangeEvent{
			{Text: string(content)},
		},
	}
	if err := c.tr.Notify("textDocument/didChange", params); err != nil {
		return "", false, err
	}
	doc.version = nextVersion
	doc.mtime = mtime
	doc.size = int64(len(content))
	doc.sum = sum
	return uri, true, nil
}

func (c *client) handleNotification(method string, params json.RawMessage) {
	switch method {
	case "textDocument/publishDiagnostics":
		var n lspPublishDiagnosticsParams
		if err := json.Unmarshal(params, &n); err != nil || n.URI == "" {
			return
		}
		key := canonicalDiagKey(n.URI)
		c.storeDiagnostics(key, convertDiagnostics(n.Diagnostics), "")
	case "window/logMessage":
		var n struct {
			Type    int    `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(params, &n); err == nil && n.Message != "" {
			c.spec.log.Debug("lsp server message", "server", c.spec.serverName, "type", n.Type, "message", n.Message)
		}
	}
}

func (c *client) handleRequest(_ context.Context, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "workspace/configuration":
		var req struct {
			Items []struct {
				ScopeURI string `json:"scopeUri"`
				Section  string `json:"section"`
			} `json:"items"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return []any{}, nil
		}
		out := make([]any, len(req.Items))
		for i, item := range req.Items {
			out[i] = lookupSettingSection(c.spec.cfg.Settings, item.Section)
		}
		return out, nil
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create", "window/showMessageRequest":
		return nil, nil
	case "workspace/applyEdit":
		return map[string]any{
			"applied":       false,
			"failureReason": "solax lsp client is read-only",
		}, nil
	default:
		c.spec.log.Debug("unhandled lsp server request", "server", c.spec.serverName, "method", method)
		return nil, nil
	}
}

func (c *client) storeDiagnostics(key string, diags []protocol.LSPDiagnostic, resultID string) {
	c.diagMu.Lock()
	entry, ok := c.diags[key]
	if !ok {
		entry = &diagCacheEntry{}
		c.diags[key] = entry
	}
	entry.diagnostics = diags
	if resultID != "" {
		entry.resultID = resultID
	}
	entry.seq++
	waiters := c.diagWaiters[key]
	delete(c.diagWaiters, key)
	c.diagMu.Unlock()

	for _, ch := range waiters {
		close(ch)
	}
}

func (c *client) diagSeq(key string) uint64 {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	if entry, ok := c.diags[key]; ok {
		return entry.seq
	}
	return 0
}

func (c *client) cachedDiagnostics(key string) []protocol.LSPDiagnostic {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	entry, ok := c.diags[key]
	if !ok || len(entry.diagnostics) == 0 {
		return nil
	}
	return slices.Clone(entry.diagnostics)
}

func (c *client) cachedDiagResultID(key string) string {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	if entry, ok := c.diags[key]; ok {
		return entry.resultID
	}
	return ""
}

func (c *client) waitForDiagnostics(ctx context.Context, key string, prevSeq uint64, timeout time.Duration) {
	c.diagMu.Lock()
	if entry, ok := c.diags[key]; ok && entry.seq > prevSeq {
		c.diagMu.Unlock()
		return
	}
	ch := make(chan struct{})
	c.diagWaiters[key] = append(c.diagWaiters[key], ch)
	c.diagMu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ch:
	case <-timer.C:
		c.removeDiagWaiter(key, ch)
	case <-c.tr.Done():
		c.removeDiagWaiter(key, ch)
	case <-ctx.Done():
		c.removeDiagWaiter(key, ch)
	}
}

func (c *client) removeDiagWaiter(key string, target chan struct{}) {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	waiters := c.diagWaiters[key]
	for i, ch := range waiters {
		if ch == target {
			c.diagWaiters[key] = append(waiters[:i], waiters[i+1:]...)
			break
		}
	}
	if len(c.diagWaiters[key]) == 0 {
		delete(c.diagWaiters, key)
	}
}

func (c *client) waitProcess() {
	_ = c.cmd.Wait()
	close(c.exited)
}

func (c *client) closeStderrReader() {
	c.stderrOnce.Do(func() {
		if c.stderrR != nil {
			_ = c.stderrR.Close()
		}
	})
}

func (c *client) drainStderr(r io.Reader) {
	defer close(c.stderrDone)
	defer c.closeStderrReader()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		c.spec.log.Debug("lsp stderr", "server", c.spec.serverName, "line", line)
		c.stderrMu.Lock()
		c.stderr = append(c.stderr, line)
		if len(c.stderr) > maxStderrTailLines {
			c.stderr = c.stderr[len(c.stderr)-maxStderrTailLines:]
		}
		c.stderrMu.Unlock()
	}
}

func (c *client) stderrTail() string {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	return strings.Join(c.stderr, " | ")
}

func mergeEnv(base []string, overrides map[string]string) []string {
	env := slices.Clone(base)
	for k, v := range overrides {
		prefix := k + "="
		replaced := false
		for i, existing := range env {
			if strings.HasPrefix(existing, prefix) {
				env[i] = prefix + v
				replaced = true
				break
			}
		}
		if !replaced {
			env = append(env, prefix+v)
		}
	}
	return env
}

func ensureChildPATH(env []string, binPath string) []string {
	pathIdx := -1
	var currentPath string
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			pathIdx = i
			currentPath = strings.TrimPrefix(kv, "PATH=")
			break
		}
	}

	var entries []string
	seen := make(map[string]bool)
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if !seen[clean] {
			seen[clean] = true
			entries = append(entries, clean)
		}
	}

	for _, existing := range filepath.SplitList(currentPath) {
		add(existing)
	}
	if binPath != "" {
		if dir := filepath.Dir(binPath); dir != "" && dir != "." && isExistingDir(dir) {
			add(dir)
		}
	}
	for _, dir := range commonToolDirs() {
		if isExistingDir(dir) {
			add(dir)
		}
	}

	joined := "PATH=" + strings.Join(entries, string(filepath.ListSeparator))
	out := slices.Clone(env)
	if pathIdx >= 0 {
		out[pathIdx] = joined
	} else {
		out = append(out, joined)
	}
	return out
}

func lookupSettingSection(settings any, section string) any {
	if settings == nil {
		return nil
	}
	section = strings.TrimSpace(section)
	if section == "" {
		return settings
	}
	cur := settings
	for part := range strings.SplitSeq(section, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		next, ok := m[part]
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

func canonicalDiagKey(rawURI string) string {
	p, ok := uriToPath(rawURI)
	if !ok {
		return rawURI
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(p)
}
