package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

// TestHelperFakeLSPServer acts as a fake stdio LSP server when invoked by tests.
func TestHelperFakeLSPServer(t *testing.T) {
	if os.Getenv("SOLAX_FAKE_LSP") != "1" {
		return
	}
	if msg := os.Getenv("SOLAX_FAKE_LSP_FAIL_STARTUP"); msg != "" {
		_, _ = fmt.Fprintln(os.Stderr, msg)
		os.Exit(1)
	}
	runFakeLSPServer(os.Stdin, os.Stdout)
	os.Exit(0)
}

func runFakeLSPServer(in io.Reader, out io.Writer) {
	reader := bufio.NewReader(in)
	var writeMu sync.Mutex
	sendRaw := func(v any) {
		body, err := json.Marshal(v)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = fmt.Fprintf(out, "Content-Length: %d\r\n\r\n", len(body))
		_, _ = out.Write(body)
	}

	pullMode := os.Getenv("SOLAX_FAKE_LSP_PULL") == "1"
	crashMarker := os.Getenv("SOLAX_FAKE_LSP_CRASH_MARKER")
	exitMarker := os.Getenv("SOLAX_FAKE_LSP_EXIT_MARKER")
	startCountFile := os.Getenv("SOLAX_FAKE_LSP_START_LOG")
	if startCountFile != "" {
		f, err := os.OpenFile(startCountFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d\n", os.Getpid())
			_ = f.Close()
		}
	}

	type fakeDoc struct {
		text        string
		langID      string
		version     int
		openCount   int
		changeCount int
	}

	var mu sync.Mutex
	docs := make(map[string]*fakeDoc)
	serverReplies := make(map[string]json.RawMessage)
	serverReplyCh := make(map[string]chan json.RawMessage)
	nextServerReq := 1000

	sendServerRequest := func(id json.RawMessage, method string, params any) chan json.RawMessage {
		key := string(bytes.TrimSpace(id))
		ch := make(chan json.RawMessage, 1)
		mu.Lock()
		serverReplyCh[key] = ch
		mu.Unlock()
		sendRaw(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		return ch
	}

	publishDiags := func(uri, text string) {
		var diags []map[string]any
		if strings.Contains(text, "BROKEN") {
			diags = append(diags, map[string]any{
				"range": map[string]any{
					"start": map[string]int{"line": 0, "character": 0},
					"end":   map[string]int{"line": 0, "character": 6},
				},
				"severity": 1,
				"code":     2304,
				"source":   "fake-lsp",
				"message":  "broken symbol",
			})
		} else {
			diags = append(diags, map[string]any{
				"range": map[string]any{
					"start": map[string]int{"line": 0, "character": 0},
					"end":   map[string]int{"line": 0, "character": 4},
				},
				"severity": 2,
				"code":     "W001",
				"source":   "fake-lsp",
				"message":  "minor warning",
			})
		}
		sendRaw(map[string]any{
			"jsonrpc": "2.0",
			"method":  "textDocument/publishDiagnostics",
			"params": map[string]any{
				"uri":         uri,
				"diagnostics": diags,
			},
		})
	}

	var configSummary string
	var initOptsSummary string
	var registerOK bool
	var progressOK bool
	var applyEditOK bool
	pullCount := 0

	for {
		body, err := readFramedMessage(reader)
		if err != nil {
			return
		}
		var msg rpcEnvelope
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}

		// Handle client replies to server-initiated requests.
		if msg.Method == "" && len(msg.ID) > 0 {
			key := string(bytes.TrimSpace(msg.ID))
			mu.Lock()
			serverReplies[key] = bytes.Clone(msg.Result)
			ch := serverReplyCh[key]
			delete(serverReplyCh, key)
			mu.Unlock()
			if ch != nil {
				ch <- bytes.Clone(msg.Result)
			}
			continue
		}

		switch msg.Method {
		case "initialize":
			var initParams struct {
				InitializationOptions json.RawMessage `json:"initializationOptions"`
			}
			_ = json.Unmarshal(msg.Params, &initParams)
			mu.Lock()
			initOptsSummary = string(bytes.TrimSpace(initParams.InitializationOptions))
			mu.Unlock()
			caps := map[string]any{
				"textDocumentSync":       1,
				"definitionProvider":     true,
				"referencesProvider":     true,
				"implementationProvider": true,
				"hoverProvider":          true,
				"documentSymbolProvider": true,
			}
			if pullMode {
				caps["diagnosticProvider"] = map[string]any{
					"interFileDependencies": false,
					"workspaceDiagnostics":  false,
				}
			}
			sendRaw(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"capabilities": caps},
			})

		case "initialized":
			// Issue server->client requests with both string and integer IDs.
			cfgCh := sendServerRequest(json.RawMessage(`"cfg-1"`), "workspace/configuration", map[string]any{
				"items": []map[string]any{
					{"section": "fake.mode"},
					{"section": "missing"},
				},
			})
			nextServerReq++
			regCh := sendServerRequest(json.RawMessage(fmt.Sprintf("%d", nextServerReq)), "client/registerCapability", map[string]any{
				"registrations": []any{},
			})
			nextServerReq++
			progCh := sendServerRequest(json.RawMessage(fmt.Sprintf("%d", nextServerReq)), "window/workDoneProgress/create", map[string]any{
				"token": "tok-1",
			})
			nextServerReq++
			editCh := sendServerRequest(json.RawMessage(fmt.Sprintf("%d", nextServerReq)), "workspace/applyEdit", map[string]any{
				"edit": map[string]any{},
			})
			go func() {
				cfgRaw := <-cfgCh
				regRaw := <-regCh
				progRaw := <-progCh
				editRaw := <-editCh
				mu.Lock()
				configSummary = string(bytes.TrimSpace(cfgRaw))
				registerOK = bytes.Equal(bytes.TrimSpace(regRaw), []byte("null"))
				progressOK = bytes.Equal(bytes.TrimSpace(progRaw), []byte("null"))
				applyEditOK = strings.Contains(string(editRaw), `"applied":false`)
				mu.Unlock()
			}()

		case "textDocument/didOpen":
			var p lspDidOpenParams
			if json.Unmarshal(msg.Params, &p) == nil {
				mu.Lock()
				d, ok := docs[p.TextDocument.URI]
				if !ok {
					d = &fakeDoc{}
					docs[p.TextDocument.URI] = d
				}
				d.text = p.TextDocument.Text
				d.langID = p.TextDocument.LanguageID
				d.version = p.TextDocument.Version
				d.openCount++
				mu.Unlock()
				if !pullMode {
					publishDiags(p.TextDocument.URI, p.TextDocument.Text)
				}
			}

		case "textDocument/didChange":
			var p lspDidChangeParams
			if json.Unmarshal(msg.Params, &p) == nil {
				mu.Lock()
				d := docs[p.TextDocument.URI]
				if d == nil {
					d = &fakeDoc{}
					docs[p.TextDocument.URI] = d
				}
				if len(p.ContentChanges) > 0 {
					d.text = p.ContentChanges[len(p.ContentChanges)-1].Text
				}
				d.version = p.TextDocument.Version
				d.changeCount++
				text := d.text
				mu.Unlock()
				if !pullMode {
					publishDiags(p.TextDocument.URI, text)
				}
			}

		case "textDocument/definition":
			if crashMarker != "" {
				if _, err := os.Stat(crashMarker); errors.Is(err, os.ErrNotExist) {
					_ = os.WriteFile(crashMarker, []byte("crashed"), 0o644)
					os.Exit(2)
				}
			}
			var p lspTextDocumentPositionParams
			_ = json.Unmarshal(msg.Params, &p)
			var result any
			switch p.Position.Line {
			case 0:
				// Single Location object.
				result = map[string]any{
					"uri": p.TextDocument.URI,
					"range": map[string]any{
						"start": map[string]int{"line": 0, "character": 0},
						"end":   map[string]int{"line": 0, "character": 4},
					},
				}
			case 1:
				// Array of Location.
				result = []map[string]any{
					{
						"uri": p.TextDocument.URI,
						"range": map[string]any{
							"start": map[string]int{"line": 1, "character": 2},
							"end":   map[string]int{"line": 1, "character": 8},
						},
					},
				}
			case 2:
				// Array of LocationLink; client should pick targetSelectionRange.
				result = []map[string]any{
					{
						"targetUri": p.TextDocument.URI,
						"targetRange": map[string]any{
							"start": map[string]int{"line": 0, "character": 0},
							"end":   map[string]int{"line": 5, "character": 0},
						},
						"targetSelectionRange": map[string]any{
							"start": map[string]int{"line": 2, "character": 5},
							"end":   map[string]int{"line": 2, "character": 11},
						},
					},
				}
			default:
				result = nil
			}
			sendRaw(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})

		case "textDocument/references":
			var p lspReferenceParams
			_ = json.Unmarshal(msg.Params, &p)
			locs := []map[string]any{
				{
					"uri": p.TextDocument.URI,
					"range": map[string]any{
						"start": map[string]int{"line": 1, "character": 0},
						"end":   map[string]int{"line": 1, "character": 5},
					},
				},
			}
			if p.Context.IncludeDeclaration {
				locs = append([]map[string]any{
					{
						"uri": p.TextDocument.URI,
						"range": map[string]any{
							"start": map[string]int{"line": 0, "character": 0},
							"end":   map[string]int{"line": 0, "character": 5},
						},
					},
				}, locs...)
			}
			sendRaw(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": locs})

		case "textDocument/implementation":
			var p lspTextDocumentPositionParams
			_ = json.Unmarshal(msg.Params, &p)
			sendRaw(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": []map[string]any{
					{
						"targetUri": p.TextDocument.URI,
						"targetRange": map[string]any{
							"start": map[string]int{"line": 3, "character": 0},
							"end":   map[string]int{"line": 3, "character": 10},
						},
					},
				},
			})

		case "textDocument/hover":
			var p lspTextDocumentPositionParams
			_ = json.Unmarshal(msg.Params, &p)
			idCopy := json.RawMessage(bytes.Clone(msg.ID))
			go func() {
				var result any
				switch p.Position.Line {
				case 0:
					result = map[string]any{
						"contents": map[string]any{"kind": "markdown", "value": "**MarkupContent** hover"},
						"range": map[string]any{
							"start": map[string]int{"line": 0, "character": 0},
							"end":   map[string]int{"line": 0, "character": 5},
						},
					}
				case 1:
					result = map[string]any{
						"contents": map[string]any{"language": "go", "value": "func Add(a, b int) int"},
					}
				case 2:
					result = map[string]any{
						"contents": []any{
							map[string]any{"language": "go", "value": "type Box struct{}"},
							"Box doc text",
						},
					}
				case 3:
					result = map[string]any{"contents": "plain hover string"}
				case 4:
					result = nil
				case 5:
					mu.Lock()
					d := docs[p.TextDocument.URI]
					mu.Unlock()
					if d != nil {
						result = map[string]any{
							"contents": fmt.Sprintf("open=%d change=%d ver=%d lang=%s", d.openCount, d.changeCount, d.version, d.langID),
						}
					}
				case 6:
					// Delay slightly based on character to force out-of-order replies.
					time.Sleep(time.Duration(30-p.Position.Character*5) * time.Millisecond)
					result = map[string]any{
						"contents": fmt.Sprintf("char=%d", p.Position.Character),
					}
				case 7:
					// Wait briefly for server->client request goroutine to finish.
					deadline := time.Now().Add(time.Second)
					for time.Now().Before(deadline) {
						mu.Lock()
						ready := configSummary != ""
						mu.Unlock()
						if ready {
							break
						}
						time.Sleep(5 * time.Millisecond)
					}
					mu.Lock()
					summary := fmt.Sprintf("cfg=%s init=%s reg=%v prog=%v edit=%v", configSummary, initOptsSummary, registerOK, progressOK, applyEditOK)
					mu.Unlock()
					result = map[string]any{"contents": summary}
				case 8:
					result = map[string]any{"contents": os.Getenv("PATH")}
				}
				sendRaw(map[string]any{"jsonrpc": "2.0", "id": idCopy, "result": result})
			}()

		case "textDocument/documentSymbol":
			var p lspDocumentSymbolParams
			_ = json.Unmarshal(msg.Params, &p)
			if strings.Contains(p.TextDocument.URI, "flat") {
				sendRaw(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": []map[string]any{
						{
							"name":          "Run",
							"kind":          6,
							"containerName": "Worker",
							"location": map[string]any{
								"uri": p.TextDocument.URI,
								"range": map[string]any{
									"start": map[string]int{"line": 2, "character": 0},
									"end":   map[string]int{"line": 4, "character": 1},
								},
							},
						},
					},
				})
			} else {
				sendRaw(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": []map[string]any{
						{
							"name":   "Service",
							"detail": "struct",
							"kind":   23,
							"range": map[string]any{
								"start": map[string]int{"line": 0, "character": 0},
								"end":   map[string]int{"line": 5, "character": 1},
							},
							"selectionRange": map[string]any{
								"start": map[string]int{"line": 0, "character": 5},
								"end":   map[string]int{"line": 0, "character": 12},
							},
							"children": []map[string]any{
								{
									"name": "Start",
									"kind": 6,
									"range": map[string]any{
										"start": map[string]int{"line": 2, "character": 0},
										"end":   map[string]int{"line": 4, "character": 1},
									},
									"selectionRange": map[string]any{
										"start": map[string]int{"line": 2, "character": 15},
										"end":   map[string]int{"line": 2, "character": 20},
									},
								},
							},
						},
					},
				})
			}

		case "textDocument/diagnostic":
			var p struct {
				PreviousResultID string `json:"previousResultId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			pullCount++
			if p.PreviousResultID == "res-1" {
				sendRaw(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"kind":     "unchanged",
						"resultId": "res-1",
					},
				})
			} else {
				sendRaw(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"kind":     "full",
						"resultId": "res-1",
						"items": []map[string]any{
							{
								"range": map[string]any{
									"start": map[string]int{"line": 0, "character": 1},
									"end":   map[string]int{"line": 0, "character": 7},
								},
								"severity": 1,
								"code":     "PULL01",
								"source":   "fake-pull",
								"message":  fmt.Sprintf("pull diagnostic #%d", pullCount),
							},
						},
					},
				})
			}

		case "shutdown":
			sendRaw(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})

		case "exit":
			if exitMarker != "" {
				_ = os.WriteFile(exitMarker, []byte("clean-exit"), 0o644)
			}
			return
		}
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func writeFakeServerConfig(t *testing.T, dir string, idleTimeout string, extraEnv map[string]string, settings any) string {
	t.Helper()
	env := map[string]string{"SOLAX_FAKE_LSP": "1"}
	for k, v := range extraEnv {
		env[k] = v
	}
	cfg := map[string]any{
		"servers": map[string]any{
			"fake": map[string]any{
				"command":                []string{os.Args[0], "-test.run=^TestHelperFakeLSPServer$"},
				"extensions":             []string{".fake", ".ts"},
				"root_markers":           []string{"fake.root", ".git"},
				"initialization_options": map[string]any{"feature": "enabled"},
				"settings":               settings,
				"env":                    env,
			},
		},
	}
	if idleTimeout != "" {
		cfg["idle_timeout"] = idleTimeout
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "lsp.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfigDefaultsAndOverrides(t *testing.T) {
	dir := t.TempDir()

	// Missing config file uses built-in defaults without error.
	cfg := LoadConfig(filepath.Join(dir, "missing.json"), testLogger())
	if cfg.IdleTimeout != 15*time.Minute {
		t.Fatalf("IdleTimeout = %v, want 15m", cfg.IdleTimeout)
	}
	for _, tc := range []struct {
		file string
		lang string
	}{
		{"a.go", "go"},
		{"a.ts", "typescript"},
		{"a.tsx", "typescript"},
		{"a.jsx", "typescript"},
		{"a.py", "python"},
		{"a.pyi", "python"},
		{"a.rs", "rust"},
		{"a.c", "c_cpp"},
		{"a.hpp", "c_cpp"},
	} {
		srv, ok := cfg.ServerForPath(tc.file)
		if !ok || srv.Language != tc.lang {
			t.Errorf("ServerForPath(%q) = (%q, %v), want (%q, true)", tc.file, srv.Language, ok, tc.lang)
		}
	}

	// Verify candidate fallback resolution order for TypeScript and Python.
	tsSrv, _ := cfg.ServerForPath("app.ts")
	bin, args, name, ok := tsSrv.ResolveCommand(func(cmd string) (string, error) {
		if cmd == "typescript-language-server" {
			return "/usr/local/bin/typescript-language-server", nil
		}
		return "", exec.ErrNotFound
	})
	if !ok || bin != "/usr/local/bin/typescript-language-server" || name != "typescript-language-server" || len(args) != 1 || args[0] != "--stdio" {
		t.Fatalf("ts fallback resolve = (%q, %v, %q, %v)", bin, args, name, ok)
	}

	pySrv, _ := cfg.ServerForPath("app.py")
	_, _, name, ok = pySrv.ResolveCommand(func(cmd string) (string, error) {
		if cmd == "pylsp" {
			return "/usr/bin/pylsp", nil
		}
		return "", exec.ErrNotFound
	})
	if !ok || name != "pylsp" {
		t.Fatalf("python fallback resolve = (%q, %v), want pylsp", name, ok)
	}

	// Malformed JSON falls back to built-in defaults.
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgBad := LoadConfig(badPath, testLogger())
	if _, ok := cfgBad.ServerForPath("main.go"); !ok {
		t.Fatal("malformed config did not fall back to defaults")
	}

	// Valid overrides: custom idle timeout, override built-in, disable built-in, add custom language.
	overridePath := filepath.Join(dir, "lsp.json")
	overrideJSON := `{
		"idle_timeout": "5m",
		"servers": {
			"go": {
				"command": ["/custom/gopls", "serve"],
				"settings": {"gopls": {"staticcheck": true}},
				"env": {"GOPROXY": "off"}
			},
			"rust": {
				"disabled": true
			},
			"zig": {
				"command": ["zls"],
				"extensions": ["zig", ".zon"],
				"root_markers": ["build.zig"]
			}
		}
	}`
	if err := os.WriteFile(overridePath, []byte(overrideJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgOver := LoadConfig(overridePath, testLogger())
	if cfgOver.IdleTimeout != 5*time.Minute {
		t.Fatalf("IdleTimeout = %v, want 5m", cfgOver.IdleTimeout)
	}
	goSrv, ok := cfgOver.ServerForPath("a.go")
	if !ok || len(goSrv.Candidates) != 1 || goSrv.Candidates[0][0] != "/custom/gopls" || goSrv.Env["GOPROXY"] != "off" {
		t.Fatalf("overridden go server = %+v, ok=%v", goSrv, ok)
	}
	if _, ok := cfgOver.ServerForPath("lib.rs"); ok {
		t.Fatal("disabled rust server should not match .rs")
	}
	zigSrv, ok := cfgOver.ServerForPath("main.zig")
	if !ok || zigSrv.Language != "zig" || len(zigSrv.RootMarkers) != 1 || zigSrv.RootMarkers[0] != "build.zig" {
		t.Fatalf("custom zig server = %+v, ok=%v", zigSrv, ok)
	}
	if _, ok := cfgOver.ServerForPath("build.zon"); !ok {
		t.Fatal("custom zig server should match .zon")
	}
}

func TestFindWorkspaceRootAndURI(t *testing.T) {
	root := t.TempDir()
	// Create .git at top, go.mod in nested module, and nested source file.
	subMod := filepath.Join(root, "apps", "svc")
	srcDir := filepath.Join(subMod, "internal", "pkg")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subMod, "go.mod"), []byte("module svc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(srcDir, "a.go")

	// go.mod has priority over .git.
	got := findWorkspaceRoot(srcFile, []string{"go.work", "go.mod", ".git"})
	if got != subMod {
		t.Fatalf("root = %q, want %q", got, subMod)
	}

	// Adding go.work at top makes go.work take priority over nested go.mod.
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = findWorkspaceRoot(srcFile, []string{"go.work", "go.mod", ".git"})
	if got != root {
		t.Fatalf("root with go.work = %q, want %q", got, root)
	}

	// Fallback to file directory when no marker exists.
	got = findWorkspaceRoot(srcFile, []string{"nonexistent.marker"})
	if got != srcDir {
		t.Fatalf("fallback root = %q, want %q", got, srcDir)
	}

	// URI round-trip with spaces, special chars, and unicode.
	specialPath := "/tmp/my workspace/file#1 100% 中文.go"
	uri := pathToURI(specialPath)
	if !strings.HasPrefix(uri, "file:///") || strings.Contains(uri, " ") || strings.Contains(uri, "#") {
		t.Fatalf("unexpected encoded URI: %q", uri)
	}
	roundTrip, ok := uriToPath(uri)
	if !ok || roundTrip != filepath.Clean(specialPath) {
		t.Fatalf("uriToPath(%q) = (%q, %v), want %q", uri, roundTrip, ok, specialPath)
	}

	// Windows file URI handling.
	winPath, ok := uriToPath("file:///C:/Users/dev/main.go")
	if !ok || winPath != filepath.Clean(filepath.FromSlash("C:/Users/dev/main.go")) {
		t.Fatalf("windows uriToPath = (%q, %v)", winPath, ok)
	}
}

func TestTransportFramingErrors(t *testing.T) {
	// Valid frame with extra headers and case-insensitive Content-Length.
	raw := "\r\ncontent-type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length: 13\r\n\r\n{\"hello\":123}"
	body, err := readFramedMessage(bufio.NewReader(strings.NewReader(raw)))
	if err != nil || string(body) != `{"hello":123}` {
		t.Fatalf("readFramedMessage = (%q, %v)", string(body), err)
	}

	// Missing Content-Length header.
	if _, err := readFramedMessage(bufio.NewReader(strings.NewReader("X-Test: 1\r\n\r\n{}"))); err == nil {
		t.Fatal("expected error for missing Content-Length")
	}

	// Invalid Content-Length.
	if _, err := readFramedMessage(bufio.NewReader(strings.NewReader("Content-Length: -5\r\n\r\n"))); err == nil {
		t.Fatal("expected error for negative Content-Length")
	}
}

func TestManagerQueriesFormatsAndConcurrency(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "fake.root"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	samplePath := filepath.Join(ws, "sample.fake")
	sampleContent := "line zero definition\n  line one ref  \nline two target selection\nline three impl\nline four\nline five\nline six\nline seven\n"
	if err := os.WriteFile(samplePath, []byte(sampleContent), 0o644); err != nil {
		t.Fatal(err)
	}
	flatPath := filepath.Join(ws, "flat_symbols.fake")
	if err := os.WriteFile(flatPath, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tsPath := filepath.Join(ws, "view.ts")
	if err := os.WriteFile(tsPath, []byte("export const x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	startLog := filepath.Join(t.TempDir(), "starts.log")
	exitMarker := filepath.Join(t.TempDir(), "exited")
	cfgPath := writeFakeServerConfig(t, t.TempDir(), "15m", map[string]string{
		"SOLAX_FAKE_LSP_START_LOG":   startLog,
		"SOLAX_FAKE_LSP_EXIT_MARKER": exitMarker,
	}, map[string]any{
		"fake": map[string]any{"mode": "strict"},
	})

	mgr := NewManager(Options{
		ConfigPath:      cfgPath,
		DiagWaitTimeout: 300 * time.Millisecond,
		Log:             testLogger(),
	})

	ctx := t.Context()

	// Concurrent cold-start requests must start only ONE server process and match out-of-order responses.
	var wg sync.WaitGroup
	errsCh := make(chan error, 5)
	for i := range 5 {
		wg.Add(1)
		go func(ch int) {
			defer wg.Done()
			res, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 6, Character: ch})
			if err != nil {
				errsCh <- err
				return
			}
			want := fmt.Sprintf("char=%d", ch)
			if !res.Available || res.Markdown != want {
				errsCh <- fmt.Errorf("char %d: got (%v, %q), want %q", ch, res.Available, res.Markdown, want)
			}
		}(i)
	}
	wg.Wait()
	close(errsCh)
	for err := range errsCh {
		t.Fatal(err)
	}
	if mgr.ActiveCount() != 1 {
		t.Fatalf("ActiveCount = %d, want 1", mgr.ActiveCount())
	}
	startsRaw, _ := os.ReadFile(startLog)
	if lines := strings.Split(strings.TrimSpace(string(startsRaw)), "\n"); len(lines) != 1 {
		t.Fatalf("server started %d times, want 1 (%q)", len(lines), string(startsRaw))
	}

	// Verify server->client request handling (workspace/configuration, registerCapability, workDoneProgress, applyEdit).
	srvReqHover, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 7, Character: 0})
	if err != nil {
		t.Fatal(err)
	}
	wantSummary := `cfg=["strict",null] init={"feature":"enabled"} reg=true prog=true edit=true`
	if srvReqHover.Markdown != wantSummary {
		t.Fatalf("server request replies = %q, want %q", srvReqHover.Markdown, wantSummary)
	}

	// Definition: single Location, []Location, []LocationLink, and null.
	def0, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 0, Character: 0})
	if err != nil || !def0.Available || len(def0.Locations) != 1 || def0.Locations[0].Preview != "line zero definition" {
		t.Fatalf("def0 = %+v, err=%v", def0, err)
	}
	def1, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 1, Character: 0})
	if err != nil || len(def1.Locations) != 1 || def1.Locations[0].Preview != "line one ref" {
		t.Fatalf("def1 = %+v, err=%v", def1, err)
	}
	def2, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 2, Character: 0})
	if err != nil || len(def2.Locations) != 1 || def2.Locations[0].Range.Start.Line != 2 || def2.Locations[0].Range.Start.Character != 5 || def2.Locations[0].Preview != "line two target selection" {
		t.Fatalf("def2 (LocationLink) = %+v, err=%v", def2, err)
	}
	defNull, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 3, Character: 0})
	if err != nil || !defNull.Available || len(defNull.Locations) != 0 {
		t.Fatalf("defNull = %+v, err=%v", defNull, err)
	}

	// References with include_declaration false vs true.
	refsNoDecl, err := mgr.References(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 0, Character: 0, IncludeDeclaration: false})
	if err != nil || len(refsNoDecl.Locations) != 1 || refsNoDecl.Locations[0].Preview != "line one ref" {
		t.Fatalf("refsNoDecl = %+v, err=%v", refsNoDecl, err)
	}
	refsWithDecl, err := mgr.References(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 0, Character: 0, IncludeDeclaration: true})
	if err != nil || len(refsWithDecl.Locations) != 2 || refsWithDecl.Locations[0].Preview != "line zero definition" {
		t.Fatalf("refsWithDecl = %+v, err=%v", refsWithDecl, err)
	}

	// Implementation.
	implRes, err := mgr.Implementation(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: 0, Character: 0})
	if err != nil || len(implRes.Locations) != 1 || implRes.Locations[0].Preview != "line three impl" {
		t.Fatalf("impl = %+v, err=%v", implRes, err)
	}

	// Hover formats: MarkupContent, MarkedString, []MarkedString, string, null.
	for _, tc := range []struct {
		line     int
		want     string
		hasRange bool
	}{
		{0, "**MarkupContent** hover", true},
		{1, "```go\nfunc Add(a, b int) int\n```", false},
		{2, "```go\ntype Box struct{}\n```\n\nBox doc text", false},
		{3, "plain hover string", false},
		{4, "", false},
	} {
		h, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: samplePath, Line: tc.line, Character: 0})
		if err != nil {
			t.Fatalf("hover line %d err: %v", tc.line, err)
		}
		if h.Markdown != tc.want || (h.Range != nil) != tc.hasRange {
			t.Errorf("hover line %d = (%q, range=%v), want (%q, hasRange=%v)", tc.line, h.Markdown, h.Range, tc.want, tc.hasRange)
		}
	}

	// DocumentSymbols: hierarchical DocumentSymbol AND flat SymbolInformation.
	hierRes, err := mgr.DocumentSymbols(ctx, protocol.LSPDocumentRequest{Path: samplePath})
	if err != nil || len(hierRes.Symbols) != 1 || hierRes.Symbols[0].Name != "Service" || len(hierRes.Symbols[0].Children) != 1 || hierRes.Symbols[0].Children[0].Name != "Start" {
		t.Fatalf("hierarchical symbols = %+v, err=%v", hierRes, err)
	}
	flatRes, err := mgr.DocumentSymbols(ctx, protocol.LSPDocumentRequest{Path: flatPath})
	if err != nil || len(flatRes.Symbols) != 1 || flatRes.Symbols[0].Name != "Run" || flatRes.Symbols[0].Detail != "Worker" || flatRes.Symbols[0].SelectionRange.Start.Line != 2 {
		t.Fatalf("flat symbols = %+v, err=%v", flatRes, err)
	}

	// Document sync check: didOpen once, touch without content change does NOT send didChange, content edit DOES send didChange.
	sync1, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: tsPath, Line: 5, Character: 0})
	if err != nil || sync1.Markdown != "open=1 change=0 ver=1 lang=typescript" {
		t.Fatalf("sync1 = %q, err=%v", sync1.Markdown, err)
	}
	future := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(tsPath, future, future); err != nil {
		t.Fatal(err)
	}
	sync2, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: tsPath, Line: 5, Character: 0})
	if err != nil || sync2.Markdown != "open=1 change=0 ver=1 lang=typescript" {
		t.Fatalf("sync2 after chtimes = %q, err=%v", sync2.Markdown, err)
	}
	if err := os.WriteFile(tsPath, []byte("export const x = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sync3, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: tsPath, Line: 5, Character: 0})
	if err != nil || sync3.Markdown != "open=1 change=1 ver=2 lang=typescript" {
		t.Fatalf("sync3 after content edit = %q, err=%v", sync3.Markdown, err)
	}

	// Close shuts down the server cleanly.
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(exitMarker); err != nil {
		t.Fatalf("expected clean exit marker after Close: %v", err)
	}
}

func TestManagerDiagnosticsPushAndPull(t *testing.T) {
	ws := t.TempDir()
	filePath := filepath.Join(ws, "diag.fake")
	if err := os.WriteFile(filePath, []byte("ok code\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Push publishDiagnostics mode (open -> warning, edit -> error with int code).
	pushCfg := writeFakeServerConfig(t, t.TempDir(), "15m", nil, nil)
	pushMgr := NewManager(Options{ConfigPath: pushCfg, DiagWaitTimeout: 500 * time.Millisecond, Log: testLogger()})
	defer pushMgr.Close()

	res1, err := pushMgr.Diagnostics(t.Context(), protocol.LSPDocumentRequest{Path: filePath})
	if err != nil || !res1.Available || len(res1.Diagnostics) != 1 || res1.Diagnostics[0].Code != "W001" || res1.Diagnostics[0].Severity != 2 {
		t.Fatalf("push diag 1 = %+v, err=%v", res1, err)
	}

	if err := os.WriteFile(filePath, []byte("BROKEN code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res2, err := pushMgr.Diagnostics(t.Context(), protocol.LSPDocumentRequest{Path: filePath})
	if err != nil || len(res2.Diagnostics) != 1 || res2.Diagnostics[0].Code != "2304" || res2.Diagnostics[0].Severity != 1 || res2.Diagnostics[0].Message != "broken symbol" {
		t.Fatalf("push diag 2 after edit = %+v, err=%v", res2, err)
	}

	// 2. Pull textDocument/diagnostic mode (full then unchanged).
	pullCfg := writeFakeServerConfig(t, t.TempDir(), "15m", map[string]string{
		"SOLAX_FAKE_LSP_PULL": "1",
	}, nil)
	pullMgr := NewManager(Options{ConfigPath: pullCfg, DiagWaitTimeout: 500 * time.Millisecond, Log: testLogger()})
	defer pullMgr.Close()

	pull1, err := pullMgr.Diagnostics(t.Context(), protocol.LSPDocumentRequest{Path: filePath})
	if err != nil || !pull1.Available || len(pull1.Diagnostics) != 1 || pull1.Diagnostics[0].Code != "PULL01" || pull1.Diagnostics[0].Message != "pull diagnostic #1" {
		t.Fatalf("pull diag 1 = %+v, err=%v", pull1, err)
	}
	// Second call sends previousResultId and server responds "unchanged", returning cached diagnostic.
	pull2, err := pullMgr.Diagnostics(t.Context(), protocol.LSPDocumentRequest{Path: filePath})
	if err != nil || len(pull2.Diagnostics) != 1 || pull2.Diagnostics[0].Message != "pull diagnostic #1" {
		t.Fatalf("pull diag 2 (unchanged) = %+v, err=%v", pull2, err)
	}
}

func TestManagerIdleEviction(t *testing.T) {
	ws := t.TempDir()
	filePath := filepath.Join(ws, "idle.fake")
	if err := os.WriteFile(filePath, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exitMarker := filepath.Join(t.TempDir(), "evicted")
	cfgPath := writeFakeServerConfig(t, t.TempDir(), "80ms", map[string]string{
		"SOLAX_FAKE_LSP_EXIT_MARKER": exitMarker,
	}, nil)

	mgr := NewManager(Options{ConfigPath: cfgPath, Log: testLogger()})
	defer mgr.Close()

	if _, err := mgr.Hover(t.Context(), protocol.LSPPositionRequest{Path: filePath, Line: 3, Character: 0}); err != nil {
		t.Fatal(err)
	}
	if mgr.ActiveCount() != 1 {
		t.Fatalf("ActiveCount = %d, want 1", mgr.ActiveCount())
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.ActiveCount() == 0 {
			if _, err := os.Stat(exitMarker); err == nil {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if mgr.ActiveCount() != 0 {
		t.Fatalf("ActiveCount after idle TTL = %d, want 0", mgr.ActiveCount())
	}
	if _, err := os.Stat(exitMarker); err != nil {
		t.Fatalf("expected clean exit marker on idle eviction: %v", err)
	}

	// Next request transparently restarts a fresh server.
	h, err := mgr.Hover(t.Context(), protocol.LSPPositionRequest{Path: filePath, Line: 3, Character: 0})
	if err != nil || !h.Available || h.Markdown != "plain hover string" {
		t.Fatalf("hover after eviction = %+v, err=%v", h, err)
	}
}

func TestManagerCrashRecovery(t *testing.T) {
	ws := t.TempDir()
	filePath := filepath.Join(ws, "crash.fake")
	if err := os.WriteFile(filePath, []byte("func Recover() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crashMarker := filepath.Join(t.TempDir(), "crashed_once")
	startLog := filepath.Join(t.TempDir(), "starts.log")
	cfgPath := writeFakeServerConfig(t, t.TempDir(), "15m", map[string]string{
		"SOLAX_FAKE_LSP_CRASH_MARKER": crashMarker,
		"SOLAX_FAKE_LSP_START_LOG":    startLog,
	}, nil)

	mgr := NewManager(Options{ConfigPath: cfgPath, Log: testLogger()})
	defer mgr.Close()

	// Definition crashes the first server process mid-flight; manager must restart and succeed.
	res, err := mgr.Definition(t.Context(), protocol.LSPPositionRequest{Path: filePath, Line: 0, Character: 0})
	if err != nil || !res.Available || len(res.Locations) != 1 || res.Locations[0].Preview != "func Recover() {}" {
		t.Fatalf("definition after crash recovery = %+v, err=%v", res, err)
	}

	startsRaw, err := os.ReadFile(startLog)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(startsRaw)), "\n"); len(lines) != 2 {
		t.Fatalf("expected 2 server starts (initial + recovery), got %d: %q", len(lines), string(startsRaw))
	}
}

func TestStartupCrashCapturesStderr(t *testing.T) {
	ws := t.TempDir()
	filePath := filepath.Join(ws, "boom.fake")
	if err := os.WriteFile(filePath, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := writeFakeServerConfig(t, t.TempDir(), "15m", map[string]string{
		"SOLAX_FAKE_LSP_FAIL_STARTUP": "fatal: missing workspace license",
	}, nil)

	mgr := NewManager(Options{ConfigPath: cfgPath, Log: testLogger()})
	defer mgr.Close()

	_, err := mgr.Hover(t.Context(), protocol.LSPPositionRequest{Path: filePath, Line: 0, Character: 0})
	if err == nil {
		t.Fatal("expected startup error, got nil")
	}
	if !strings.Contains(err.Error(), "fatal: missing workspace license") {
		t.Fatalf("startup error = %q, want stderr tail preserved", err.Error())
	}
}

func TestDefaultLookPathFallbackAndChildPATH(t *testing.T) {
	root := t.TempDir()
	emptyPathDir := filepath.Join(root, "empty-path")
	goPath1 := filepath.Join(root, "gopath1")
	goPath2 := filepath.Join(root, "gopath2")
	fakeHome := filepath.Join(root, "home")

	dirs := []string{
		emptyPathDir,
		filepath.Join(goPath1, "bin"),
		filepath.Join(goPath2, "bin"),
		filepath.Join(fakeHome, "go", "bin"),
		filepath.Join(fakeHome, ".cargo", "bin"),
		filepath.Join(fakeHome, ".local", "bin"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeExec := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), mode); err != nil {
			t.Fatal(err)
		}
	}

	gopath1Bin := filepath.Join(goPath1, "bin", "dup-lsp")
	homeGoDup := filepath.Join(fakeHome, "go", "bin", "dup-lsp")
	gopath2Bin := filepath.Join(goPath2, "bin", "second-gopath-lsp")
	homeGoBin := filepath.Join(fakeHome, "go", "bin", "home-go-lsp")
	cargoBin := filepath.Join(fakeHome, ".cargo", "bin", "cargo-lsp")
	localBin := filepath.Join(fakeHome, ".local", "bin", "local-lsp")
	notExecBin := filepath.Join(fakeHome, ".local", "bin", "not-exec-lsp")
	dirAsBin := filepath.Join(fakeHome, ".local", "bin", "dir-lsp")

	writeExec(gopath1Bin, 0o755)
	writeExec(homeGoDup, 0o755)
	writeExec(gopath2Bin, 0o755)
	writeExec(homeGoBin, 0o755)
	writeExec(cargoBin, 0o755)
	writeExec(localBin, 0o755)
	writeExec(notExecBin, 0o644)
	if err := os.MkdirAll(dirAsBin, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", emptyPathDir)
	t.Setenv("GOPATH", goPath1+string(filepath.ListSeparator)+goPath2)
	t.Setenv("HOME", fakeHome)

	// Priority: $GOPATH/bin wins over $HOME/go/bin.
	if got, err := defaultLookPath("dup-lsp"); err != nil || got != gopath1Bin {
		t.Fatalf("defaultLookPath(dup-lsp) = (%q, %v), want %q", got, err, gopath1Bin)
	}
	// Multi-entry GOPATH second bin works.
	if got, err := defaultLookPath("second-gopath-lsp"); err != nil || got != gopath2Bin {
		t.Fatalf("defaultLookPath(second-gopath-lsp) = (%q, %v), want %q", got, err, gopath2Bin)
	}
	// $HOME/go/bin, $HOME/.cargo/bin, and $HOME/.local/bin all resolve.
	for _, tc := range []struct {
		name string
		want string
	}{
		{"home-go-lsp", homeGoBin},
		{"cargo-lsp", cargoBin},
		{"local-lsp", localBin},
	} {
		if got, err := defaultLookPath(tc.name); err != nil || got != tc.want {
			t.Errorf("defaultLookPath(%q) = (%q, %v), want %q", tc.name, got, err, tc.want)
		}
	}

	// Non-executable files, directories, and explicit path names are rejected.
	if _, err := defaultLookPath("not-exec-lsp"); err == nil {
		t.Fatal("expected error for non-executable file")
	}
	if _, err := defaultLookPath("dir-lsp"); err == nil {
		t.Fatal("expected error for directory matching binary name")
	}
	if _, err := defaultLookPath("./home-go-lsp"); err == nil {
		t.Fatal("expected error for relative path with separator")
	}

	// ServerConfig.ResolveCommand(nil) uses defaultLookPath fallback.
	srv := ServerConfig{
		Language:   "go",
		Candidates: [][]string{{"missing-bin"}, {"home-go-lsp", "--stdio"}},
	}
	bin, args, name, ok := srv.ResolveCommand(nil)
	if !ok || bin != homeGoBin || name != "home-go-lsp" || len(args) != 1 || args[0] != "--stdio" {
		t.Fatalf("ResolveCommand(nil) = (%q, %v, %q, %v)", bin, args, name, ok)
	}

	// Child process PATH includes binPath dir and existing common toolchain dirs.
	ws := t.TempDir()
	filePath := filepath.Join(ws, "path.fake")
	if err := os.WriteFile(filePath, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := writeFakeServerConfig(t, t.TempDir(), "15m", nil, nil)
	mgr := NewManager(Options{ConfigPath: cfgPath, Log: testLogger()})
	defer mgr.Close()

	res, err := mgr.Hover(t.Context(), protocol.LSPPositionRequest{Path: filePath, Line: 8, Character: 0})
	if err != nil || !res.Available {
		t.Fatalf("Hover PATH check = (%+v, %v)", res, err)
	}
	gotDirs := filepath.SplitList(res.Markdown)
	for _, wantDir := range []string{
		emptyPathDir,
		filepath.Dir(os.Args[0]),
		filepath.Join(goPath1, "bin"),
		filepath.Join(goPath2, "bin"),
		filepath.Join(fakeHome, "go", "bin"),
		filepath.Join(fakeHome, ".cargo", "bin"),
		filepath.Join(fakeHome, ".local", "bin"),
	} {
		found := false
		for _, d := range gotDirs {
			if filepath.Clean(d) == filepath.Clean(wantDir) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("child PATH %q missing expected dir %q", res.Markdown, wantDir)
		}
	}
}

func TestManagerGracefulDegradationAndValidation(t *testing.T) {
	ws := t.TempDir()
	goFile := filepath.Join(ws, "main.go")
	unknownFile := filepath.Join(ws, "notes.unknownext")
	if err := os.WriteFile(goFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unknownFile, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate no binaries installed on PATH.
	mgr := NewManager(Options{
		Log:      testLogger(),
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
	})
	defer mgr.Close()

	ctx := t.Context()

	// Missing binary returns Available:false with err==nil across all methods.
	if res, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: goFile}); err != nil || res.Available {
		t.Fatalf("Definition missing binary = (%+v, %v), want Available:false, err:nil", res, err)
	}
	if res, err := mgr.References(ctx, protocol.LSPPositionRequest{Path: goFile}); err != nil || res.Available {
		t.Fatalf("References missing binary = (%+v, %v)", res, err)
	}
	if res, err := mgr.Implementation(ctx, protocol.LSPPositionRequest{Path: goFile}); err != nil || res.Available {
		t.Fatalf("Implementation missing binary = (%+v, %v)", res, err)
	}
	if res, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: goFile}); err != nil || res.Available {
		t.Fatalf("Hover missing binary = (%+v, %v)", res, err)
	}
	if res, err := mgr.DocumentSymbols(ctx, protocol.LSPDocumentRequest{Path: goFile}); err != nil || res.Available {
		t.Fatalf("DocumentSymbols missing binary = (%+v, %v)", res, err)
	}
	if res, err := mgr.Diagnostics(ctx, protocol.LSPDocumentRequest{Path: goFile}); err != nil || res.Available {
		t.Fatalf("Diagnostics missing binary = (%+v, %v)", res, err)
	}

	// Unconfigured extension returns Available:false with err==nil.
	if res, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: unknownFile}); err != nil || res.Available {
		t.Fatalf("unknown extension = (%+v, %v), want Available:false, err:nil", res, err)
	}

	// Invalid paths and negative positions return errs.ErrInvalid.
	if _, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: "relative/main.go"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("relative path err = %v, want ErrInvalid", err)
	}
	if _, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: goFile, Line: -1}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("negative line err = %v, want ErrInvalid", err)
	}
	if _, err := mgr.DocumentSymbols(ctx, protocol.LSPDocumentRequest{Path: ""}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("empty path err = %v, want ErrInvalid", err)
	}
}

func TestGoplsSmoke(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not installed on PATH")
	}

	ws := t.TempDir()
	goMod := "module example.com/smoke\n\ngo 1.24\n"
	mainGo := `package main

import "fmt"

// greet returns a greeting message.
func greet(name string) string {
	return "hello " + name
}

func main() {
	fmt.Println(greet("solax"))
}
`
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(ws, "main.go")
	if err := os.WriteFile(mainPath, []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(Options{
		DiagWaitTimeout: 3 * time.Second,
		Log:             testLogger(),
	})
	defer func() {
		if err := mgr.Close(); err != nil {
			t.Errorf("Close gopls: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// Hover on greet call at line 10 (0-based), character 14.
	hover, err := mgr.Hover(ctx, protocol.LSPPositionRequest{Path: mainPath, Line: 10, Character: 14})
	if err != nil {
		t.Fatalf("gopls Hover: %v", err)
	}
	if !hover.Available || hover.Language != "go" || hover.Server != "gopls" || !strings.Contains(hover.Markdown, "greet") {
		t.Fatalf("unexpected gopls Hover: %+v", hover)
	}

	// Definition on greet call jumps to line 5.
	def, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: mainPath, Line: 10, Character: 14})
	if err != nil {
		t.Fatalf("gopls Definition: %v", err)
	}
	if !def.Available || len(def.Locations) == 0 || def.Locations[0].Range.Start.Line != 5 || !strings.Contains(def.Locations[0].Preview, "func greet") {
		t.Fatalf("unexpected gopls Definition: %+v", def)
	}

	// References on greet includes call site and declaration.
	refs, err := mgr.References(ctx, protocol.LSPPositionRequest{Path: mainPath, Line: 5, Character: 6, IncludeDeclaration: true})
	if err != nil {
		t.Fatalf("gopls References: %v", err)
	}
	if !refs.Available || len(refs.Locations) < 2 {
		t.Fatalf("unexpected gopls References: %+v", refs)
	}

	// DocumentSymbols returns greet and main.
	syms, err := mgr.DocumentSymbols(ctx, protocol.LSPDocumentRequest{Path: mainPath})
	if err != nil {
		t.Fatalf("gopls DocumentSymbols: %v", err)
	}
	if !syms.Available || len(syms.Symbols) < 2 {
		t.Fatalf("unexpected gopls DocumentSymbols: %+v", syms)
	}

	// Introduce a compile error and verify diagnostics report it.
	brokenGo := strings.Replace(mainGo, `greet("solax")`, `greet(123)`, 1)
	if err := os.WriteFile(mainPath, []byte(brokenGo), 0o644); err != nil {
		t.Fatal(err)
	}
	diags, err := mgr.Diagnostics(ctx, protocol.LSPDocumentRequest{Path: mainPath})
	if err != nil {
		t.Fatalf("gopls Diagnostics: %v", err)
	}
	if !diags.Available || len(diags.Diagnostics) == 0 {
		t.Fatalf("expected gopls diagnostic for type mismatch, got %+v", diags)
	}
}
