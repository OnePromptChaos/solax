package files

import (
	"fmt"
	"image"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

func codeViewInkPixels(img *image.RGBA) int {
	b := img.Bounds()
	bg := img.RGBAAt(b.Max.X-2, b.Max.Y-2)
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				n++
			}
		}
	}
	return n
}

func TestCodeViewReadOnlyGoAndSelection(t *testing.T) {
	const src = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello solax\")\n}\n"

	host := NewCodeViewHost()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			host.View(func() CodeViewSpec {
				return CodeViewSpec{
					Key:      "main",
					FilePath: "/repo/cmd/main.go",
					Content:  src,
				}
			})
		})
	}, 800, 480)
	defer tt.Close()

	tt.Frame()
	tt.Frame()

	st := host.State("main")
	if st == nil || st.Buffer == nil {
		t.Fatal("expected cached editor.State and Buffer for key \"main\"")
	}
	if !st.ReadOnly {
		t.Fatal("expected code view editor to be read-only")
	}
	lang := st.Buffer.Language()
	if lang == nil || lang.Name != "Go" {
		t.Fatalf("detected language = %v, want Go", lang)
	}
	if got := st.Buffer.String(); got != src {
		t.Fatalf("buffer content mismatch: got %q, want %q", got, src)
	}
	if ink := codeViewInkPixels(tt.Image()); ink == 0 {
		t.Fatal("expected code view to paint visible pixels")
	}
	first, last := st.VisibleLines()
	if first != 0 || last < 4 {
		t.Fatalf("visible lines = (%d, %d), want range starting at 0 covering source", first, last)
	}

	// Verify content is selectable.
	st.Run(editor.SelectAll)
	tt.Frame()
	if got := st.SelectedText(); got != src {
		t.Fatalf("SelectedText() = %q, want %q", got, src)
	}

	// Focus the editor and try typing and deleting; read-only buffer must not change.
	tt.ClickAt(ui.Point{X: 140, Y: 30})
	tt.Frame()
	tt.Type("SHOULD_NOT_EDIT")
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if got := st.Buffer.String(); got != src {
		t.Fatalf("read-only buffer changed after typing: got %q, want %q", got, src)
	}

	checkFilesClean(t, tt)
}

func TestCodeViewJumpToLineColAndUTF8Clamping(t *testing.T) {
	lines := []string{
		"package main",
		"你好世界",
		"a😀b",
		"",
		"final line",
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	for i := 6; i <= 120; i++ {
		fmt.Fprintf(&b, "line_%03d := %d\n", i, i)
	}
	fullContent := b.String()

	contentSig := ui.NewSignal("")
	lineSig := ui.NewSignal(2)
	colSig := ui.NewSignal(3)
	jumpSeqSig := ui.NewSignal(uint64(1))
	wrapSig := ui.NewSignal(false)

	host := NewCodeViewHost()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			host.View(func() CodeViewSpec {
				return CodeViewSpec{
					Key:      "main",
					FilePath: "/repo/utf8.go",
					Content:  contentSig.Get(),
					Wrap:     wrapSig.Get(),
					Line:     lineSig.Get(),
					Col:      colSig.Get(),
					JumpSeq:  jumpSeqSig.Get(),
				}
			})
		})
	}, 720, 320)
	defer tt.Close()

	// Empty content before remote file finishes loading must not consume the jump.
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 1 || gotCol != 1 {
		t.Fatalf("empty buffer CursorLocation = (%d, %d, %v), want (1, 1, true)", gotLine, gotCol, ok)
	}

	// Content arrives: pending jump to line 2 ("你好世界"), col 3 -> byte col 6.
	contentSig.Set(fullContent)
	tt.Frame()
	st := host.State("main")
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 2 || gotCol != 3 {
		t.Fatalf("after async load CursorLocation = (%d, %d, %v), want (2, 3, true)", gotLine, gotCol, ok)
	}
	if pos := st.CursorPos(); pos.Line != 1 || pos.Col != 6 {
		t.Fatalf("raw UTF-8 CursorPos = %+v, want {Line:1 Col:6}", pos)
	}

	// Jump to 4-byte emoji line ("a😀b"), col 3 ('b' at byte offset 5).
	lineSig.Set(3)
	colSig.Set(3)
	jumpSeqSig.Set(2)
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 3 || gotCol != 3 {
		t.Fatalf("emoji line CursorLocation = (%d, %d, %v), want (3, 3, true)", gotLine, gotCol, ok)
	}
	if pos := st.CursorPos(); pos.Line != 2 || pos.Col != 5 {
		t.Fatalf("raw emoji CursorPos = %+v, want {Line:2 Col:5}", pos)
	}

	// Jump with col <= 0 clamps to start of line (1-based col 1).
	lineSig.Set(2)
	colSig.Set(0)
	jumpSeqSig.Set(3)
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 2 || gotCol != 1 {
		t.Fatalf("col=0 CursorLocation = (%d, %d, %v), want (2, 1, true)", gotLine, gotCol, ok)
	}

	// Jump to empty line with large column clamps safely to col 1.
	lineSig.Set(4)
	colSig.Set(50)
	jumpSeqSig.Set(4)
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 4 || gotCol != 1 {
		t.Fatalf("empty line CursorLocation = (%d, %d, %v), want (4, 1, true)", gotLine, gotCol, ok)
	}

	// Out-of-bounds line and column clamp cleanly without panicking.
	lineSig.Set(9999)
	colSig.Set(9999)
	jumpSeqSig.Set(5)
	tt.Frame()
	wantLastLine := st.Buffer.LineCount()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != wantLastLine || gotCol != 1 {
		t.Fatalf("clamped EOF CursorLocation = (%d, %d, %v), want (%d, 1, true)", gotLine, gotCol, ok, wantLastLine)
	}

	// Jump to deep line scrolls viewport so the target line is visible.
	lineSig.Set(80)
	colSig.Set(5)
	jumpSeqSig.Set(6)
	tt.Frame()
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 80 || gotCol != 5 {
		t.Fatalf("deep line CursorLocation = (%d, %d, %v), want (80, 5, true)", gotLine, gotCol, ok)
	}
	if st.ScrollY() <= 0 {
		t.Fatalf("expected ScrollY > 0 after jumping to line 80, got %v", st.ScrollY())
	}
	first, last := st.VisibleLines()
	if 79 < first || 79 > last {
		t.Fatalf("line index 79 not in visible range [%d, %d]", first, last)
	}

	// Moving caret manually and toggling Wrap must NOT snap back to JumpSeq 6.
	st.GoTo(editor.Pos{Line: 0, Col: 2})
	tt.Frame()
	wrapSig.Set(true)
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 1 || gotCol != 3 {
		t.Fatalf("wrap toggle overwrote manual caret: got (%d, %d, %v), want (1, 3, true)", gotLine, gotCol, ok)
	}

	// Incrementing JumpSeq with the same (Line, Col) re-executes the jump.
	jumpSeqSig.Set(7)
	tt.Frame()
	if gotLine, gotCol, ok := host.CursorLocation("main"); !ok || gotLine != 80 || gotCol != 5 {
		t.Fatalf("repeated JumpSeq CursorLocation = (%d, %d, %v), want (80, 5, true)", gotLine, gotCol, ok)
	}

	checkFilesClean(t, tt)
}

func TestCodeViewFileSwitchWrapVimThemeFontAndReset(t *testing.T) {
	t.Cleanup(func() {
		theme.Set(theme.Default)
		theme.SetFontSize(theme.DefaultFontSize)
	})
	theme.Set(theme.GitHub)
	theme.SetFontSize(theme.DefaultFontSize)

	filePathSig := ui.NewSignal("/repo/app.go")
	contentSig := ui.NewSignal("package app\nfunc Run() {}\n")
	wrapSig := ui.NewSignal(false)
	vimSig := ui.NewSignal(false)

	host := NewCodeViewHost()
	if _, _, ok := host.CursorLocation("missing"); ok {
		t.Fatal("expected ok=false for nonexistent pane key")
	}

	var ctx *ui.Context
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			host.View(func() CodeViewSpec {
				return CodeViewSpec{
					Key:      "main",
					FilePath: filePathSig.Get(),
					Content:  contentSig.Get(),
					Wrap:     wrapSig.Get(),
					VimMode:  vimSig.Get(),
				}
			})
			host.View(func() CodeViewSpec {
				return CodeViewSpec{
					Key:      "diff-side",
					FilePath: "/repo/side.ts",
					Content:  "export const ok = true;\n",
				}
			})
		})
	}, 960, 480)
	defer tt.Close()

	tt.Frame()
	st := host.State("main")
	sideSt := host.State("diff-side")
	if st == nil || sideSt == nil || st == sideSt {
		t.Fatalf("expected distinct cached states for main and diff-side panes")
	}
	if st.Buffer.Language() == nil || st.Buffer.Language().Name != "Go" {
		t.Fatalf("initial language = %v, want Go", st.Buffer.Language())
	}
	if st.SoftWrap || st.CursorShape != editor.CursorBar || st.NoInputMethod {
		t.Fatalf("unexpected initial options: wrap=%v cursor=%v noIME=%v", st.SoftWrap, st.CursorShape, st.NoInputMethod)
	}
	if st.Font.Size != 11 {
		t.Fatalf("initial font size = %v, want 11", st.Font.Size)
	}

	// Toggle wrap and Vim mode.
	wrapSig.Set(true)
	vimSig.Set(true)
	tt.Frame()
	if !st.SoftWrap || st.CursorShape != editor.CursorBlock || !st.NoInputMethod {
		t.Fatalf("after toggles: wrap=%v cursor=%v noIME=%v", st.SoftWrap, st.CursorShape, st.NoInputMethod)
	}

	// Append content for the same file path (Load More path uses buf.Reset).
	sameBuf := st.Buffer
	contentSig.Set("package app\nfunc Run() {}\nfunc More() {}\n")
	tt.Frame()
	if st.Buffer != sameBuf {
		t.Fatal("expected same Buffer instance to be reset when FilePath is unchanged")
	}
	if !strings.Contains(st.Buffer.String(), "More()") {
		t.Fatalf("buffer did not update on content change: %q", st.Buffer.String())
	}

	// Switch FilePath to an extensionless Python script detected by shebang.
	filePathSig.Set("/repo/bin/tool")
	contentSig.Set("#!/usr/bin/env python3\nprint('hello')\n")
	tt.Frame()
	if st.Buffer == sameBuf {
		t.Fatal("expected new Buffer instance when FilePath changes")
	}
	if lang := st.Buffer.Language(); lang == nil || lang.Name != "Python" {
		t.Fatalf("shebang language = %v, want Python", lang)
	}

	// Switch Solax theme and font size.
	ghTheme := st.Theme
	theme.Set(theme.VSCode)
	theme.SetFontSize(16)
	tt.Frame()
	if st.Theme == nil || st.Theme == ghTheme {
		t.Fatal("expected editor.Theme pointer to update on theme.Set(theme.VSCode)")
	}
	if st.Theme.Cursor != s.Hex("#0069cc") {
		t.Fatalf("VS Code Light cursor = %v, want #0069cc", st.Theme.Cursor)
	}
	if st.Font.Size != 15 {
		t.Fatalf("font size after BaseFontSize=16 = %v, want 15", st.Font.Size)
	}

	// Switch window appearance to dark mode and back to GitHub Dark.
	ctx.SetTheme(ui.DarkTheme())
	tt.Frame()
	if st.Theme.Background != s.Hex("#121314") {
		t.Fatalf("VS Code Dark background = %v, want #121314", st.Theme.Background)
	}
	theme.Set(theme.GitHub)
	tt.Frame()
	if st.Theme.Background != s.Hex("#0d1117") {
		t.Fatalf("GitHub Dark background = %v, want #0d1117", st.Theme.Background)
	}

	// Reset clears cached panes and remounts with fresh editor.State instances.
	oldState := st
	host.Reset()
	tt.Frame()
	newState := host.State("main")
	if newState == nil || newState == oldState {
		t.Fatal("expected Reset() to replace cached editor.State with a fresh instance")
	}
	if !strings.Contains(newState.Buffer.String(), "print('hello')") {
		t.Fatalf("remounted buffer after Reset() = %q", newState.Buffer.String())
	}

	checkFilesClean(t, tt)
}

func TestCodeViewCallbacksLSPAndVimInput(t *testing.T) {
	const src = "package main\n\nfunc target() {}\nfunc call() { target() }\n"

	var (
		inputEvents []editor.InputEvent
		defState    *editor.State
		defOffset   = -1
		hoverState  *editor.State
		hoverReq    editor.HoverRequest
		hoverCalled bool
	)

	callbacksSig := ui.NewSignalFunc(CodeViewCallbacks{
		OnInput: func(ev editor.InputEvent) bool {
			if ev.Kind == editor.InputKeyDown && ev.Key == ui.KeyJ && ev.Mods == 0 {
				inputEvents = append(inputEvents, ev)
				return true
			}
			return false
		},
		OnDefinition: func(st *editor.State, offset int) {
			defState = st
			defOffset = offset
		},
		OnHover: func(st *editor.State, req editor.HoverRequest) {
			hoverCalled = true
			hoverState = st
			hoverReq = req
			st.ShowHover(req.Offset, req.Offset+6, "func target()", nil)
		},
	}, nil)

	host := NewCodeViewHost()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			host.View(func() CodeViewSpec {
				return CodeViewSpec{
					Key:       "main",
					FilePath:  "/repo/lsp.go",
					Content:   src,
					VimMode:   true,
					Callbacks: callbacksSig.Get(),
				}
			})
		})
	}, 800, 480)
	defer tt.Close()

	tt.Frame()
	st := host.State("main")
	if st == nil {
		t.Fatal("missing editor state")
	}

	// Focus editor and verify OnInput intercepts Vim keydown (read-only editors
	// disable text input/IME and route key presses through InputKeyDown).
	tt.ClickAt(ui.Point{X: 160, Y: 30})
	tt.Frame()
	tt.Key(0, ui.KeyJ)
	if len(inputEvents) != 1 || inputEvents[0].Key != ui.KeyJ {
		t.Fatalf("OnInput events = %+v, want single ui.KeyJ InputKeyDown", inputEvents)
	}

	// Move caret onto "target" call and verify OnDefinition via F12 and command.
	wantOff := strings.LastIndex(src, "target")
	st.Select(wantOff, wantOff)
	tt.Frame()
	tt.Key(0, ui.KeyF12)
	if defState != st || defOffset != wantOff {
		t.Fatalf("OnDefinition got (st=%v, offset=%d), want (st=%v, offset=%d)", defState, defOffset, st, wantOff)
	}

	// Verify OnHover via ShowHover command and that ShowHover popup updates cleanly.
	if !st.Run(editor.ShowHover) {
		t.Fatal("expected ShowHover command to succeed when OnHover is wired")
	}
	tt.Frame()
	if !hoverCalled || hoverState != st || hoverReq.Offset != wantOff {
		t.Fatalf("OnHover got (called=%v, st=%v, req=%+v), want offset=%d", hoverCalled, hoverState, hoverReq, wantOff)
	}

	// Verify Phase 2 diagnostics attach directly through the cached editor.State.
	st.SetDiagnostics(st.Buffer.Version(), []editor.Diagnostic{
		{Start: wantOff, End: wantOff + 6, Severity: editor.SeverityWarning, Message: "deprecated symbol", Source: "gopls"},
	})
	tt.Frame()
	if diags := st.Diagnostics(); len(diags) != 1 || diags[0].Message != "deprecated symbol" {
		t.Fatalf("Diagnostics() = %+v, want 1 warning diagnostic", diags)
	}

	// Clearing callbacks clears the underlying editor.State hooks as well.
	callbacksSig.Set(CodeViewCallbacks{})
	tt.Frame()
	if st.OnInput != nil || st.OnDefinition != nil || st.OnHover != nil || st.ContextMenu != nil {
		t.Fatal("expected nil callbacks to clear underlying editor.State hooks")
	}

	checkFilesClean(t, tt)
}

func TestCodeViewThemePalettes(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })

	for _, name := range theme.Names {
		theme.Set(name)
		for _, base := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
			pal := theme.ForDark(base.Dark)
			ct := codeEditorTheme(pal, base)
			if ct.Background != pal.Card {
				t.Errorf("%s (dark=%t): Background = %v, want %v", name, base.Dark, ct.Background, pal.Card)
			}
			if ct.Text != pal.Text {
				t.Errorf("%s (dark=%t): Text = %v, want %v", name, base.Dark, ct.Text, pal.Text)
			}
			if ct.LineNumber != pal.TextFaint {
				t.Errorf("%s (dark=%t): LineNumber = %v, want %v", name, base.Dark, ct.LineNumber, pal.TextFaint)
			}
			if ct.Selection != pal.RowSelected {
				t.Errorf("%s (dark=%t): Selection = %v, want %v", name, base.Dark, ct.Selection, pal.RowSelected)
			}
			if ct.Cursor != pal.Accent {
				t.Errorf("%s (dark=%t): Cursor = %v, want %v", name, base.Dark, ct.Cursor, pal.Accent)
			}
			if ct.Error != pal.Danger || ct.Warning != pal.Attention {
				t.Errorf("%s (dark=%t): diagnostics = (%v, %v), want (%v, %v)", name, base.Dark, ct.Error, ct.Warning, pal.Danger, pal.Attention)
			}
			if ct.Tokens[editor.TokenKeyword].Color == (s.Color{}) || ct.Tokens[editor.TokenString].Color == (s.Color{}) {
				t.Errorf("%s (dark=%t): missing syntax token colors", name, base.Dark)
			}
		}
	}

	theme.Set(theme.GitHub)
	ghDark := codeEditorTheme(theme.ForDark(true), ui.DarkTheme())
	theme.Set(theme.VSCode)
	vsDark := codeEditorTheme(theme.ForDark(true), ui.DarkTheme())
	if ghDark.Tokens[editor.TokenKeyword].Color == vsDark.Tokens[editor.TokenKeyword].Color {
		t.Error("expected distinct syntax keyword color for GitHub Dark vs VS Code Dark")
	}
}

func TestCodeViewRemountInsideOuterDynamic(t *testing.T) {
	const src = "package main\n\nfunc alpha() {}\nfunc beta() {}\n"
	rev := ui.NewSignal(uint64(0))
	host := NewCodeViewHost()

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Dynamic(func() {
				_ = rev.Get()
				host.View(func() CodeViewSpec {
					return CodeViewSpec{
						Key:      "main",
						FilePath: "/repo/remount.go",
						Content:  src,
					}
				})
			})
		})
	}, 720, 400)
	defer tt.Close()

	tt.Frame()
	tt.Frame()
	st := host.State("main")
	buf := st.Buffer
	if st == nil || buf == nil {
		t.Fatal("missing state or buffer")
	}

	// Move caret to line 3, col 6 ("alpha").
	st.GoTo(editor.Pos{Line: 2, Col: 5})
	tt.Frame()

	// Rebuild outer ui.Dynamic twice and confirm state, buffer, caret, and pixels persist.
	for i := uint64(1); i <= 2; i++ {
		rev.Set(i)
		tt.Frame()
		tt.Frame()
		if host.State("main") != st || host.State("main").Buffer != buf {
			t.Fatalf("run %d: expected cached State and Buffer to be reused across outer Dynamic remount", i)
		}
		if line, col, ok := host.CursorLocation("main"); !ok || line != 3 || col != 6 {
			t.Fatalf("run %d: CursorLocation = (%d, %d, %v), want (3, 6, true)", i, line, col, ok)
		}
		if ink := codeViewInkPixels(tt.Image()); ink == 0 {
			t.Fatalf("run %d: expected non-zero painted ink pixels after remount", i)
		}
	}

	checkFilesClean(t, tt)
}
