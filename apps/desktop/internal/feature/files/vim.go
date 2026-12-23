package files

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// VimActions connects code navigation keys to host callbacks.
type VimActions struct {
	OnDefinition     func(offset int)
	OnReferences     func(offset int)
	OnImplementation func(offset int)
	OnHover          func(offset int)
	OnSymbols        func()
	OnJumpBack       func()
	OnJumpForward    func()
}

// VimHandler translates read-only Vim normal-mode keys into editor commands
// and navigation actions.
type VimHandler struct {
	st      *editor.State
	actions VimActions
	pending string
}

// NewVimHandler creates a normal-mode input handler for a read-only editor.
func NewVimHandler(st *editor.State, actions VimActions) *VimHandler {
	return &VimHandler{st: st, actions: actions}
}

// Pending returns the active two-key prefix ("g" or "z"), or empty when idle.
func (v *VimHandler) Pending() string {
	if v == nil {
		return ""
	}
	return v.pending
}

// Handle processes editor input events before default editor handling.
// It returns true when the event is consumed as a Vim command.
func (v *VimHandler) Handle(ev editor.InputEvent) bool {
	if v == nil || v.st == nil {
		return false
	}

	switch ev.Kind {
	case editor.InputPointerDown:
		v.pending = ""
		return false
	case editor.InputPointerMove, editor.InputPointerUp, editor.InputScroll, editor.InputCommand:
		return false
	}

	// Never hijack input while a popup or child bar (such as Find) owns focus.
	if !v.st.Focused() || v.st.PopupShown() {
		v.pending = ""
		return false
	}

	switch ev.Kind {
	case editor.InputKeyDown:
		return v.handleKeyDown(ev)
	case editor.InputText:
		if len(ev.Text) != 1 {
			return false
		}
		ch := rune(ev.Text[0])
		if ch >= utf8.RuneSelf {
			return false
		}
		return v.handleChar(ch)
	default:
		return false
	}
}

func (v *VimHandler) handleKeyDown(ev editor.InputEvent) bool {
	// Ignore standalone modifier key presses so holding Shift between keys
	// (such as g then O, or z then M) preserves the pending prefix.
	if ev.Key == ui.KeyUnknown {
		return false
	}

	// Always pass Command/Super and Alt shortcuts through to the editor and shell.
	if ev.Mods&(ui.Super|ui.Alt) != 0 {
		v.pending = ""
		return false
	}

	if ev.Mods == ui.Ctrl {
		v.pending = ""
		return v.handleCtrl(ev.Key)
	}
	if ev.Mods&ui.Ctrl != 0 {
		v.pending = ""
		return false
	}

	if ev.Key == ui.KeyEscape && ev.Mods == 0 {
		if v.pending != "" {
			v.pending = ""
			return true
		}
		return false
	}

	if ch, ok := keyToVimChar(ev.Key, ev.Mods); ok {
		return v.handleChar(ch)
	}

	if v.pending != "" {
		v.pending = ""
		if isPrintableKey(ev.Key) && (ev.Mods == 0 || ev.Mods == ui.Shift) {
			return true
		}
	}
	return false
}

func (v *VimHandler) handleCtrl(key ui.Key) bool {
	switch key {
	case ui.KeyD:
		v.halfPage(1)
		return true
	case ui.KeyU:
		v.halfPage(-1)
		return true
	case ui.KeyF:
		// On non-macOS platforms where ui.Cmd is Ctrl, leave Ctrl+F for Find.
		if ui.Cmd == ui.Ctrl {
			return false
		}
		v.st.Run(editor.MovePageDown)
		return true
	case ui.KeyB:
		v.st.Run(editor.MovePageUp)
		return true
	case ui.KeyO:
		if v.actions.OnJumpBack != nil {
			v.actions.OnJumpBack()
		}
		return true
	case ui.KeyI:
		if v.actions.OnJumpForward != nil {
			v.actions.OnJumpForward()
		}
		return true
	default:
		return false
	}
}

func (v *VimHandler) handleChar(ch rune) bool {
	if v.pending != "" {
		prefix := v.pending
		v.pending = ""
		return v.handlePrefixed(prefix, ch)
	}

	switch ch {
	case 'h':
		v.st.Run(editor.MoveLeft)
		return true
	case 'j':
		v.st.Run(editor.MoveDown)
		return true
	case 'k':
		v.st.Run(editor.MoveUp)
		return true
	case 'l':
		v.st.Run(editor.MoveRight)
		return true
	case 'w':
		v.st.Run(editor.MoveWordRight)
		return true
	case 'b':
		v.st.Run(editor.MoveWordLeft)
		return true
	case '0', '^':
		v.st.Run(editor.MoveLineStart)
		return true
	case '$':
		v.st.Run(editor.MoveLineEnd)
		return true
	case 'G':
		v.st.Run(editor.MoveDocEnd)
		return true
	case '%':
		v.st.Run(editor.MoveToBracket)
		return true
	case '/':
		v.st.Run(editor.Find)
		return true
	case 'n':
		v.st.Run(editor.FindNext)
		return true
	case 'N':
		v.st.Run(editor.FindPrevious)
		return true
	case 'K':
		if v.actions.OnHover != nil {
			v.actions.OnHover(v.st.Cursor())
		} else {
			v.st.Run(editor.ShowHover)
		}
		return true
	case 'g':
		v.pending = "g"
		return true
	case 'z':
		v.pending = "z"
		return true
	default:
		return false
	}
}

func (v *VimHandler) handlePrefixed(prefix string, ch rune) bool {
	switch prefix {
	case "g":
		switch ch {
		case 'g':
			v.st.Run(editor.MoveDocStart)
		case 'd':
			if v.actions.OnDefinition != nil {
				v.actions.OnDefinition(v.st.Cursor())
			} else {
				v.st.Run(editor.GoToDefinition)
			}
		case 'r':
			if v.actions.OnReferences != nil {
				v.actions.OnReferences(v.st.Cursor())
			}
		case 'i':
			if v.actions.OnImplementation != nil {
				v.actions.OnImplementation(v.st.Cursor())
			}
		case 'O':
			if v.actions.OnSymbols != nil {
				v.actions.OnSymbols()
			}
		}
		return true
	case "z":
		switch ch {
		case 'z':
			v.st.Run(editor.ScrollCursorCenter)
		case 'a':
			v.st.Run(editor.ToggleFold)
		case 'o':
			v.st.Run(editor.Unfold)
		case 'c':
			v.st.Run(editor.Fold)
		case 'M':
			v.st.Run(editor.FoldAll)
		case 'R':
			v.st.Run(editor.UnfoldAll)
		}
		return true
	default:
		return false
	}
}

func (v *VimHandler) halfPage(dir int) {
	if v.st.Buffer == nil || v.st.Buffer.LineCount() == 0 {
		return
	}
	first, last := v.st.VisibleLines()
	vh := v.st.ViewportHeight()
	if vh <= 0 || last <= first {
		if dir > 0 {
			v.st.Run(editor.MovePageDown)
		} else {
			v.st.Run(editor.MovePageUp)
		}
		return
	}

	half := max(1, (last-first)/2)
	cur := v.st.CursorPos()
	maxLine := v.st.Buffer.LineCount() - 1
	targetLine := max(0, min(cur.Line+dir*half, maxLine))
	lineText := v.st.Buffer.Line(targetLine)
	col := clampRuneBoundary(lineText, cur.Col)
	targetOff := v.st.Buffer.Offset(editor.Pos{Line: targetLine, Col: col})

	nextScroll := max(0.0, v.st.ScrollY()+float64(dir)*vh/2)
	v.st.SetScrollY(nextScroll)
	v.st.Select(targetOff, targetOff)
}

func clampRuneBoundary(s string, col int) int {
	if col <= 0 {
		return 0
	}
	if col >= len(s) {
		return len(s)
	}
	for col > 0 && !utf8.RuneStart(s[col]) {
		col--
	}
	return col
}

func keyToVimChar(key ui.Key, mods ui.Modifiers) (rune, bool) {
	switch mods {
	case 0:
		switch key {
		case ui.KeyA:
			return 'a', true
		case ui.KeyB:
			return 'b', true
		case ui.KeyC:
			return 'c', true
		case ui.KeyD:
			return 'd', true
		case ui.KeyG:
			return 'g', true
		case ui.KeyH:
			return 'h', true
		case ui.KeyI:
			return 'i', true
		case ui.KeyJ:
			return 'j', true
		case ui.KeyK:
			return 'k', true
		case ui.KeyL:
			return 'l', true
		case ui.KeyN:
			return 'n', true
		case ui.KeyO:
			return 'o', true
		case ui.KeyR:
			return 'r', true
		case ui.KeyW:
			return 'w', true
		case ui.KeyZ:
			return 'z', true
		case ui.Key0:
			return '0', true
		case ui.KeySlash:
			return '/', true
		}
	case ui.Shift:
		switch key {
		case ui.KeyG:
			return 'G', true
		case ui.KeyK:
			return 'K', true
		case ui.KeyM:
			return 'M', true
		case ui.KeyN:
			return 'N', true
		case ui.KeyO:
			return 'O', true
		case ui.KeyR:
			return 'R', true
		case ui.Key4:
			return '$', true
		case ui.Key5:
			return '%', true
		case ui.Key6:
			return '^', true
		}
	}
	return 0, false
}

func isPrintableKey(key ui.Key) bool {
	switch key {
	case ui.KeySpace, ui.KeyMinus, ui.KeyEqual, ui.KeyComma, ui.KeyPeriod,
		ui.KeySlash, ui.KeySemicolon, ui.KeyQuote, ui.KeyBracketLeft,
		ui.KeyBracketRight, ui.KeyBackslash, ui.KeyBackquote:
		return true
	}
	return (key >= ui.Key0 && key <= ui.Key9) || (key >= ui.KeyA && key <= ui.KeyZ)
}
