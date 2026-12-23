package files

import (
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

const defaultCodeViewKey = "default"

// CodeViewCallbacks groups optional editor and LSP interaction callbacks.
// Phase 1 uses OnInput (for Vim mode) and ContextMenu; Phase 2 connects
// OnDefinition, OnHover, and diagnostics directly through editor.State.
type CodeViewCallbacks struct {
	OnInput      func(ev editor.InputEvent) bool
	OnDefinition func(st *editor.State, offset int)
	OnHover      func(st *editor.State, req editor.HoverRequest)
	ContextMenu  func(m *ui.Menu)
}

// CodeViewSpec configures a read-only native code editor pane.
type CodeViewSpec struct {
	Key       string            // unique pane instance key, e.g. "file-main#1"
	Slot      string            // optional logical slot alias, e.g. "file-main" or "diff-side"
	MachineID string            // remote machine ID so identical paths on different machines reset state
	FilePath  string            // remote file path for syntax language detection
	Content   string            // text content
	Wrap      bool              // soft wrap toggle
	VimMode   bool              // when true, uses block cursor and disables IME
	Line      int               // 1-based target line to jump to (0 = no jump)
	Col       int               // 1-based target column in runes (0 = start of line)
	JumpSeq   uint64            // increments when caller requests an explicit jump
	Callbacks CodeViewCallbacks // optional input, LSP, and context menu hooks
}

// CodeViewHost caches and reuses read-only editor states by pane key across
// frames so scroll position, selection, and syntax state remain stable.
type CodeViewHost struct {
	panes map[string]*codeViewPane
	slots map[string]string
	gen   ui.Signal[uint64]
}

type codeViewPane struct {
	state        *editor.State
	buf          *editor.Buffer
	initialized  bool
	machineID    string
	filePath     string
	content      string
	hasJumped    bool
	lastJumpSeq  uint64
	lastJumpLine int
	lastJumpCol  int
	lastThemePal *theme.Palette
	lastThemeUI  *ui.Theme
}

type codeViewSnapshot struct {
	spec     CodeViewSpec
	pal      *theme.Palette
	uiTheme  *ui.Theme
	fontSize int
}

type codeViewMountKey struct {
	gen uint64
	key string
}

// NewCodeViewHost returns a new CodeViewHost with an empty pane cache.
func NewCodeViewHost() *CodeViewHost {
	return &CodeViewHost{
		panes: map[string]*codeViewPane{},
		slots: map[string]string{},
	}
}

func normalizePaneKey(key string) string {
	if key == "" {
		return defaultCodeViewKey
	}
	return key
}

func (h *CodeViewHost) pane(key string) *codeViewPane {
	key = normalizePaneKey(key)
	if h.panes == nil {
		h.panes = map[string]*codeViewPane{}
	}
	if p, ok := h.panes[key]; ok {
		return p
	}
	buf := editor.NewBuffer("")
	st := &editor.State{
		Buffer:   buf,
		ReadOnly: true,
	}
	p := &codeViewPane{
		state: st,
		buf:   buf,
	}
	h.panes[key] = p
	return p
}

// State returns the cached editor.State for key or logical slot, or nil if no
// pane exists yet.
func (h *CodeViewHost) State(key string) *editor.State {
	if h == nil || h.panes == nil {
		return nil
	}
	norm := normalizePaneKey(key)
	if p := h.panes[norm]; p != nil {
		return p.state
	}
	if mapped, ok := h.slots[norm]; ok {
		if p := h.panes[mapped]; p != nil {
			return p.state
		}
	}
	return nil
}

// Delete removes a single cached pane and any slot alias referencing it.
func (h *CodeViewHost) Delete(key string) {
	if h == nil {
		return
	}
	norm := normalizePaneKey(key)
	delete(h.panes, norm)
	for slot, mapped := range h.slots {
		if mapped == norm {
			delete(h.slots, slot)
		}
	}
}

// CursorLocation returns the 1-based line and rune column of the active caret
// in pane key. It returns ok=false when the pane does not exist.
func (h *CodeViewHost) CursorLocation(key string) (line, col int, ok bool) {
	st := h.State(key)
	if st == nil || st.Buffer == nil {
		return 0, 0, false
	}
	pos := st.CursorPos()
	lineCount := st.Buffer.LineCount()
	if lineCount <= 0 {
		return 1, 1, true
	}
	lineIdx := max(0, min(pos.Line, lineCount-1))
	lineText := st.Buffer.Line(lineIdx)
	byteCol := max(0, min(pos.Col, len(lineText)))
	runeCol := utf8.RuneCountInString(lineText[:byteCol])
	return lineIdx + 1, runeCol + 1, true
}

// Reset drops all cached editor panes so the next render starts with fresh
// buffers, selections, and scroll state (for example, on server switch).
func (h *CodeViewHost) Reset() {
	if h == nil {
		return
	}
	if h.panes != nil {
		clear(h.panes)
	}
	if h.slots != nil {
		clear(h.slots)
	}
	h.gen.Update(func(n uint64) uint64 { return n + 1 })
}

// View renders a read-only native code editor configured by spec inside a
// flexible container. Reactive signals read inside spec are tracked and synced
// into the retained editor.State without remounting the editor.
func (h *CodeViewHost) View(spec func() CodeViewSpec) {
	if h == nil || spec == nil {
		return
	}
	c := ui.Current()

	snap := ui.NewMemoFunc(func() codeViewSnapshot {
		_ = h.gen.Get()
		sp := spec()
		sp.Key = normalizePaneKey(sp.Key)
		uiTheme := c.Theme()
		dark := uiTheme != nil && uiTheme.Dark
		return codeViewSnapshot{
			spec:     sp,
			pal:      theme.ForDark(dark),
			uiTheme:  uiTheme,
			fontSize: theme.BaseFontSize(),
		}
	}, nil)

	// Keep the cached editor.State synced before mount and on every tracked update.
	ui.WatchFunc(snap.Get, func(cur, _ codeViewSnapshot) {
		h.syncPane(cur)
	}, nil)

	mountKey := ui.NewMemo(func() codeViewMountKey {
		return codeViewMountKey{
			gen: h.gen.Get(),
			key: snap.Get().spec.Key,
		}
	})

	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
		ui.DynamicOn(mountKey.Get, func(mk codeViewMountKey) {
			pane := h.pane(mk.key)
			editor.View(pane.state).Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0))
		})
	})
}

func (h *CodeViewHost) syncPane(cur codeViewSnapshot) {
	sp := cur.spec
	pane := h.pane(sp.Key)
	if sp.Slot != "" {
		if h.slots == nil {
			h.slots = map[string]string{}
		}
		h.slots[normalizePaneKey(sp.Slot)] = sp.Key
	}
	st := pane.state

	fileChanged := !pane.initialized || sp.MachineID != pane.machineID || sp.FilePath != pane.filePath
	if fileChanged {
		buf := editor.NewBuffer(sp.Content)
		buf.SetLanguage(editor.LanguageForText(sp.FilePath, sp.Content))
		pane.buf = buf
		pane.machineID = sp.MachineID
		pane.filePath = sp.FilePath
		pane.content = sp.Content
		pane.hasJumped = false
		pane.lastJumpSeq = 0
		pane.lastJumpLine = 0
		pane.lastJumpCol = 0
		pane.initialized = true
		st.Buffer = buf
	} else if sp.Content != pane.content {
		pane.buf.Reset(sp.Content)
		lang := editor.LanguageForText(sp.FilePath, sp.Content)
		if pane.buf.Language() != lang {
			pane.buf.SetLanguage(lang)
		}
		pane.content = sp.Content
	}

	st.ReadOnly = true
	st.SoftWrap = sp.Wrap
	if sp.VimMode {
		st.CursorShape = editor.CursorBlock
		st.NoInputMethod = true
	} else {
		st.CursorShape = editor.CursorBar
		st.NoInputMethod = false
	}

	if sp.FilePath != "" {
		st.Label = baseRemoteName(sp.FilePath)
	} else {
		st.Label = ""
	}

	wantFontSize := codeEditorFontSize(cur.fontSize)
	if st.Font.Size != wantFontSize {
		st.Font = editor.Font{Size: wantFontSize}
	}

	if st.Theme == nil || pane.lastThemePal != cur.pal || pane.lastThemeUI != cur.uiTheme {
		st.Theme = codeEditorTheme(cur.pal, cur.uiTheme)
		pane.lastThemePal = cur.pal
		pane.lastThemeUI = cur.uiTheme
	}

	st.OnInput = sp.Callbacks.OnInput
	if sp.Callbacks.OnDefinition != nil {
		onDef := sp.Callbacks.OnDefinition
		st.OnDefinition = func(offset int) {
			onDef(st, offset)
		}
	} else {
		st.OnDefinition = nil
	}
	if sp.Callbacks.OnHover != nil {
		onHover := sp.Callbacks.OnHover
		st.OnHover = func(req editor.HoverRequest) {
			onHover(st, req)
		}
	} else {
		st.OnHover = nil
	}
	st.ContextMenu = sp.Callbacks.ContextMenu

	shouldJump := false
	if sp.Line > 0 && sp.Content != "" {
		switch {
		case fileChanged || !pane.hasJumped:
			shouldJump = true
		case sp.JumpSeq != 0 && sp.JumpSeq != pane.lastJumpSeq:
			shouldJump = true
		case sp.JumpSeq == 0 && (sp.Line != pane.lastJumpLine || sp.Col != pane.lastJumpCol):
			shouldJump = true
		}
	}

	if shouldJump {
		pos := codeViewPosFor(pane.buf, sp.Line, sp.Col)
		st.GoTo(pos)
		if st.ViewportHeight() > 0 {
			st.Run(editor.ScrollCursorCenter)
			if pos.Col > 0 {
				off := pane.buf.Offset(pos)
				st.Select(off, off)
			}
		}
		pane.hasJumped = true
		pane.lastJumpSeq = sp.JumpSeq
		pane.lastJumpLine = sp.Line
		pane.lastJumpCol = sp.Col
		return
	}

	st.Refresh()
}

func codeEditorFontSize(baseFontSize int) float32 {
	if baseFontSize <= 0 {
		baseFontSize = theme.DefaultFontSize
	}
	return float32(max(11, baseFontSize-1))
}

func codeViewPosFor(buf *editor.Buffer, line, col int) editor.Pos {
	if buf == nil {
		return editor.Pos{}
	}
	lineCount := buf.LineCount()
	if lineCount <= 0 {
		return editor.Pos{}
	}
	targetLine := max(0, min(line-1, lineCount-1))
	lineText := buf.Line(targetLine)
	byteCol := runeColToByteCol(lineText, col-1)
	return editor.Pos{Line: targetLine, Col: byteCol}
}

func runeColToByteCol(line string, runeCol int) int {
	if runeCol <= 0 {
		return 0
	}
	count := 0
	for i := range line {
		if count == runeCol {
			return i
		}
		count++
	}
	return len(line)
}

// codeEditorTheme builds an editor.Theme that aligns with Solax's GitHub and
// VS Code palettes in both light and dark modes.
func codeEditorTheme(pal *theme.Palette, base *ui.Theme) *editor.Theme {
	if base == nil {
		if pal != nil && pal.Dark {
			base = ui.DarkTheme()
		} else {
			base = ui.LightTheme()
		}
	}
	if pal == nil {
		pal = theme.Peek(base)
	}

	uiTheme := theme.UI(base, pal)
	ct := editor.DefaultTheme(uiTheme)
	ct.Background = pal.Card
	ct.Text = pal.Text
	ct.LineNumber = pal.TextFaint
	ct.ActiveLineNumber = pal.Text
	if pal.Dark {
		ct.ActiveLine = pal.Text.Alpha(0.05)
	} else {
		ct.ActiveLine = pal.Text.Alpha(0.035)
	}
	ct.ActiveLineGutter = ct.ActiveLine
	ct.GutterBorder = pal.Divider.Alpha(0.55)
	ct.Selection = pal.RowSelected
	ct.InactiveSelection = pal.RowSelected.Alpha(0.55)
	ct.Cursor = pal.Accent
	ct.StickyBorder = pal.Divider
	ct.IndentGuide = pal.Divider.Alpha(0.55)
	ct.ActiveIndentGuide = pal.TextFaint.Alpha(0.75)
	ct.WrapGuide = pal.Divider.Alpha(0.6)
	ct.Whitespace = pal.TextFaint.Alpha(0.45)
	ct.Error = pal.Danger
	ct.Warning = pal.Attention
	ct.Info = pal.Accent
	ct.Hint = pal.TextFaint
	ct.Added = pal.Success
	ct.Deleted = pal.Danger
	ct.Modified = pal.Accent

	// Apply VS Code syntax token hues when using the VS Code palette; GitHub
	// palettes keep DefaultTheme's Primer Light/Dark syntax token colors.
	isVSCode := pal.Card == s.Hex("#121314") || pal.Chrome == s.Hex("#fafafd")
	if isVSCode {
		tok := func(k editor.TokenKind, hex string) { ct.Tokens[k].Color = s.Hex(hex) }
		if pal.Dark {
			tok(editor.TokenKeyword, "#569cd6")
			tok(editor.TokenOperator, "#d4d4d4")
			tok(editor.TokenType, "#4ec9b0")
			tok(editor.TokenFunction, "#dcdcaa")
			tok(editor.TokenMeta, "#c586c0")
			tok(editor.TokenVariable, "#9cdcfe")
			tok(editor.TokenProperty, "#9cdcfe")
			tok(editor.TokenConstant, "#4fc1ff")
			tok(editor.TokenNumber, "#b5cea8")
			tok(editor.TokenAttribute, "#9cdcfe")
			tok(editor.TokenString, "#ce9178")
			tok(editor.TokenEscape, "#d7ba7d")
			tok(editor.TokenRegexp, "#d16969")
			tok(editor.TokenTag, "#569cd6")
			tok(editor.TokenComment, "#6a9955")
			tok(editor.TokenHeading, "#569cd6")
			tok(editor.TokenLink, "#4fc1ff")
			tok(editor.TokenCode, "#ce9178")
			tok(editor.TokenInserted, "#73c991")
			tok(editor.TokenDeleted, "#f48771")
			tok(editor.TokenInvalid, "#f44747")
		} else {
			tok(editor.TokenKeyword, "#0000ff")
			tok(editor.TokenOperator, "#202020")
			tok(editor.TokenType, "#267f99")
			tok(editor.TokenFunction, "#795e26")
			tok(editor.TokenMeta, "#af00db")
			tok(editor.TokenVariable, "#001080")
			tok(editor.TokenProperty, "#001080")
			tok(editor.TokenConstant, "#0070c1")
			tok(editor.TokenNumber, "#098658")
			tok(editor.TokenAttribute, "#e50000")
			tok(editor.TokenString, "#a31515")
			tok(editor.TokenEscape, "#ee0000")
			tok(editor.TokenRegexp, "#811f3f")
			tok(editor.TokenTag, "#800000")
			tok(editor.TokenComment, "#008000")
			tok(editor.TokenHeading, "#800000")
			tok(editor.TokenLink, "#0069cc")
			tok(editor.TokenCode, "#a31515")
			tok(editor.TokenInserted, "#587c0c")
			tok(editor.TokenDeleted, "#ad0707")
			tok(editor.TokenInvalid, "#cd3131")
		}
	}

	return ct
}
