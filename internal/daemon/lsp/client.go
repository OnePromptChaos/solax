package lsp

import (
	"bufio"
	"bytes"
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
	"strconv"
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
	cfg             ServerConfig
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

// client manages one running language server child process.
type client struct {
	spec    clientSpec
	cmd     *exec.Cmd
	tr      *transport
	stderrR *os.File

	exited     chan struct{}
	stderrDone chan struct{}
	stderrOnce sync.Once
	exitMu     sync.Mutex
	exitErr    error
	stderrMu   sync.Mutex
	stderr     []string

	supportsPullDiagnostics bool

	docMu sync.Mutex
	docs  map[string]*docState

	diagMu      sync.Mutex
	diags       map[string]*diagCacheEntry
	diagWaiters map[string][]chan struct{}

	closeOnce sync.Once
	closeErr  error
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

	// Close child pipe ends in parent so EOF reaches readers when the child exits.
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

// Alive reports whether the language server process and transport are active.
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

// Done closes when the transport closes.
func (c *client) Done() <-chan struct{} {
	return c.tr.Done()
}

// Close shuts down the language server cleanly and forces exit if needed.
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
	return c.closeErr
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
					"didSave":             true,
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

func (c *client) Definition(ctx context.Context, path string, line, character int) ([]protocol.LSPLocation, error) {
	uri, _, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	err = c.tr.Call(ctx, "textDocument/definition", lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: uri},
		Position:     lspPosition{Line: line, Character: character},
	}, &raw)
	if err != nil {
		if isMethodNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseLocations(raw)
}

func (c *client) Implementation(ctx context.Context, path string, line, character int) ([]protocol.LSPLocation, error) {
	uri, _, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	err = c.tr.Call(ctx, "textDocument/implementation", lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: uri},
		Position:     lspPosition{Line: line, Character: character},
	}, &raw)
	if err != nil {
		if isMethodNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseLocations(raw)
}

func (c *client) References(ctx context.Context, path string, line, character int, includeDeclaration bool) ([]protocol.LSPLocation, error) {
	uri, _, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	err = c.tr.Call(ctx, "textDocument/references", lspReferenceParams{
		TextDocument: lspTextDocumentIdentifier{URI: uri},
		Position:     lspPosition{Line: line, Character: character},
		Context:      lspReferenceContext{IncludeDeclaration: includeDeclaration},
	}, &raw)
	if err != nil {
		if isMethodNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseLocations(raw)
}

func (c *client) Hover(ctx context.Context, path string, line, character int) (string, *protocol.LSPRange, error) {
	uri, _, err := c.syncDocument(ctx, path)
	if err != nil {
		return "", nil, err
	}
	var raw json.RawMessage
	err = c.tr.Call(ctx, "textDocument/hover", lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: uri},
		Position:     lspPosition{Line: line, Character: character},
	}, &raw)
	if err != nil {
		if isMethodNotFound(err) {
			return "", nil, nil
		}
		return "", nil, err
	}
	return parseHover(raw)
}

func (c *client) DocumentSymbols(ctx context.Context, path string) ([]protocol.LSPDocumentSymbol, error) {
	uri, _, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	err = c.tr.Call(ctx, "textDocument/documentSymbol", lspDocumentSymbolParams{
		TextDocument: lspTextDocumentIdentifier{URI: uri},
	}, &raw)
	if err != nil {
		if isMethodNotFound(err) {
			return nil, nil
		}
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
		// Accept servers that return items without setting kind.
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
				LanguageID: LanguageIDForPath(c.spec.language, path),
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
	err := c.cmd.Wait()
	c.exitMu.Lock()
	c.exitErr = err
	c.exitMu.Unlock()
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

// ensureChildPATH appends the server binary directory and existing common tool directories to PATH.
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

func hasCapability(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("false")) {
		return false
	}
	return true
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

// --- LSP wire types and response parsers ---

type lspInitializeResult struct {
	Capabilities struct {
		DiagnosticProvider json.RawMessage `json:"diagnosticProvider"`
	} `json:"capabilities"`
}

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

func (r lspRange) toProtocol() protocol.LSPRange {
	return protocol.LSPRange{
		Start: protocol.LSPPosition{Line: r.Start.Line, Character: r.Start.Character},
		End:   protocol.LSPPosition{Line: r.End.Line, Character: r.End.Character},
	}
}

type lspTextDocumentIdentifier struct {
	URI string `json:"uri"`
}

type lspVersionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
}

type lspTextDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Version    int    `json:"version"`
	Text       string `json:"text"`
}

type lspDidOpenParams struct {
	TextDocument lspTextDocumentItem `json:"textDocument"`
}

type lspTextDocumentContentChangeEvent struct {
	Text string `json:"text"`
}

type lspDidChangeParams struct {
	TextDocument   lspVersionedTextDocumentIdentifier  `json:"textDocument"`
	ContentChanges []lspTextDocumentContentChangeEvent `json:"contentChanges"`
}

type lspTextDocumentPositionParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
}

type lspReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type lspReferenceParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
	Context      lspReferenceContext       `json:"context"`
}

type lspDocumentSymbolParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
}

type lspLocationOrLink struct {
	URI                  string    `json:"uri"`
	Range                *lspRange `json:"range"`
	TargetURI            string    `json:"targetUri"`
	TargetRange          *lspRange `json:"targetRange"`
	TargetSelectionRange *lspRange `json:"targetSelectionRange"`
}

func parseLocations(raw json.RawMessage) ([]protocol.LSPLocation, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	var items []lspLocationOrLink
	switch trimmed[0] {
	case '{':
		var single lspLocationOrLink
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, fmt.Errorf("decode location: %w", err)
		}
		items = []lspLocationOrLink{single}
	case '[':
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("decode locations: %w", err)
		}
	default:
		return nil, nil
	}

	out := make([]protocol.LSPLocation, 0, len(items))
	for _, item := range items {
		var rawURI string
		var rng *lspRange
		if item.TargetURI != "" {
			rawURI = item.TargetURI
			if item.TargetSelectionRange != nil {
				rng = item.TargetSelectionRange
			} else {
				rng = item.TargetRange
			}
		} else {
			rawURI = item.URI
			rng = item.Range
		}
		if rawURI == "" || rng == nil {
			continue
		}
		path, ok := uriToPath(rawURI)
		if !ok {
			continue
		}
		out = append(out, protocol.LSPLocation{
			Path:  path,
			Range: rng.toProtocol(),
		})
	}
	return out, nil
}

type lspHoverResponse struct {
	Contents json.RawMessage `json:"contents"`
	Range    *lspRange       `json:"range,omitempty"`
}

func parseHover(raw json.RawMessage) (string, *protocol.LSPRange, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil, nil
	}
	var resp lspHoverResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return "", nil, fmt.Errorf("decode hover: %w", err)
	}
	md := parseHoverContents(resp.Contents)
	var rng *protocol.LSPRange
	if resp.Range != nil {
		r := resp.Range.toProtocol()
		rng = &r
	}
	return md, rng, nil
}

func parseHoverContents(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return strings.TrimSpace(s)
		}
	case '{':
		return parseHoverObject(trimmed)
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return ""
		}
		parts := make([]string, 0, len(items))
		for _, item := range items {
			if part := parseHoverContents(item); part != "" {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}

func parseHoverObject(raw []byte) string {
	var obj struct {
		Kind     string `json:"kind"`
		Language string `json:"language"`
		Value    string `json:"value"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	value := strings.TrimSpace(obj.Value)
	if value == "" {
		return ""
	}
	if obj.Kind != "" {
		return value
	}
	if obj.Language != "" {
		return fmt.Sprintf("```%s\n%s\n```", obj.Language, value)
	}
	return value
}

type lspSymbolEntry struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           int              `json:"kind"`
	Range          *lspRange        `json:"range,omitempty"`
	SelectionRange *lspRange        `json:"selectionRange,omitempty"`
	Children       []lspSymbolEntry `json:"children,omitempty"`

	// SymbolInformation fields.
	ContainerName string `json:"containerName,omitempty"`
	Location      *struct {
		URI   string   `json:"uri"`
		Range lspRange `json:"range"`
	} `json:"location,omitempty"`
}

func parseDocumentSymbols(raw json.RawMessage) ([]protocol.LSPDocumentSymbol, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var entries []lspSymbolEntry
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return nil, fmt.Errorf("decode document symbols: %w", err)
	}
	return convertSymbolEntries(entries), nil
}

func convertSymbolEntries(entries []lspSymbolEntry) []protocol.LSPDocumentSymbol {
	if len(entries) == 0 {
		return nil
	}
	out := make([]protocol.LSPDocumentSymbol, 0, len(entries))
	for _, entry := range entries {
		var rng, sel protocol.LSPRange
		detail := entry.Detail
		switch {
		case entry.Range != nil:
			rng = entry.Range.toProtocol()
			if entry.SelectionRange != nil {
				sel = entry.SelectionRange.toProtocol()
			} else {
				sel = rng
			}
		case entry.Location != nil:
			rng = entry.Location.Range.toProtocol()
			sel = rng
			if detail == "" {
				detail = entry.ContainerName
			}
		default:
			continue
		}
		sym := protocol.LSPDocumentSymbol{
			Name:           entry.Name,
			Detail:         detail,
			Kind:           entry.Kind,
			Range:          rng,
			SelectionRange: sel,
			Children:       convertSymbolEntries(entry.Children),
		}
		out = append(out, sym)
	}
	return out
}

type lspPublishDiagnosticsParams struct {
	URI         string          `json:"uri"`
	Version     *int            `json:"version,omitempty"`
	Diagnostics []lspDiagnostic `json:"diagnostics"`
}

type lspDocumentDiagnosticReport struct {
	Kind     string          `json:"kind"`
	ResultID string          `json:"resultId,omitempty"`
	Items    []lspDiagnostic `json:"items,omitempty"`
}

type lspDiagnostic struct {
	Range    lspRange        `json:"range"`
	Severity int             `json:"severity"`
	Code     json.RawMessage `json:"code,omitempty"`
	Source   string          `json:"source,omitempty"`
	Message  string          `json:"message"`
}

func convertDiagnostics(items []lspDiagnostic) []protocol.LSPDiagnostic {
	if len(items) == 0 {
		return nil
	}
	out := make([]protocol.LSPDiagnostic, 0, len(items))
	for _, d := range items {
		out = append(out, protocol.LSPDiagnostic{
			Range:    d.Range.toProtocol(),
			Severity: d.Severity,
			Code:     parseDiagnosticCode(d.Code),
			Source:   d.Source,
			Message:  d.Message,
		})
	}
	return out
}

func parseDiagnosticCode(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
		return ""
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return string(trimmed)
}
