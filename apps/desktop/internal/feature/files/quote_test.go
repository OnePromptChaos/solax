package files

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestExtractCodeQuoteRelPathAndLanguage(t *testing.T) {
	src := strings.Join([]string{
		"package main",
		"",
		"func alpha() int {",
		"\treturn 1",
		"}",
		"",
		"func beta() int { return 2 }",
		"",
	}, "\n")
	st := &editor.State{Buffer: editor.NewBuffer(src), ReadOnly: true}

	// 1. Multi-line mid-line selection (lines 3..5).
	start := strings.Index(src, "func alpha")
	end := strings.Index(src, "}") + 1
	st.Select(start, end)
	q, ok := extractCodeQuote(st, "mch_1", "/Users/dev/codes/solax/apps/desktop/main.go", "apps/desktop/main.go")
	if !ok {
		t.Fatal("expected quote for multi-line selection")
	}
	if q.StartLine != 3 || q.EndLine != 5 || q.Language != "go" || q.RelPath != "apps/desktop/main.go" {
		t.Fatalf("multi-line quote = %+v", q)
	}
	if q.Text != "func alpha() int {\n\treturn 1\n}" {
		t.Fatalf("multi-line text = %q", q.Text)
	}

	// 2. Linewise selection ending right after '\n' on line 5 must clamp EndLine to 5 (not 6)
	// and strip the lone trailing newline.
	st.Select(start, end+1) // includes '\n' after '}'
	q, ok = extractCodeQuote(st, "mch_1", "~/codes/solax/apps/desktop/main.go", "apps/desktop/main.go")
	if !ok {
		t.Fatal("expected quote for linewise selection")
	}
	if q.StartLine != 3 || q.EndLine != 5 || strings.HasSuffix(q.Text, "\n") {
		t.Fatalf("linewise clamped quote = %+v (text=%q)", q, q.Text)
	}

	// 3. Single-line linewise selection ending with '\n' clamps to StartLine == EndLine.
	line7Start := strings.Index(src, "func beta")
	line7End := line7Start + len("func beta() int { return 2 }\n")
	st.Select(line7Start, line7End)
	q, ok = extractCodeQuote(st, "mch_1", "/repo/main.go", "main.go")
	if !ok || q.StartLine != 7 || q.EndLine != 7 || q.Text != "func beta() int { return 2 }" {
		t.Fatalf("single linewise quote = %+v ok=%v", q, ok)
	}

	// 4. Empty selection (caret only) captures the active cursor line.
	st.Select(line7Start+5, line7Start+5)
	q, ok = extractCodeQuote(st, "mch_1", "/repo/main.go", "main.go")
	if !ok || q.StartLine != 7 || q.EndLine != 7 || q.Text != "func beta() int { return 2 }" {
		t.Fatalf("caret fallback quote = %+v ok=%v", q, ok)
	}

	// 5. Relative path normalization across exact, ~/, /Users/, and /home/ spellings.
	relCases := []struct {
		root, file, want string
	}{
		{"/repo", "/repo/pkg/client/lsp.go", "pkg/client/lsp.go"},
		{"~/codes/solax", "~/codes/solax/apps/desktop/main.go", "apps/desktop/main.go"},
		{"~/codes/solax", "/Users/austie/codes/solax/apps/desktop/main.go", "apps/desktop/main.go"},
		{"/home/dev/solax", "~/solax/internal/server/server.go", "internal/server/server.go"},
		{"~/codes/solax", "/tmp/scratch.txt", "/tmp/scratch.txt"},
		{"", "/repo/main.go", "/repo/main.go"},
	}
	for _, tc := range relCases {
		if got := quoteRelativePath(tc.root, tc.file); got != tc.want {
			t.Errorf("quoteRelativePath(%q, %q) = %q, want %q", tc.root, tc.file, got, tc.want)
		}
	}

	// 6. Language mapping.
	langCases := map[string]string{
		"main.go":       "go",
		"index.ts":      "ts",
		"App.tsx":       "tsx",
		"util.mjs":      "js",
		"script.py":     "py",
		"lib.rs":        "rust",
		"core.cpp":      "cpp",
		"config.yaml":   "yaml",
		"README.md":     "md",
		"run.sh":        "sh",
		"schema.sql":    "sql",
		"Cargo.toml":    "toml",
		"Dockerfile":    "dockerfile",
		"Makefile":      "makefile",
		"unknown.plain": "",
	}
	for fp, want := range langCases {
		if got := codeFenceLanguage("/repo/" + fp); got != want {
			t.Errorf("codeFenceLanguage(%q) = %q, want %q", fp, got, want)
		}
	}
}

func TestCodeQuoteCandidateOrderingAndFiltering(t *testing.T) {
	now := time.Now()
	proj := protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "~/codes/solax", Online: true}
	otherProj := protocol.Project{ID: "prj_2", Name: "other", MachineID: "mch_1", Path: "~/codes/other", Online: true}

	rem, _ := newTestRemote(t, remote.Snapshot{
		Projects: []protocol.Project{proj, otherProj},
		Tasks: []protocol.Task{
			// Newer UpdatedAt than tsk_recent, but NOT the most recently opened superchat.
			{ID: "tsk_newer", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, Title: "Newer session", State: protocol.TaskDone, UpdatedAt: now.Add(-1 * time.Minute)},
			// Older UpdatedAt, but IS the most recently opened superchat -> MUST be index 0!
			{ID: "tsk_recent", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetBot, Bot: "coder", Title: "Recent superchat", State: protocol.TaskRunning, UpdatedAt: now.Add(-10 * time.Minute)},
			// Oldest eligible session.
			{ID: "tsk_older", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, Title: "Older session", State: protocol.TaskDone, UpdatedAt: now.Add(-30 * time.Minute)},
			// Child delegated task -> must be filtered out.
			{ID: "tsk_child", ProjectID: "prj_1", RequestedBy: "delegate", ParentSessionID: "task/tsk_recent", Title: "Worker child", State: protocol.TaskRunning, UpdatedAt: now},
			// Cancelled session -> must be filtered out.
			{ID: "tsk_cancelled", ProjectID: "prj_1", RequestedBy: "human", Title: "Cancelled session", State: protocol.TaskCancelled, UpdatedAt: now},
			// Workflow task -> must be filtered out.
			{ID: "tsk_wf", ProjectID: "prj_1", RequestedBy: "workflow", WorkflowID: "wfl_1", Title: "Workflow step", State: protocol.TaskDone, UpdatedAt: now},
			// Another project's session -> excluded when file belongs to prj_1.
			{ID: "tsk_other", ProjectID: "prj_2", RequestedBy: "human", Title: "Other project chat", State: protocol.TaskDone, UpdatedAt: now},
		},
	})

	p := New(rem, nil, nil, nil)
	p.SetCodeQuoteHost(CodeQuoteHost{
		ProjectForFile:     func(m, fp string) (protocol.Project, bool) { return proj, true },
		RecentSuperchat:    func(pid string) string { return "tsk_recent" },
		AttachToTask:       func(string, widget.CodeQuote, bool) {},
		AttachToNewSession: func(string, widget.CodeQuote, bool) {},
	})

	targets := p.buildCodeQuoteTargets(codeQuotePickerState{
		open:       true,
		project:    proj,
		hasProject: true,
	}, "")
	if len(targets) != 4 {
		t.Fatalf("len(targets) = %d, want 4: %+v", len(targets), targets)
	}
	if targets[0].taskID != "tsk_recent" || !targets[0].isRecent {
		t.Fatalf("targets[0] = %+v, want tsk_recent with isRecent=true", targets[0])
	}
	if targets[1].taskID != "tsk_newer" || targets[1].isRecent {
		t.Fatalf("targets[1] = %+v, want tsk_newer", targets[1])
	}
	if targets[2].taskID != "tsk_older" {
		t.Fatalf("targets[2] = %+v, want tsk_older", targets[2])
	}
	if !targets[3].isNew || targets[3].projectID != "prj_1" || targets[3].title != locales.ProjectSessionHere("solax") {
		t.Fatalf("targets[3] = %+v, want New session in solax", targets[3])
	}

	// File outside any project falls back to all promptable project sessions + global recent.
	p.quoteHost.RecentSuperchat = func(pid string) string {
		if pid == "" {
			return "tsk_other"
		}
		return ""
	}
	globalTargets := p.buildCodeQuoteTargets(codeQuotePickerState{open: true, hasProject: false}, "")
	if len(globalTargets) != 5 || globalTargets[0].taskID != "tsk_other" || !globalTargets[0].isRecent || !globalTargets[4].isNew {
		t.Fatalf("global targets = %+v", globalTargets)
	}
}

func TestCodeQuotePickerTriggersAttachStayAndNewSession(t *testing.T) {
	src := strings.Join([]string{
		"package main",
		"",
		"func greet(name string) string {",
		"\treturn \"hello \" + name",
		"}",
		"",
		"func main() {",
		"\tprintln(greet(\"solax\"))",
		"}",
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/Users/dev/codes/solax/cmd/main.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         int64(len(src)),
				Content:      src,
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{Available: false})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Now()
	proj := protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "~/codes/solax", Online: true}
	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "mbp", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{proj},
		Tasks: []protocol.Task{
			{ID: "tsk_newer", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, Title: "Refactor parser", State: protocol.TaskDone, UpdatedAt: now.Add(-1 * time.Minute)},
			{ID: "tsk_recent", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetBot, Bot: "coder", Title: "Audit LSP hover", State: protocol.TaskRunning, UpdatedAt: now.Add(-5 * time.Minute)},
		},
	})

	type attachCall struct {
		isNew    bool
		targetID string
		quote    widget.CodeQuote
		openChat bool
	}
	var calls []attachCall

	fileRt := ui.NewRouter(route.FileTab("mch_1", "~/codes/solax/cmd/main.go"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	p.SetCodeQuoteHost(CodeQuoteHost{
		ProjectForFile: func(machineID, filePath string) (protocol.Project, bool) {
			return proj, true
		},
		RecentSuperchat: func(projectID string) string {
			return "tsk_recent"
		},
		AttachToTask: func(taskID string, q widget.CodeQuote, openChat bool) {
			calls = append(calls, attachCall{targetID: taskID, quote: q, openChat: openChat})
		},
		AttachToNewSession: func(projectID string, q widget.CodeQuote, openChat bool) {
			calls = append(calls, attachCall{isNew: true, targetID: projectID, quote: q, openChat: openChat})
		},
	})

	tt := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 1040, 720)
	defer tt.Close()

	waitCode(t, drain, tt, p, "file-main", "func greet")
	st := focusCodeEditor(t, tt, p, "file-main")
	selStart := strings.Index(src, "func greet")
	selEnd := strings.Index(src, "}") + 1
	st.Select(selStart, selEnd)
	tt.Frame()

	// 1. Cmd+L opens the picker with recent superchat pre-selected; Enter attaches & opens.
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	if !tt.HasText(locales.FilesQuoteAddToChat()) || !tt.HasText("cmd/main.go:3-5") || !tt.HasText(locales.FilesQuoteRecent()) {
		t.Fatalf("Cmd+L did not open quote picker with snippet and Recent chip: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(calls) != 1 || calls[0].isNew || calls[0].targetID != "tsk_recent" || !calls[0].openChat {
		t.Fatalf("Enter call = %+v, want tsk_recent openChat=true", calls)
	}
	if calls[0].quote.StartLine != 3 || calls[0].quote.EndLine != 5 || calls[0].quote.RelPath != "cmd/main.go" || calls[0].quote.Language != "go" {
		t.Fatalf("attached quote = %+v", calls[0].quote)
	}
	if tt.HasText(locales.FilesQuoteFilterPlaceholder()) {
		t.Fatal("picker stayed open after Enter")
	}

	// 2. Works with Vim mode disabled too: Cmd+L -> Down -> Enter picks second superchat.
	p.vimMode.Set(false)
	tt.Frame()
	focusCodeEditor(t, tt, p, "file-main")
	st.Select(selStart, selEnd)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(calls) != 2 || calls[1].targetID != "tsk_newer" || !calls[1].openChat {
		t.Fatalf("Down+Enter call = %+v, want tsk_newer openChat=true", calls)
	}

	// 3. Header "Add to chat" button opens picker; Shift+Enter attaches with openChat=false
	// and shows a confirmation notice.
	if err := tt.Click(locales.FilesQuoteAddToChat()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.FilesQuoteFilterPlaceholder()) {
		t.Fatalf("header button did not open quote picker: %q", tt.Texts())
	}
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Frame()
	if len(calls) != 3 || calls[2].targetID != "tsk_recent" || calls[2].openChat {
		t.Fatalf("Shift+Enter call = %+v, want tsk_recent openChat=false", calls)
	}
	wantNotice := locales.FilesQuoteAddedTo("main.go:3-5", "Audit LSP hover")
	if !tt.HasText(wantNotice) {
		t.Fatalf("missing confirmation notice %q in %q", wantNotice, tt.Texts())
	}

	// 4. Right-click context menu lists "Add to chat" and selecting "+ New session" invokes AttachToNewSession.
	focusCodeEditor(t, tt, p, "file-main")
	var edBounds ui.Rect
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField && a.ReadOnly {
			edBounds = a.Bounds
			break
		}
	}
	tt.RightClickAt(ui.Point{X: edBounds.X + 80, Y: edBounds.Y + 40})
	tt.Frame()
	if err := tt.ChooseMenuItem(locales.FilesQuoteAddToChat()); err != nil {
		t.Fatalf("context menu missing Add to chat: %v (menu=%q)", err, tt.Menu())
	}
	tt.Frame()
	tt.Type("new")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(calls) != 4 || !calls[3].isNew || calls[3].targetID != "prj_1" || !calls[3].openChat {
		t.Fatalf("new session attach call = %+v, want isNew=true prj_1 openChat=true", calls)
	}

	// 5. Escape dismisses picker cleanly.
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText(locales.FilesQuoteFilterPlaceholder()) {
		t.Fatal("Escape did not close quote picker")
	}

	checkFilesClean(t, tt)
}

func TestCodeQuotePickerVisualSnapshot(t *testing.T) {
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
		"// Definition resolves the declaration of the symbol at pos.",
		"func (m *Manager) Definition(ctx context.Context, path string, line, col int) ([]Location, error) {",
		"\tclient, err := m.ensureClient(ctx, path)",
		"\tif err != nil {",
		"\t\treturn nil, fmt.Errorf(\"start lsp: %w\", err)",
		"\t}",
		"\treturn client.Definition(ctx, path, line, col)",
		"}",
		"",
		"// References returns all references to the symbol at pos.",
		"func (m *Manager) References(ctx context.Context, path string, line, col int) ([]Location, error) {",
		"\tclient, err := m.ensureClient(ctx, path)",
		"\tif err != nil {",
		"\t\treturn nil, err",
		"\t}",
		"\treturn client.References(ctx, path, line, col)",
		"}",
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/Users/austie/codes/solax/internal/daemon/lsp/manager.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         int64(len(src)),
				Permissions:  "-rw-r--r--",
				Content:      src,
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{Available: true, Language: "go", Server: "gopls"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Now()
	proj := protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "~/codes/solax", Online: true}
	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "dev-mac", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{proj},
		Tasks: []protocol.Task{
			{ID: "tsk_1", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, Title: "Phase 2 remote LSP integration", State: protocol.TaskRunning, UpdatedAt: now.Add(-3 * time.Minute)},
			{ID: "tsk_2", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetBot, Bot: "reviewer", Title: "Review daemon PATH fallback", State: protocol.TaskDone, UpdatedAt: now.Add(-1 * time.Minute)},
			{ID: "tsk_3", ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, Title: "Desktop file viewer polish", State: protocol.TaskDone, UpdatedAt: now.Add(-25 * time.Minute)},
		},
	})

	fileRt := ui.NewRouter(route.FileTab("mch_1", "~/codes/solax/internal/daemon/lsp/manager.go"))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	p.SetCodeQuoteHost(CodeQuoteHost{
		ProjectForFile:     func(string, string) (protocol.Project, bool) { return proj, true },
		RecentSuperchat:    func(string) string { return "tsk_1" },
		AttachToTask:       func(string, widget.CodeQuote, bool) {},
		AttachToNewSession: func(string, widget.CodeQuote, bool) {},
	})

	tt := ui.NewTester(func() {
		theme.SyncDark(ui.Current())
		fileRt.View(func(r *ui.Route) { p.FileView(r) })
	}, 1120, 720)
	defer tt.Close()
	tt.SetDark(true)
	tt.Frame()

	waitCode(t, drain, tt, p, "file-main", "func (m *Manager) Definition")
	st := focusCodeEditor(t, tt, p, "file-main")
	selStart := strings.Index(src, "func (m *Manager) Definition")
	selEnd := strings.Index(src, "\treturn client.Definition(ctx, path, line, col)\n}") + len("\treturn client.Definition(ctx, path, line, col)\n}")
	st.Select(selStart, selEnd)
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	if !tt.HasText("internal/daemon/lsp/manager.go:9-15") || !tt.HasText(locales.FilesQuoteRecent()) {
		t.Fatalf("quote picker visual snapshot missing expected text: %q", tt.Texts())
	}

	img := tt.Image()
	if ink := codeViewInkPixels(img); ink == 0 {
		t.Fatal("expected non-empty rendered screenshot")
	}
	if outPath := os.Getenv("SOLAX_QUOTE_SCREENSHOT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	checkFilesClean(t, tt)
}
