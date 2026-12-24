package files

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestLSPPositionConversionUTF16AndClamping(t *testing.T) {
	src := "package main\n你好世界\na😀b🚀c\n\nend"
	buf := editor.NewBuffer(src)

	cases := []struct {
		name string
		line int
		col  int
		utf  int
	}{
		{"ascii-start", 0, 0, 0},
		{"ascii-mid", 0, 8, 8},
		{"ascii-end", 0, 12, 12},
		{"cjk-start", 1, 0, 0},
		{"cjk-after-1", 1, 3, 1},
		{"cjk-after-2", 1, 6, 2},
		{"cjk-end", 1, 12, 4},
		{"emoji-a", 2, 0, 0},
		{"emoji-start", 2, 1, 1},
		{"emoji-after-first", 2, 5, 3},
		{"emoji-second-start", 2, 6, 4},
		{"emoji-after-second", 2, 10, 6},
		{"emoji-end", 2, 11, 7},
		{"empty-line", 3, 0, 0},
		{"eof", 4, 3, 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			off := buf.Offset(editor.Pos{Line: tc.line, Col: tc.col})
			gotPos := byteOffsetToLSPPosition(buf, off)
			wantPos := protocol.LSPPosition{Line: tc.line, Character: tc.utf}
			if gotPos != wantPos {
				t.Fatalf("byteOffsetToLSPPosition(%d) = %+v, want %+v", off, gotPos, wantPos)
			}
			gotOff := lspPositionToByteOffset(buf, wantPos)
			if gotOff != off {
				t.Fatalf("lspPositionToByteOffset(%+v) = %d, want %d", wantPos, gotOff, off)
			}
		})
	}

	line2Start := buf.Offset(editor.Pos{Line: 2, Col: 0})
	if got := lspPositionToByteOffset(buf, protocol.LSPPosition{Line: 2, Character: 2}); got != line2Start+5 {
		t.Fatalf("mid-surrogate byte offset = %d, want %d", got, line2Start+5)
	}

	if got := byteOffsetToLSPPosition(buf, -10); got != (protocol.LSPPosition{Line: 0, Character: 0}) {
		t.Fatalf("negative offset pos = %+v, want {0,0}", got)
	}
	if got := byteOffsetToLSPPosition(buf, len(src)+100); got != (protocol.LSPPosition{Line: 4, Character: 3}) {
		t.Fatalf("clamped EOF pos = %+v, want {4,3}", got)
	}
	if got := lspPositionToByteOffset(buf, protocol.LSPPosition{Line: -2, Character: 4}); got != 0 {
		t.Fatalf("negative line offset = %d, want 0", got)
	}
	if got := lspPositionToByteOffset(buf, protocol.LSPPosition{Line: 99, Character: 10}); got != len(src) {
		t.Fatalf("past-EOF line offset = %d, want %d", got, len(src))
	}
	if got := lspPositionToByteOffset(buf, protocol.LSPPosition{Line: 2, Character: 99}); got != line2Start+len("a😀b🚀c") {
		t.Fatalf("past-EOL char offset = %d, want %d", got, line2Start+len("a😀b🚀c"))
	}

	sOff, eOff := lspRangeToByteRange(buf, protocol.LSPRange{
		Start: protocol.LSPPosition{Line: 2, Character: 3},
		End:   protocol.LSPPosition{Line: 2, Character: 1},
	})
	if sOff != line2Start+5 || eOff != sOff {
		t.Fatalf("reversed range = (%d, %d), want (%d, %d)", sOff, eOff, line2Start+5, line2Start+5)
	}

	if got := byteOffsetToLSPPosition(nil, 5); got != (protocol.LSPPosition{}) {
		t.Fatalf("nil buffer pos = %+v", got)
	}
	if got := lspPositionToByteOffset(nil, protocol.LSPPosition{Line: 1, Character: 1}); got != 0 {
		t.Fatalf("nil buffer offset = %d", got)
	}
}

func waitUntil(t *testing.T, drain func(), tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
}

func focusCodeEditor(t *testing.T, tt *ui.Tester, p *Page, paneKey string) *editor.State {
	t.Helper()
	tt.Frame()
	st := p.editors.State(paneKey)
	if st == nil {
		t.Fatalf("missing editor state for pane %q", paneKey)
	}
	sel := st.Selection()
	var info ui.AccessInfo
	found := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField && a.ReadOnly {
			info = a
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing read-only editor text field for pane %q", paneKey)
	}
	if !info.Focused {
		tt.ClickAt(ui.Point{X: info.Bounds.X + 40, Y: info.Bounds.Y + 40})
		tt.Frame()
		st.Select(sel.Anchor, sel.Head)
		tt.Frame()
	}
	if !st.Focused() {
		t.Fatalf("editor pane %q did not gain focus", paneKey)
	}
	return st
}

func TestLSPDefinitionHoverReferencesImplementationSymbolsAndDiagnostics(t *testing.T) {
	appSrc := strings.Join([]string{
		"package main",
		"",
		"const greeting = \"你好😀\"",
		"",
		"type Runner interface {",
		"\tRun() error",
		"}",
		"",
		"func main() {",
		"\t_ = helper(greeting)",
		"}",
		"",
	}, "\n")

	utilSrc := strings.Join([]string{
		"package main",
		"",
		"// helper formats a greeting.",
		"func helper(s string) string {",
		"\treturn s",
		"}",
		"",
	}, "\n")

	implASrc := "package main\n\ntype FastRunner struct{}\n\nfunc (FastRunner) Run() error { return nil }\n"
	implBSrc := "package main\n\ntype SlowRunner struct{}\n\nfunc (SlowRunner) Run() error { return nil }\n"

	var (
		mu         sync.Mutex
		defReqs    []protocol.LSPPositionRequest
		hoverReqs  []protocol.LSPPositionRequest
		refReqs    []protocol.LSPPositionRequest
		implReqs   []protocol.LSPPositionRequest
		symReqs    []protocol.LSPDocumentRequest
		diagCounts atomic.Int32
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			var req protocol.FileReadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			writeFile := func(abs, body string) {
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: abs,
					Kind:         "text",
					MimeType:     "text/x-go",
					Size:         int64(len(body)),
					Permissions:  "-rw-r--r--",
					Content:      body,
				})
			}
			switch req.Path {
			case "/repo/app.go":
				writeFile("/repo/app.go", appSrc)
			case "/repo/util.go":
				writeFile("/repo/util.go", utilSrc)
			case "/repo/fast.go":
				writeFile("/repo/fast.go", implASrc)
			case "/repo/slow.go":
				writeFile("/repo/slow.go", implBSrc)
			default:
				http.NotFound(w, r)
			}

		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			var req protocol.LSPDocumentRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			diagCounts.Add(1)
			if req.Path == "/repo/app.go" {
				_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{
					Available: true,
					Language:  "go",
					Server:    "gopls",
					Diagnostics: []protocol.LSPDiagnostic{
						{
							Range: protocol.LSPRange{
								Start: protocol.LSPPosition{Line: 9, Character: 5},
								End:   protocol.LSPPosition{Line: 9, Character: 11},
							},
							Severity: 1,
							Code:     "UndeclaredName",
							Source:   "gopls",
							Message:  "undefined: helper",
						},
						{
							Range: protocol.LSPRange{
								Start: protocol.LSPPosition{Line: 2, Character: 18},
								End:   protocol.LSPPosition{Line: 2, Character: 22},
							},
							Severity: 2,
							Source:   "staticcheck",
							Message:  "unicode literal check",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{Available: true, Language: "go", Server: "gopls"})

		case strings.HasSuffix(r.URL.Path, "/lsp/definition"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			defReqs = append(defReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path: "/repo/util.go",
						Range: protocol.LSPRange{
							Start: protocol.LSPPosition{Line: 3, Character: 5},
							End:   protocol.LSPPosition{Line: 3, Character: 11},
						},
						Preview: "func helper(s string) string {",
					},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/lsp/hover"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			hoverReqs = append(hoverReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPHoverResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Markdown:  "```go\nfunc helper(s string) string\n```\n\nFormats a greeting string.",
				Range: &protocol.LSPRange{
					Start: protocol.LSPPosition{Line: 9, Character: 5},
					End:   protocol.LSPPosition{Line: 9, Character: 11},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/lsp/references"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			refReqs = append(refReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path:    "/repo/app.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 9, Character: 5}, End: protocol.LSPPosition{Line: 9, Character: 11}},
						Preview: "_ = helper(greeting)",
					},
					{
						Path:    "/repo/util.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 3, Character: 5}, End: protocol.LSPPosition{Line: 3, Character: 11}},
						Preview: "func helper(s string) string {",
					},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/lsp/implementation"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			implReqs = append(implReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path:    "/repo/fast.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 4, Character: 18}, End: protocol.LSPPosition{Line: 4, Character: 21}},
						Preview: "func (FastRunner) Run() error { return nil }",
					},
					{
						Path:    "/repo/slow.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 4, Character: 18}, End: protocol.LSPPosition{Line: 4, Character: 21}},
						Preview: "func (SlowRunner) Run() error { return nil }",
					},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/lsp/symbols"):
			var req protocol.LSPDocumentRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			symReqs = append(symReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPSymbolsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Symbols: []protocol.LSPDocumentSymbol{
					{
						Name:           "greeting",
						Detail:         "string",
						Kind:           14,
						Range:          protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 0}, End: protocol.LSPPosition{Line: 2, Character: 23}},
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 6}, End: protocol.LSPPosition{Line: 2, Character: 14}},
					},
					{
						Name:           "Runner",
						Detail:         "interface",
						Kind:           11,
						Range:          protocol.LSPRange{Start: protocol.LSPPosition{Line: 4, Character: 0}, End: protocol.LSPPosition{Line: 6, Character: 1}},
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 4, Character: 5}, End: protocol.LSPPosition{Line: 4, Character: 11}},
						Children: []protocol.LSPDocumentSymbol{
							{
								Name:           "Run",
								Detail:         "() error",
								Kind:           6,
								Range:          protocol.LSPRange{Start: protocol.LSPPosition{Line: 5, Character: 1}, End: protocol.LSPPosition{Line: 5, Character: 12}},
								SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 5, Character: 1}, End: protocol.LSPPosition{Line: 5, Character: 4}},
							},
						},
					},
					{
						Name:           "main",
						Detail:         "()",
						Kind:           12,
						Range:          protocol.LSPRange{Start: protocol.LSPPosition{Line: 8, Character: 0}, End: protocol.LSPPosition{Line: 10, Character: 1}},
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 8, Character: 5}, End: protocol.LSPPosition{Line: 8, Character: 9}},
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "/repo", Online: true}},
	})

	fileRt := ui.NewRouter(route.FileTab("mch_1", "/repo/app.go"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	p.machineID = "mch_1"
	p.root = "/repo"
	tt := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 1040, 720)
	defer tt.Close()

	waitCode(t, drain, tt, p, "file-main", "helper(greeting)")
	st := p.editors.State("file-main")
	waitUntil(t, drain, tt, "diagnostics applied", func() bool {
		return len(st.Diagnostics()) == 2 &&
			tt.HasText(locales.FilesDiagErrors(1)) &&
			tt.HasText(locales.FilesDiagWarnings(1))
	})

	diags := st.Diagnostics()
	line2Start := st.Buffer.Offset(editor.Pos{Line: 2, Col: 0})
	if diags[0].Severity != editor.SeverityWarning || diags[0].Start != line2Start+18 || diags[0].End != line2Start+28 {
		t.Fatalf("unicode warning range = %+v, want [%d,%d]", diags[0], line2Start+18, line2Start+28)
	}
	helperOff := strings.Index(appSrc, "helper(greeting)")
	if diags[1].Severity != editor.SeverityError || diags[1].Start != helperOff || diags[1].End != helperOff+6 {
		t.Fatalf("error diagnostic = %+v, want [%d,%d]", diags[1], helperOff, helperOff+6)
	}

	if err := tt.Click(locales.FilesDiagErrors(1)); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, drain, tt, "diagnostics picker open", func() bool {
		return tt.HasText(locales.FilesLspDiagnostics()) && tt.HasText("undefined: helper")
	})
	tt.Key(0, ui.KeyEnter)
	waitUntil(t, drain, tt, "jumped to error diagnostic", func() bool {
		line, col, ok := p.editors.CursorLocation("file-main")
		return ok && line == 10 && col == 6 && !tt.HasText(locales.FilesLspDiagnostics())
	})
	if p.editors.State("file-main") != st {
		t.Fatal("editor.State remounted after diagnostics and picker interaction")
	}

	focusCodeEditor(t, tt, p, "file-main")
	st.Select(helperOff, helperOff)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyK)
	waitUntil(t, drain, tt, "hover popup text", func() bool {
		return tt.HasText("Formats a greeting string.")
	})
	mu.Lock()
	if len(hoverReqs) == 0 || hoverReqs[0].Line != 9 || hoverReqs[0].Character != 5 {
		t.Fatalf("hoverReqs = %+v, want line=9 char=5", hoverReqs)
	}
	mu.Unlock()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	focusCodeEditor(t, tt, p, "file-main")
	st.Select(helperOff, helperOff)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyD)
	waitCode(t, drain, tt, p, "file-main", "func helper(s string) string")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 4 || col != 6 {
		t.Fatalf("after gd CursorLocation = (%d, %d, %v), want (4, 6, true)", line, col, ok)
	}
	mu.Lock()
	if len(defReqs) != 1 || defReqs[0].Path != "/repo/app.go" || defReqs[0].Line != 9 || defReqs[0].Character != 5 {
		t.Fatalf("defReqs = %+v", defReqs)
	}
	mu.Unlock()

	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(ui.Ctrl, ui.KeyO)
	waitCode(t, drain, tt, p, "file-main", "helper(greeting)")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 10 || col != 6 {
		t.Fatalf("after Ctrl-o CursorLocation = (%d, %d, %v), want (10, 6, true)", line, col, ok)
	}

	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(0, ui.KeyF12)
	waitCode(t, drain, tt, p, "file-main", "func helper(s string) string")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 4 || col != 6 {
		t.Fatalf("after F12 CursorLocation = (%d, %d, %v), want (4, 6, true)", line, col, ok)
	}
	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(ui.Ctrl, ui.KeyO)
	waitCode(t, drain, tt, p, "file-main", "helper(greeting)")

	focusCodeEditor(t, tt, p, "file-main")
	st.Select(helperOff, helperOff)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyR)
	waitUntil(t, drain, tt, "references picker open", func() bool {
		return tt.HasText(locales.FilesLspReferences()) && tt.HasText("util.go") && tt.HasText("app.go")
	})
	tt.Type("util")
	tt.Frame()
	if !tt.HasText("util.go") || tt.HasText("_ = helper(greeting)") {
		t.Fatalf("references filter did not narrow list: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	waitCode(t, drain, tt, p, "file-main", "func helper(s string) string")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 4 || col != 6 {
		t.Fatalf("after references jump CursorLocation = (%d, %d, %v), want (4, 6, true)", line, col, ok)
	}
	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(ui.Ctrl, ui.KeyO)
	waitCode(t, drain, tt, p, "file-main", "helper(greeting)")

	focusCodeEditor(t, tt, p, "file-main")
	runOff := strings.Index(appSrc, "Run() error")
	st.Select(runOff, runOff)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyI)
	waitUntil(t, drain, tt, "implementations picker open", func() bool {
		return tt.HasText(locales.FilesLspImplementations()) && tt.HasText("fast.go") && tt.HasText("slow.go")
	})
	tt.Key(ui.Ctrl, ui.KeyN)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	waitCode(t, drain, tt, p, "file-main", "SlowRunner")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 5 || col != 19 {
		t.Fatalf("after implementation jump CursorLocation = (%d, %d, %v), want (5, 19, true)", line, col, ok)
	}
	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(ui.Ctrl, ui.KeyO)
	waitCode(t, drain, tt, p, "file-main", "helper(greeting)")

	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(0, ui.KeyG)
	tt.Key(ui.Shift, ui.KeyO)
	waitUntil(t, drain, tt, "symbols outline open", func() bool {
		return tt.HasText(locales.FilesLspOutline()) && tt.HasText("Runner") && tt.HasText("Run") && tt.HasText("iface") && tt.HasText("method")
	})
	tt.Type("run")
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	waitUntil(t, drain, tt, "jumped to Runner interface", func() bool {
		line, col, ok := p.editors.CursorLocation("file-main")
		return ok && line == 5 && col == 6 && !tt.HasText(locales.FilesLspOutline())
	})

	if err := tt.Click(locales.FilesOutline()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, drain, tt, "outline button opened symbols", func() bool {
		return tt.HasText(locales.FilesLspOutline()) && tt.HasText("greeting")
	})
	tt.Type("r")
	tt.Frame()
	if got := p.lspPickerQuery.Peek(); got != "r" {
		t.Fatalf("typing into filter input = %q, want %q", got, "r")
	}
	if err := tt.Click(locales.ClearFilter()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.FilesLspOutline()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	if got := p.lspPickerIndex.Peek(); got != 1 {
		t.Fatalf("after j when filter unfocused, index = %d, want 1", got)
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if got := p.lspPickerIndex.Peek(); got != 0 {
		t.Fatalf("after k when filter unfocused, index = %d, want 0", got)
	}
	tt.Key(0, ui.KeyEscape)
	waitUntil(t, drain, tt, "outline closed on escape", func() bool {
		return !tt.HasText(locales.FilesLspOutline())
	})

	if err := tt.Click(locales.FilesOutline()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, drain, tt, "outline reopened for backdrop test", func() bool {
		return tt.HasText(locales.FilesLspOutline())
	})
	tt.ClickAt(ui.Point{X: 12, Y: 12})
	waitUntil(t, drain, tt, "outline closed on backdrop click", func() bool {
		return !tt.HasText(locales.FilesLspOutline())
	})

	mu.Lock()
	if len(refReqs) != 1 || !refReqs[0].IncludeDeclaration {
		t.Fatalf("refReqs = %+v", refReqs)
	}
	if len(implReqs) != 1 {
		t.Fatalf("implReqs = %+v", implReqs)
	}
	if len(symReqs) != 3 {
		t.Fatalf("symReqs = %+v, want 3", symReqs)
	}
	mu.Unlock()
	if diagCounts.Load() < 1 {
		t.Fatalf("expected diagnostics fetch on file open, count=%d", diagCounts.Load())
	}

	checkFilesClean(t, tt)
}

func TestLSPUnavailableDegradesSilentlyAndShowsAutoClearingNoticeOnAction(t *testing.T) {
	noteSrc := "plain text note\nsecond line\n"
	var diagCalled atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/notes.txt",
				Kind:         "text",
				MimeType:     "text/plain",
				Size:         int64(len(noteSrc)),
				Content:      noteSrc,
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			diagCalled.Add(1)
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{Available: false})
		case strings.HasSuffix(r.URL.Path, "/lsp/definition"),
			strings.HasSuffix(r.URL.Path, "/lsp/references"),
			strings.HasSuffix(r.URL.Path, "/lsp/implementation"):
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{Available: false})
		case strings.HasSuffix(r.URL.Path, "/lsp/hover"):
			_ = json.NewEncoder(w).Encode(protocol.LSPHoverResult{Available: false})
		case strings.HasSuffix(r.URL.Path, "/lsp/symbols"):
			_ = json.NewEncoder(w).Encode(protocol.LSPSymbolsResult{Available: false})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
	})

	fileRt := ui.NewRouter(route.FileTab("mch_1", "/repo/notes.txt"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	tt := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 960, 640)
	defer tt.Close()

	waitCode(t, drain, tt, p, "file-main", "plain text note")
	waitUntil(t, drain, tt, "background diagnostics settled", func() bool {
		return diagCalled.Load() == 1
	})
	for range 5 {
		drain()
		tt.Frame()
	}
	if tt.HasText(locales.FilesLspUnavailable()) || tt.HasText(locales.FilesLspError()) {
		t.Fatalf("unexpected notice shown on file open: %q", tt.Texts())
	}

	st := p.editors.State("file-main")
	p.requestHover("file-main", editor.HoverRequest{Offset: 0, Version: st.Buffer.Version()})
	for range 5 {
		drain()
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if tt.HasText(locales.FilesLspUnavailable()) {
		t.Fatalf("passive hover showed unavailable notice: %q", tt.Texts())
	}

	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyD)
	waitUntil(t, drain, tt, "unavailable notice shown", func() bool {
		return tt.HasText(locales.FilesLspUnavailable())
	})

	tt.Advance(lspNoticeDuration + 200*time.Millisecond)
	tt.Frame()
	if tt.HasText(locales.FilesLspUnavailable()) {
		t.Fatalf("notice did not auto-clear after duration: %q", tt.Texts())
	}

	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(ui.Shift, ui.KeyK)
	waitUntil(t, drain, tt, "hover unavailable notice shown", func() bool {
		return tt.HasText(locales.FilesLspUnavailable())
	})
	p.Reset()
	tt.Frame()
	if tt.HasText(locales.FilesLspUnavailable()) {
		t.Fatalf("Reset did not clear LSP notice: %q", tt.Texts())
	}

	checkFilesClean(t, tt)
}

func TestLSPVisualSnapshot(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	theme.Set(theme.GitHub)

	src := strings.Join([]string{
		"package lsp",
		"",
		"import (",
		"\t\"context\"",
		"\t\"fmt\"",
		")",
		"",
		"// Manager coordinates remote language server instances per workspace.",
		"type Manager struct {",
		"\trootDir string",
		"\tclients map[string]*Client",
		"}",
		"",
		"// Definition resolves the declaration of the symbol at pos.",
		"func (m *Manager) Definition(ctx context.Context, path string, line, col int) ([]Location, error) {",
		"\tclient, err := m.ensureClient(ctx, path)",
		"\tif err != nil {",
		"\t\treturn nil, fmt.Errorf(\"start lsp: %w\", err)",
		"\t}",
		"\treturn client.Definition(ctx, path, line, col)",
		"}",
		"",
		"// Diagnostics returns cached compiler errors and warnings for path.",
		"func (m *Manager) Diagnostics(ctx context.Context, path string) ([]Diagnostic, error) {",
		"\tunusedHint := \"pending\"",
		"\treturn m.collectDiagnostics(ctx, path, missingArg)",
		"}",
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/workspace/solax/internal/daemon/lsp/manager.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         int64(len(src)),
				Permissions:  "-rw-r--r--",
				Content:      src,
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Diagnostics: []protocol.LSPDiagnostic{
					{
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 25, Character: 40}, End: protocol.LSPPosition{Line: 25, Character: 50}},
						Severity: 1,
						Code:     "UndeclaredName",
						Source:   "gopls",
						Message:  "undefined: missingArg",
					},
					{
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 24, Character: 1}, End: protocol.LSPPosition{Line: 24, Character: 11}},
						Severity: 1,
						Code:     "UnusedVar",
						Source:   "gopls",
						Message:  "unusedHint declared and not used",
					},
					{
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 15, Character: 1}, End: protocol.LSPPosition{Line: 15, Character: 7}},
						Severity: 2,
						Source:   "staticcheck",
						Message:  "consider checking context cancellation",
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/hover"):
			_ = json.NewEncoder(w).Encode(protocol.LSPHoverResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Markdown:  "```go\nfunc (m *Manager) Definition(ctx context.Context, path string, line, col int) ([]Location, error)\n```\n\nResolves the declaration of the symbol at `pos`.",
				Range: &protocol.LSPRange{
					Start: protocol.LSPPosition{Line: 14, Character: 18},
					End:   protocol.LSPPosition{Line: 14, Character: 28},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/references"):
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path:    "/workspace/solax/internal/daemon/lsp/manager.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 14, Character: 18}, End: protocol.LSPPosition{Line: 14, Character: 28}},
						Preview: "func (m *Manager) Definition(ctx context.Context, path string, line, col int) ([]Location, error) {",
					},
					{
						Path:    "/workspace/solax/internal/daemon/supervisor/acp.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 218, Character: 24}, End: protocol.LSPPosition{Line: 218, Character: 34}},
						Preview: "res, err := s.cfg.LSP.Definition(ctx, req)",
					},
					{
						Path:    "/workspace/solax/internal/daemon/lsp/lsp_test.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 112, Character: 19}, End: protocol.LSPPosition{Line: 112, Character: 29}},
						Preview: "locs, err := mgr.Definition(ctx, protocol.LSPPositionRequest{Path: filePath, Line: 10, Character: 4})",
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/symbols"):
			_ = json.NewEncoder(w).Encode(protocol.LSPSymbolsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Symbols: []protocol.LSPDocumentSymbol{
					{
						Name:           "Manager",
						Detail:         "struct",
						Kind:           23,
						Range:          protocol.LSPRange{Start: protocol.LSPPosition{Line: 8, Character: 0}, End: protocol.LSPPosition{Line: 11, Character: 1}},
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 8, Character: 5}, End: protocol.LSPPosition{Line: 8, Character: 12}},
						Children: []protocol.LSPDocumentSymbol{
							{
								Name:           "rootDir",
								Detail:         "string",
								Kind:           8,
								SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 9, Character: 1}, End: protocol.LSPPosition{Line: 9, Character: 8}},
							},
							{
								Name:           "clients",
								Detail:         "map[string]*Client",
								Kind:           8,
								SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 10, Character: 1}, End: protocol.LSPPosition{Line: 10, Character: 8}},
							},
						},
					},
					{
						Name:           "Definition",
						Detail:         "(ctx context.Context, path string, line, col int) ([]Location, error)",
						Kind:           6,
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 14, Character: 18}, End: protocol.LSPPosition{Line: 14, Character: 28}},
					},
					{
						Name:           "Diagnostics",
						Detail:         "(ctx context.Context, path string) ([]Diagnostic, error)",
						Kind:           6,
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 23, Character: 18}, End: protocol.LSPPosition{Line: 23, Character: 29}},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "dev-mac", State: protocol.MachineApproved, Online: true}},
	})

	fileRt := ui.NewRouter(route.FileTab("mch_1", "/workspace/solax/internal/daemon/lsp/manager.go"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	p.jumps.Push(JumpLocation{MachineID: "mch_1", Path: "/workspace/solax/internal/daemon/daemon.go", Line: 42, Col: 1})

	tt := ui.NewTester(func() {
		theme.SyncDark(ui.Current())
		fileRt.View(func(r *ui.Route) { p.FileView(r) })
	}, 1120, 720)
	defer tt.Close()
	tt.SetDark(true)
	tt.Frame()

	waitCode(t, drain, tt, p, "file-main", "collectDiagnostics")
	waitUntil(t, drain, tt, "diagnostics chips visible", func() bool {
		return tt.HasText(locales.FilesDiagErrors(2)) && tt.HasText(locales.FilesDiagWarnings(1))
	})

	if err := tt.Click(locales.FilesOutline()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, drain, tt, "outline modal visible", func() bool {
		return tt.HasText(locales.FilesLspOutline()) && tt.HasText("Diagnostics")
	})
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Frame()

	savePNG := func(envKey string) {
		outPath := os.Getenv(envKey)
		if outPath == "" {
			return
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	if ink := codeViewInkPixels(tt.Image()); ink == 0 {
		t.Fatal("expected non-empty rendered screenshot")
	}
	savePNG("SOLAX_LSP_SCREENSHOT")

	if os.Getenv("SOLAX_LSP_SCREENSHOT_REFS") != "" || os.Getenv("SOLAX_LSP_SCREENSHOT_HOVER") != "" {
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		p.machineID = "mch_1"
		p.root = "/workspace/solax"
		st := focusCodeEditor(t, tt, p, "file-main")
		defOff := strings.Index(src, "Definition(")
		st.Select(defOff, defOff)
		tt.Frame()
		tt.Key(ui.Shift, ui.KeyK)
		waitUntil(t, drain, tt, "hover visible for screenshot", func() bool {
			return tt.HasText("Resolves the declaration")
		})
		savePNG("SOLAX_LSP_SCREENSHOT_HOVER")
		tt.Key(0, ui.KeyEscape)
		tt.Frame()

		focusCodeEditor(t, tt, p, "file-main")
		st.Select(defOff, defOff)
		tt.Frame()
		tt.Key(0, ui.KeyG)
		tt.Key(0, ui.KeyR)
		waitUntil(t, drain, tt, "references visible for screenshot", func() bool {
			return tt.HasText(locales.FilesLspReferences()) && tt.HasText("acp.go")
		})
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		savePNG("SOLAX_LSP_SCREENSHOT_REFS")
	}

	checkFilesClean(t, tt)
}

func TestLSPEdgeCasesMultiDefTildePathAndEmptyNotices(t *testing.T) {
	src := "package main\n\nfunc alpha() {}\nfunc beta() { alpha() }\n"
	var fileReads atomic.Int32
	var mode atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			fileReads.Add(1)
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/home/dev/repo/main.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         int64(len(src)),
				Content:      src,
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{Available: true})
		case strings.HasSuffix(r.URL.Path, "/lsp/definition"):
			switch mode.Load() {
			case 0:
				_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
					Available: true,
					Locations: []protocol.LSPLocation{
						{Path: "/home/dev/repo/main.go", Range: protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 5}}, Preview: "func alpha() {}"},
						{Path: "/home/dev/repo/other.go", Range: protocol.LSPRange{Start: protocol.LSPPosition{Line: 8, Character: 5}}, Preview: "func alpha() {} // alt"},
					},
				})
			case 1:
				_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
					Available: true,
					Locations: []protocol.LSPLocation{
						{Path: "/home/dev/repo/main.go", Range: protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 5}}, Preview: "func alpha() {}"},
					},
				})
			default:
				_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{Available: true})
			}
		case strings.HasSuffix(r.URL.Path, "/lsp/references"):
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{Available: true})
		case strings.HasSuffix(r.URL.Path, "/lsp/symbols"):
			_ = json.NewEncoder(w).Encode(protocol.LSPSymbolsResult{Available: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
	})

	fileRt := ui.NewRouter(route.FileTab("mch_1", "~/repo/main.go"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	tt := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 960, 640)
	defer tt.Close()

	waitCode(t, drain, tt, p, "file-main", "func beta()")
	readsBefore := fileReads.Load()

	st := focusCodeEditor(t, tt, p, "file-main")
	callOff := strings.LastIndex(src, "alpha")
	st.Select(callOff, callOff)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyD)
	waitUntil(t, drain, tt, "definitions picker open", func() bool {
		return tt.HasText(locales.FilesLspDefinitions()) && tt.HasText("other.go") && tt.HasText("func alpha() {} // alt")
	})
	tt.Key(0, ui.KeyEnter)
	waitUntil(t, drain, tt, "same-file normalized jump", func() bool {
		line, col, ok := p.editors.CursorLocation("file-main")
		return ok && line == 3 && col == 6 && !tt.HasText(locales.FilesLspDefinitions())
	})
	if fileReads.Load() != readsBefore {
		t.Fatalf("same-file absolute path jump triggered redundant file read: before=%d after=%d", readsBefore, fileReads.Load())
	}

	mode.Store(1)
	focusCodeEditor(t, tt, p, "file-main")
	st.Select(callOff, callOff)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyD)
	waitUntil(t, drain, tt, "single same-file jump", func() bool {
		line, col, ok := p.editors.CursorLocation("file-main")
		return ok && line == 3 && col == 6
	})
	if fileReads.Load() != readsBefore {
		t.Fatalf("single same-file jump triggered redundant file read: before=%d after=%d", readsBefore, fileReads.Load())
	}

	mode.Store(2)
	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyD)
	waitUntil(t, drain, tt, "no definition notice", func() bool {
		return tt.HasText(locales.FilesLspNoDefinition())
	})
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyR)
	waitUntil(t, drain, tt, "no references notice", func() bool {
		return tt.HasText(locales.FilesLspNoReferences())
	})
	tt.Key(0, ui.KeyG)
	tt.Key(ui.Shift, ui.KeyO)
	waitUntil(t, drain, tt, "no symbols notice", func() bool {
		return tt.HasText(locales.FilesLspNoSymbols())
	})

	checkFilesClean(t, tt)
}

func TestLSPDeclarationFallbackIDEShortcutsAndContextMenu(t *testing.T) {
	src := strings.Join([]string{
		"package main",
		"",
		"func helper() int {",
		"\treturn 42",
		"}",
		"",
		"func main() { _ = helper() }",
		"",
	}, "\n")
	implSrc := "package main\n\nfunc implTarget() {}\n"

	var (
		mu       sync.Mutex
		defReqs  []protocol.LSPPositionRequest
		refReqs  []protocol.LSPPositionRequest
		implReqs []protocol.LSPPositionRequest
		symReqs  []protocol.LSPDocumentRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			var req protocol.FileReadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Path {
			case "~/repo/app.go", "/home/dev/repo/app.go":
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/home/dev/repo/app.go",
					Kind:         "text",
					MimeType:     "text/x-go",
					Size:         int64(len(src)),
					Content:      src,
				})
			case "/home/dev/repo/impl.go":
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/home/dev/repo/impl.go",
					Kind:         "text",
					MimeType:     "text/x-go",
					Size:         int64(len(implSrc)),
					Content:      implSrc,
				})
			default:
				http.NotFound(w, r)
			}
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{Available: true})
		case strings.HasSuffix(r.URL.Path, "/lsp/definition"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			defReqs = append(defReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path: "/home/dev/repo/app.go",
						Range: protocol.LSPRange{
							Start: protocol.LSPPosition{Line: 2, Character: 5},
							End:   protocol.LSPPosition{Line: 2, Character: 11},
						},
						Preview: "func helper() int {",
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/references"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			refReqs = append(refReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path:    "/home/dev/repo/app.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 5}, End: protocol.LSPPosition{Line: 2, Character: 11}},
						Preview: "func helper() int {",
					},
					{
						Path:    "/home/dev/repo/app.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 6, Character: 18}, End: protocol.LSPPosition{Line: 6, Character: 24}},
						Preview: "func main() { _ = helper() }",
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/implementation"):
			var req protocol.LSPPositionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			implReqs = append(implReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPLocationsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Locations: []protocol.LSPLocation{
					{
						Path:    "/home/dev/repo/impl.go",
						Range:   protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 5}, End: protocol.LSPPosition{Line: 2, Character: 15}},
						Preview: "func implTarget() {}",
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/symbols"):
			var req protocol.LSPDocumentRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			symReqs = append(symReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.LSPSymbolsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Symbols: []protocol.LSPDocumentSymbol{
					{
						Name:           "helper",
						Detail:         "() int",
						Kind:           12,
						SelectionRange: protocol.LSPRange{Start: protocol.LSPPosition{Line: 2, Character: 5}, End: protocol.LSPPosition{Line: 2, Character: 11}},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
	})

	fileRt := ui.NewRouter(route.FileTab("mch_1", "~/repo/app.go"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	tt := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 1000, 680)
	defer tt.Close()

	waitCode(t, drain, tt, p, "file-main", "func helper() int")
	declOff := strings.Index(src, "helper()")

	st := focusCodeEditor(t, tt, p, "file-main")
	st.Select(declOff+2, declOff+2)
	tt.Frame()
	tt.Key(0, ui.KeyF12)
	waitUntil(t, drain, tt, "declaration F12 opened references picker", func() bool {
		return tt.HasText(locales.FilesLspReferences()) && tt.HasText("func main() { _ = helper() }")
	})
	tt.Key(0, ui.KeyEscape)
	waitUntil(t, drain, tt, "references picker closed", func() bool {
		return !tt.HasText(locales.FilesLspReferences())
	})
	mu.Lock()
	if len(defReqs) != 1 || len(refReqs) != 1 {
		t.Fatalf("after decl F12: defReqs=%d refReqs=%d, want 1 and 1", len(defReqs), len(refReqs))
	}
	mu.Unlock()

	p.vimMode.Set(false)
	tt.Frame()

	focusCodeEditor(t, tt, p, "file-main")
	st.Select(declOff, declOff)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyF12)
	waitUntil(t, drain, tt, "Shift+F12 opened references picker", func() bool {
		return tt.HasText(locales.FilesLspReferences())
	})
	tt.Key(0, ui.KeyEscape)
	waitUntil(t, drain, tt, "references closed after Shift+F12", func() bool {
		return !tt.HasText(locales.FilesLspReferences())
	})

	focusCodeEditor(t, tt, p, "file-main")
	tt.Key(ui.Cmd|ui.Shift, ui.KeyO)
	waitUntil(t, drain, tt, "Cmd+Shift+O opened outline", func() bool {
		return tt.HasText(locales.FilesLspOutline()) && tt.HasText("helper")
	})
	tt.Key(0, ui.KeyEscape)
	waitUntil(t, drain, tt, "outline closed after Cmd+Shift+O", func() bool {
		return !tt.HasText(locales.FilesLspOutline())
	})

	focusCodeEditor(t, tt, p, "file-main")
	st.Select(declOff, declOff)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF12)
	waitCode(t, drain, tt, p, "file-main", "func implTarget()")
	if err := tt.Click(locales.FilesJumpBack()); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, tt, p, "file-main", "func helper() int")

	st = focusCodeEditor(t, tt, p, "file-main")
	st.Select(declOff, declOff)
	tt.Frame()
	var edBounds ui.Rect
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField && a.ReadOnly {
			edBounds = a.Bounds
			break
		}
	}
	tt.RightClickAt(ui.Point{X: edBounds.X + 80, Y: edBounds.Y + 40})
	tt.Frame()
	menuItems := tt.Menu()
	for _, want := range []string{
		locales.FilesLspFindReferences(),
		locales.FilesLspGoToImplementation(),
		locales.FilesLspShowHover(),
		locales.FilesLspOutline(),
	} {
		found := false
		for _, item := range menuItems {
			if strings.Contains(item, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("context menu missing %q; got %q", want, menuItems)
		}
	}
	if err := tt.ChooseMenuItem(locales.FilesLspFindReferences()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, drain, tt, "context menu opened references picker", func() bool {
		return tt.HasText(locales.FilesLspReferences()) && tt.HasText("func main() { _ = helper() }")
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	mu.Lock()
	if len(refReqs) != 3 || len(implReqs) != 1 || len(symReqs) != 1 {
		t.Fatalf("counts: ref=%d impl=%d sym=%d, want 3, 1, 1", len(refReqs), len(implReqs), len(symReqs))
	}
	mu.Unlock()

	checkFilesClean(t, tt)
}
