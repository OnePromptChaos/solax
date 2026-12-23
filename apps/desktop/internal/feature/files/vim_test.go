package files

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func newVimTestEditor(t *testing.T, content string, actions VimActions) (*ui.Tester, *editor.State, *VimHandler) {
	t.Helper()
	st := &editor.State{
		Buffer:        editor.NewBuffer(content),
		ReadOnly:      true,
		NoInputMethod: true,
		CursorShape:   editor.CursorBlock,
	}
	vim := NewVimHandler(st, actions)
	st.OnInput = vim.Handle

	tt := ui.NewTester(func() {
		ed := editor.View(st).Style(s.Width(s.Fill), s.Height(s.Fill))
		ed.Focus()
	}, 600, 300)
	tt.Frame()
	if !st.Focused() {
		t.Fatal("editor did not receive focus")
	}
	return tt, st, vim
}

func checkVimClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestVimBasicMotionsAndDocumentJumps(t *testing.T) {
	text := "  alpha beta (gamma)\nsecond line\nthird line"
	tt, st, vim := newVimTestEditor(t, text, VimActions{})

	// l moves right, h moves left.
	tt.Key(0, ui.KeyL)
	tt.Key(0, ui.KeyL)
	if got := st.CursorPos(); got != (editor.Pos{Line: 0, Col: 2}) {
		t.Fatalf("after ll = %+v, want line 0 col 2", got)
	}
	tt.Key(0, ui.KeyH)
	if got := st.CursorPos(); got != (editor.Pos{Line: 0, Col: 1}) {
		t.Fatalf("after h = %+v, want line 0 col 1", got)
	}

	// w and b move by word.
	tt.Key(0, ui.KeyW)
	if st.CursorPos().Col <= 1 {
		t.Fatalf("w did not advance cursor: %+v", st.CursorPos())
	}
	afterW := st.CursorPos().Col
	tt.Key(0, ui.KeyB)
	if st.CursorPos().Col >= afterW {
		t.Fatalf("b did not move backward from col %d: %+v", afterW, st.CursorPos())
	}

	// $ goes to line end, 0 / ^ go to line start.
	tt.Key(ui.Shift, ui.Key4)
	if got := st.CursorPos(); got.Line != 0 || got.Col != len("  alpha beta (gamma)") {
		t.Fatalf("after $ = %+v, want line 0 end", got)
	}
	tt.Key(0, ui.Key0)
	if got := st.CursorPos(); got.Line != 0 || got.Col != 2 {
		t.Fatalf("after 0 (smart home) = %+v, want line 0 col 2", got)
	}
	tt.Key(ui.Shift, ui.Key6)
	if got := st.CursorPos(); got.Line != 0 || got.Col != 0 {
		t.Fatalf("after ^ = %+v, want line 0 col 0", got)
	}

	// % jumps between matching brackets.
	openParen := strings.IndexByte(text, '(')
	closeParen := strings.IndexByte(text, ')')
	st.Select(openParen, openParen)
	tt.Frame()
	tt.Key(ui.Shift, ui.Key5)
	if got := st.Cursor(); got != closeParen+1 && got != closeParen {
		t.Fatalf("after %% from %d got offset %d, want around %d", openParen, got, closeParen)
	}

	// j moves down, k moves up.
	st.Select(0, 0)
	tt.Frame()
	tt.Key(0, ui.KeyJ)
	if got := st.CursorPos(); got.Line != 1 {
		t.Fatalf("after j line = %d, want 1", got.Line)
	}
	tt.Key(0, ui.KeyK)
	if got := st.CursorPos(); got.Line != 0 {
		t.Fatalf("after k line = %d, want 0", got.Line)
	}

	// G moves to document end; gg moves to document start.
	tt.Key(ui.Shift, ui.KeyG)
	if got := st.Cursor(); got != st.Buffer.Len() {
		t.Fatalf("after G offset = %d, want %d", got, st.Buffer.Len())
	}

	tt.Key(0, ui.KeyG)
	if got := vim.Pending(); got != "g" {
		t.Fatalf("pending after first g = %q, want %q", got, "g")
	}
	tt.Key(0, ui.KeyG)
	if got := vim.Pending(); got != "" {
		t.Fatalf("pending after gg = %q, want empty", got)
	}
	if got := st.Cursor(); got != 0 {
		t.Fatalf("after gg offset = %d, want 0", got)
	}

	// Escape clears pending prefix.
	tt.Key(0, ui.KeyG)
	if vim.Pending() != "g" {
		t.Fatalf("pending = %q, want g", vim.Pending())
	}
	tt.Key(0, ui.KeyEscape)
	if vim.Pending() != "" {
		t.Fatalf("pending after Escape = %q, want empty", vim.Pending())
	}

	// Read-only text stays unchanged.
	if st.Buffer.String() != text {
		t.Fatalf("buffer was modified: %q", st.Buffer.String())
	}
	checkVimClean(t, tt)
}

func TestVimHalfPageAndFullPageScroll(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&sb, "line %03d content here\n", i)
	}
	tt, st, _ := newVimTestEditor(t, sb.String(), VimActions{})

	first, last := st.VisibleLines()
	half := max(1, (last-first)/2)
	if half < 2 {
		t.Fatalf("unexpected visible line span %d..%d", first, last)
	}

	// Ctrl+d moves down half a page and scrolls.
	tt.Key(ui.Ctrl, ui.KeyD)
	downLine := st.CursorPos().Line
	if downLine != half {
		t.Fatalf("after Ctrl+d line = %d, want %d", downLine, half)
	}
	if st.ScrollY() <= 0 {
		t.Fatalf("after Ctrl+d scrollY = %v, want > 0", st.ScrollY())
	}

	// Second Ctrl+d advances another half page.
	tt.Key(ui.Ctrl, ui.KeyD)
	if got := st.CursorPos().Line; got != 2*half {
		t.Fatalf("after second Ctrl+d line = %d, want %d", got, 2*half)
	}

	// Ctrl+u moves back up half a page.
	tt.Key(ui.Ctrl, ui.KeyU)
	if got := st.CursorPos().Line; got != half {
		t.Fatalf("after Ctrl+u line = %d, want %d", got, half)
	}

	// Ctrl+b moves page up; Ctrl+f moves page down (on macOS where ui.Cmd != ui.Ctrl).
	before := st.CursorPos().Line
	tt.Key(ui.Ctrl, ui.KeyB)
	if got := st.CursorPos().Line; got >= before {
		t.Fatalf("after Ctrl+b line = %d, want < %d", got, before)
	}
	if ui.Cmd != ui.Ctrl {
		before = st.CursorPos().Line
		tt.Key(ui.Ctrl, ui.KeyF)
		if got := st.CursorPos().Line; got <= before {
			t.Fatalf("after Ctrl+f line = %d, want > %d", got, before)
		}
	}
	checkVimClean(t, tt)
}

func TestVimFindAndMatchNavigation(t *testing.T) {
	text := "needle one\nother line\nneedle two\nother line\nneedle three\n"
	tt, st, _ := newVimTestEditor(t, text, VimActions{})

	// / opens Find bar and moves focus into the Find input without hijacking typing.
	tt.Key(0, ui.KeySlash)
	if st.Focused() {
		t.Fatal("Find bar did not take focus after /")
	}
	// Typing j and g inside the Find bar must not trigger Vim motions.
	tt.Key(0, ui.KeyJ)
	tt.Type("j")
	if got := st.FindQuery().Text; !strings.Contains(got, "j") {
		t.Fatalf("typing inside Find bar was hijacked: query=%q", got)
	}
	// Escape closes the Find bar and returns focus to the editor.
	tt.Key(0, ui.KeyEscape)
	if !st.Focused() {
		t.Fatal("editor did not regain focus after closing Find bar")
	}

	// n and N step forward and backward through matches.
	st.Select(0, 0)
	st.SetFindQuery(editor.FindQuery{Text: "needle"})
	tt.Frame()

	firstAt := strings.Index(text, "needle")
	secondAt := strings.Index(text[firstAt+1:], "needle") + firstAt + 1
	thirdAt := strings.Index(text[secondAt+1:], "needle") + secondAt + 1

	tt.Key(0, ui.KeyN)
	if got := st.Selection().Start(); got != firstAt {
		t.Fatalf("first n match start = %d, want %d", got, firstAt)
	}
	tt.Key(0, ui.KeyN)
	if got := st.Selection().Start(); got != secondAt {
		t.Fatalf("second n match start = %d, want %d", got, secondAt)
	}
	tt.Key(0, ui.KeyN)
	if got := st.Selection().Start(); got != thirdAt {
		t.Fatalf("third n match start = %d, want %d", got, thirdAt)
	}
	tt.Key(ui.Shift, ui.KeyN)
	if got := st.Selection().Start(); got != secondAt {
		t.Fatalf("N match start = %d, want %d", got, secondAt)
	}
	checkVimClean(t, tt)
}

func TestVimNavigationCallbacksAndFallbacks(t *testing.T) {
	var (
		defOff, refOff, implOff, hoverOff int
		symbols, jumpBack, jumpForward    int
	)
	defOff, refOff, implOff, hoverOff = -1, -1, -1, -1

	tt, st, vim := newVimTestEditor(t, "package main\nfunc helper() {}\n", VimActions{
		OnDefinition:     func(off int) { defOff = off },
		OnReferences:     func(off int) { refOff = off },
		OnImplementation: func(off int) { implOff = off },
		OnHover:          func(off int) { hoverOff = off },
		OnSymbols:        func() { symbols++ },
		OnJumpBack:       func() { jumpBack++ },
		OnJumpForward:    func() { jumpForward++ },
	})

	st.Select(18, 18)
	tt.Frame()

	// gd
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyD)
	if defOff != 18 {
		t.Fatalf("gd offset = %d, want 18", defOff)
	}

	// gr
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyR)
	if refOff != 18 {
		t.Fatalf("gr offset = %d, want 18", refOff)
	}

	// gi
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyI)
	if implOff != 18 {
		t.Fatalf("gi offset = %d, want 18", implOff)
	}

	// gO (with standalone Shift held in between)
	tt.Key(0, ui.KeyG)
	tt.HoldModifiers(ui.Shift)
	tt.Key(ui.Shift, ui.KeyO)
	tt.HoldModifiers(0)
	if symbols != 1 || vim.Pending() != "" {
		t.Fatalf("gO symbols=%d pending=%q, want 1 and empty", symbols, vim.Pending())
	}

	// K
	tt.Key(ui.Shift, ui.KeyK)
	if hoverOff != 18 {
		t.Fatalf("K offset = %d, want 18", hoverOff)
	}

	// Ctrl+o / Ctrl+i
	tt.Key(ui.Ctrl, ui.KeyO)
	tt.Key(ui.Ctrl, ui.KeyI)
	if jumpBack != 1 || jumpForward != 1 {
		t.Fatalf("jumpBack=%d jumpForward=%d, want 1 and 1", jumpBack, jumpForward)
	}

	// Verify fallback to editor.State.OnDefinition and OnHover when VimActions callbacks are nil.
	var stateDef, stateHover int
	stateDef, stateHover = -1, -1
	tt2, st2, _ := newVimTestEditor(t, "package main\nfunc target() {}\n", VimActions{})
	st2.OnDefinition = func(off int) { stateDef = off }
	st2.OnHover = func(req editor.HoverRequest) { stateHover = req.Offset }
	st2.Refresh()
	st2.Select(18, 18)
	tt2.Frame()

	tt2.Key(0, ui.KeyG)
	tt2.Key(0, ui.KeyD)
	tt2.Key(ui.Shift, ui.KeyK)
	if stateDef != 18 || stateHover != 18 {
		t.Fatalf("fallback stateDef=%d stateHover=%d, want 18 and 18", stateDef, stateHover)
	}
	checkVimClean(t, tt)
	checkVimClean(t, tt2)
}

func TestVimFoldAndCenterCommands(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("func outer() {\n")
	sb.WriteString("\tfirst := 1\n")
	sb.WriteString("\tsecond := 2\n")
	sb.WriteString("}\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&sb, "func fn%02d() {\n\tval := %d\n\t_ = val\n}\n", i, i)
	}
	tt, st, vim := newVimTestEditor(t, sb.String(), VimActions{})

	// za toggles fold at line 0.
	st.Select(0, 0)
	tt.Frame()
	tt.Key(0, ui.KeyZ)
	if vim.Pending() != "z" {
		t.Fatalf("pending after z = %q, want z", vim.Pending())
	}
	tt.Key(0, ui.KeyA)
	if len(st.Folded()) == 0 || st.Folded()[0] != 0 {
		t.Fatalf("za did not fold line 0: folded=%v", st.Folded())
	}

	// zo unfolds line 0, zc folds it again.
	tt.Key(0, ui.KeyZ)
	tt.Key(0, ui.KeyO)
	if len(st.Folded()) != 0 {
		t.Fatalf("zo did not unfold line 0: folded=%v", st.Folded())
	}
	tt.Key(0, ui.KeyZ)
	tt.Key(0, ui.KeyC)
	if len(st.Folded()) == 0 {
		t.Fatalf("zc did not fold line 0: folded=%v", st.Folded())
	}

	// zM folds all, zR unfolds all.
	tt.Key(0, ui.KeyZ)
	tt.Key(ui.Shift, ui.KeyM)
	if len(st.Folded()) < 2 {
		t.Fatalf("zM did not fold multiple blocks: folded=%v", st.Folded())
	}
	tt.Key(0, ui.KeyZ)
	tt.Key(ui.Shift, ui.KeyR)
	if len(st.Folded()) != 0 {
		t.Fatalf("zR did not unfold all: folded=%v", st.Folded())
	}

	// zz scrolls the cursor line toward the center of the viewport.
	targetOff := st.Buffer.Offset(editor.Pos{Line: 120, Col: 0})
	st.Select(targetOff, targetOff)
	st.ScrollTo(118)
	tt.Frame()
	beforeScroll := st.ScrollY()

	tt.Key(0, ui.KeyZ)
	tt.Key(0, ui.KeyZ)
	afterScroll := st.ScrollY()
	if afterScroll >= beforeScroll {
		t.Fatalf("zz did not center line 120: before=%v after=%v", beforeScroll, afterScroll)
	}
	checkVimClean(t, tt)
}

func TestVimCmdShortcutsPassThrough(t *testing.T) {
	tt, st, vim := newVimTestEditor(t, "hello world\nsecond line\n", VimActions{})

	// Cmd+C copies the selection natively.
	st.Select(0, 5)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "hello" {
		t.Fatalf("Cmd+C clipboard = %q, want %q", got, "hello")
	}

	// Cmd+F opens the Find bar natively even if a Vim prefix was pending.
	tt.Key(0, ui.KeyG)
	if vim.Pending() != "g" {
		t.Fatalf("pending = %q, want g", vim.Pending())
	}
	tt.Key(ui.Cmd, ui.KeyF)
	if vim.Pending() != "" {
		t.Fatalf("pending after Cmd+F = %q, want empty", vim.Pending())
	}
	if st.Focused() {
		t.Fatal("Cmd+F did not open and focus Find bar")
	}
	checkVimClean(t, tt)
}
