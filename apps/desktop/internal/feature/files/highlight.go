package files

import (
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/syntax"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

const (
	maxTokenizeLineBytes = 16384
	maxInlineDiffBytes   = 2000
)

// byteRange marks a half-open UTF-8 byte span [start, end) inside one line.
type byteRange struct {
	start int
	end   int
}

// diffFileTokens stores pre-tokenized syntax runs for one parsed diff file.
type diffFileTokens struct {
	lang *syntax.Language
	// lineTokens stores tokens for unified view indexed by diffFile.lines.
	lineTokens [][]syntax.Token
	// oldTokens stores old-side tokens for context and deleted lines.
	oldTokens [][]syntax.Token
	// newTokens stores new-side tokens for context and added lines.
	newTokens [][]syntax.Token
}

// diffCellHighlight stores syntax tokens and inline diff ranges for one code cell.
type diffCellHighlight struct {
	toks   []syntax.Token
	inline []byteRange
}

func newDiffCellHighlight(toks []syntax.Token, inline []byteRange) *diffCellHighlight {
	if len(toks) == 0 && len(inline) == 0 {
		return nil
	}
	return &diffCellHighlight{toks: toks, inline: inline}
}

func diffCellHighlightEqual(a, b *diffCellHighlight) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return slices.Equal(a.toks, b.toks) && slices.Equal(a.inline, b.inline)
}

func tokenSlicesEqual(a, b [][]syntax.Token) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !slices.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func diffFileTokensSliceEqual(a, b []diffFileTokens) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].lang != b[i].lang ||
			!tokenSlicesEqual(a[i].lineTokens, b[i].lineTokens) ||
			!tokenSlicesEqual(a[i].oldTokens, b[i].oldTokens) ||
			!tokenSlicesEqual(a[i].newTokens, b[i].newTokens) {
			return false
		}
	}
	return true
}

func resolveDiffLanguage(f diffFile) *syntax.Language {
	if f.path != "" {
		if lang := syntax.LanguageFor(f.path); lang != nil {
			return lang
		}
	}
	if f.oldPath != "" && f.oldPath != f.path {
		if lang := syntax.LanguageFor(f.oldPath); lang != nil {
			return lang
		}
	}
	return nil
}

// tokenizeDiffFile tokenizes old-side and new-side lines of f with independent
// lexer states, resetting both states at each hunk boundary.
func tokenizeDiffFile(f diffFile) diffFileTokens {
	lang := resolveDiffLanguage(f)
	if lang == nil || lang.Tokenizer == nil || f.binary || len(f.lines) == 0 {
		return diffFileTokens{lang: lang}
	}
	tok := lang.Tokenizer
	n := len(f.lines)
	out := diffFileTokens{
		lang:       lang,
		lineTokens: make([][]syntax.Token, n),
		oldTokens:  make([][]syntax.Token, n),
		newTokens:  make([][]syntax.Token, n),
	}
	var oldState, newState uint64
	for i, dl := range f.lines {
		switch dl.kind {
		case diffLineHunk:
			// Hunks skip omitted lines, so start each hunk in the initial state.
			oldState = 0
			newState = 0
		case diffLineMeta:
			// Metadata lines do not belong to either version of the file.
		case diffLineContext:
			if len(dl.text) > maxTokenizeLineBytes {
				oldState, newState = 0, 0
				continue
			}
			if oldState == newState {
				toks, next := tok.Tokenize(dl.text, oldState, nil)
				oldState, newState = next, next
				out.oldTokens[i] = toks
				out.newTokens[i] = toks
				out.lineTokens[i] = toks
			} else {
				oldToks, nextOld := tok.Tokenize(dl.text, oldState, nil)
				newToks, nextNew := tok.Tokenize(dl.text, newState, nil)
				oldState, newState = nextOld, nextNew
				out.oldTokens[i] = oldToks
				out.newTokens[i] = newToks
				out.lineTokens[i] = newToks
			}
		case diffLineDel:
			if len(dl.text) > maxTokenizeLineBytes {
				oldState = 0
				continue
			}
			toks, next := tok.Tokenize(dl.text, oldState, nil)
			oldState = next
			out.oldTokens[i] = toks
			out.lineTokens[i] = toks
		case diffLineAdd:
			if len(dl.text) > maxTokenizeLineBytes {
				newState = 0
				continue
			}
			toks, next := tok.Tokenize(dl.text, newState, nil)
			newState = next
			out.newTokens[i] = toks
			out.lineTokens[i] = toks
		}
	}
	return out
}

// inlineDiffRanges computes word-aware changed byte spans for a paired deleted
// and added line. It runs in O(n) time and keeps all offsets on UTF-8 rune
// boundaries.
func inlineDiffRanges(oldText, newText string) (oldRanges, newRanges []byteRange) {
	if oldText == newText || oldText == "" || newText == "" {
		return nil, nil
	}
	if len(oldText) > maxInlineDiffBytes || len(newText) > maxInlineDiffBytes {
		return nil, nil
	}

	prefix := 0
	for prefix < len(oldText) && prefix < len(newText) {
		r1, w1 := utf8.DecodeRuneInString(oldText[prefix:])
		r2, w2 := utf8.DecodeRuneInString(newText[prefix:])
		if r1 != r2 || w1 != w2 {
			break
		}
		prefix += w1
	}

	oldEnd, newEnd := len(oldText), len(newText)
	for oldEnd > prefix && newEnd > prefix {
		r1, w1 := utf8.DecodeLastRuneInString(oldText[prefix:oldEnd])
		r2, w2 := utf8.DecodeLastRuneInString(newText[prefix:newEnd])
		if r1 != r2 || w1 != w2 {
			break
		}
		oldEnd -= w1
		newEnd -= w2
	}

	// Snap the start back to an identifier boundary when a word was split.
	if prefix > 0 {
		prev, _ := utf8.DecodeLastRuneInString(oldText[:prefix])
		if isIdentRune(prev) && (startsWithIdent(oldText[prefix:oldEnd]) || startsWithIdent(newText[prefix:newEnd])) {
			for prefix > 0 {
				r, w := utf8.DecodeLastRuneInString(oldText[:prefix])
				if !isIdentRune(r) {
					break
				}
				prefix -= w
			}
		}
	}

	// Snap the end forward to an identifier boundary when a word was split.
	if oldEnd < len(oldText) && newEnd < len(newText) {
		next, _ := utf8.DecodeRuneInString(oldText[oldEnd:])
		if isIdentRune(next) && (endsWithIdent(oldText[prefix:oldEnd]) || endsWithIdent(newText[prefix:newEnd])) {
			for oldEnd < len(oldText) && newEnd < len(newText) {
				r, w := utf8.DecodeRuneInString(oldText[oldEnd:])
				if !isIdentRune(r) {
					break
				}
				oldEnd += w
				newEnd += w
			}
		}
	}

	// Skip inline highlight when the two lines share no non-space context.
	if strings.TrimSpace(oldText[:prefix]) == "" && strings.TrimSpace(oldText[oldEnd:]) == "" {
		return nil, nil
	}

	if oldEnd > prefix {
		oldRanges = []byteRange{{start: prefix, end: oldEnd}}
	}
	if newEnd > prefix {
		newRanges = []byteRange{{start: prefix, end: newEnd}}
	}
	return oldRanges, newRanges
}

func startsWithIdent(str string) bool {
	if str == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(str)
	return isIdentRune(r)
}

func endsWithIdent(str string) bool {
	if str == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(str)
	return isIdentRune(r)
}

func isIdentRune(r rune) bool {
	if r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
		return true
	}
	if r < 128 {
		return false
	}
	// Keep each CJK character as its own boundary so Chinese edits stay tight.
	if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func unifiedInlineDiffs(lines []diffLine) [][]byteRange {
	var out [][]byteRange
	for i := 0; i < len(lines); {
		if lines[i].kind != diffLineDel {
			i++
			continue
		}
		delStart := i
		for i < len(lines) && lines[i].kind == diffLineDel {
			i++
		}
		delEnd := i
		addStart := i
		for i < len(lines) && lines[i].kind == diffLineAdd {
			i++
		}
		addEnd := i
		paired := min(delEnd-delStart, addEnd-addStart)
		for k := 0; k < paired; k++ {
			oldR, newR := inlineDiffRanges(lines[delStart+k].text, lines[addStart+k].text)
			if len(oldR) == 0 && len(newR) == 0 {
				continue
			}
			if out == nil {
				out = make([][]byteRange, len(lines))
			}
			out[delStart+k] = oldR
			out[addStart+k] = newR
		}
	}
	return out
}

func appendUnifiedFlatRows(out []flatDiffRow, fi int, lines []diffLine, ft diffFileTokens) []flatDiffRow {
	inlineByLine := unifiedInlineDiffs(lines)
	for li, dl := range lines {
		dl := dl
		var toks []syntax.Token
		if li < len(ft.lineTokens) {
			toks = ft.lineTokens[li]
		}
		var inline []byteRange
		if li < len(inlineByLine) {
			inline = inlineByLine[li]
		}
		out = append(out, flatDiffRow{
			key:       fmtRowKey("un", fi, li),
			unified:   &dl,
			unifiedHL: newDiffCellHighlight(toks, inline),
		})
	}
	return out
}

func appendSplitFlatRows(out []flatDiffRow, fi int, lines []diffLine, ft diffFileTokens) []flatDiffRow {
	splitRows := buildSplitRows(lines)
	oldIdx, newIdx := 0, 0
	nextOld := func() []syntax.Token {
		for oldIdx < len(lines) {
			k := lines[oldIdx].kind
			idx := oldIdx
			oldIdx++
			if k == diffLineContext || k == diffLineDel {
				if idx < len(ft.oldTokens) {
					return ft.oldTokens[idx]
				}
				return nil
			}
		}
		return nil
	}
	nextNew := func() []syntax.Token {
		for newIdx < len(lines) {
			k := lines[newIdx].kind
			idx := newIdx
			newIdx++
			if k == diffLineContext || k == diffLineAdd {
				if idx < len(ft.newTokens) {
					return ft.newTokens[idx]
				}
				return nil
			}
		}
		return nil
	}

	for ri, sr := range splitRows {
		sr := sr
		var leftHL, rightHL *diffCellHighlight
		if !sr.hunk && !sr.meta {
			var leftToks, rightToks []syntax.Token
			var leftDiff, rightDiff []byteRange
			if sr.left.has {
				leftToks = nextOld()
			}
			if sr.right.has {
				rightToks = nextNew()
			}
			if sr.left.has && sr.right.has && sr.left.kind == diffLineDel && sr.right.kind == diffLineAdd {
				leftDiff, rightDiff = inlineDiffRanges(sr.left.text, sr.right.text)
			}
			leftHL = newDiffCellHighlight(leftToks, leftDiff)
			if len(leftDiff) == 0 && len(rightDiff) == 0 && slices.Equal(leftToks, rightToks) {
				rightHL = leftHL
			} else {
				rightHL = newDiffCellHighlight(rightToks, rightDiff)
			}
		}
		out = append(out, flatDiffRow{
			key:     fmtRowKey("sp", fi, ri),
			split:   &sr,
			leftHL:  leftHL,
			rightHL: rightHL,
		})
	}
	return out
}

func fmtRowKey(prefix string, fileIdx, rowIdx int) string {
	var buf [32]byte
	b := append(buf[:0], prefix...)
	b = append(b, '-')
	b = appendInt(b, fileIdx)
	b = append(b, '-')
	b = appendInt(b, rowIdx)
	return string(b)
}

func appendInt(dst []byte, n int) []byte {
	if n == 0 {
		return append(dst, '0')
	}
	if n < 0 {
		dst = append(dst, '-')
		n = -n
	}
	var tmp [20]byte
	i := len(tmp)
	for n > 0 {
		i--
		tmp[i] = byte('0' + n%10)
		n /= 10
	}
	return append(dst, tmp[i:]...)
}

// codeLineSpans merges syntax tokens and inline diff background ranges into
// ui.Span runs. Concatenating the returned Span.Text values always equals line.
func codeLineSpans(line string, toks []syntax.Token, inline []byteRange, inlineBg s.Color, edTheme *editor.Theme) []ui.Span {
	n := len(line)
	if n == 0 {
		return nil
	}
	if edTheme == nil {
		edTheme = syntaxThemeFor(theme.Default, theme.ForDark(false))
	}
	useInline := len(inline) > 0 && inlineBg.IsSet()
	if len(toks) == 0 && !useInline {
		return []ui.Span{{Text: line, Style: s.TextColor(edTheme.Text)}}
	}

	capHint := len(toks) + 1
	if useInline {
		capHint += len(inline) * 2
	}
	spans := make([]ui.Span, 0, capHint)

	ti, ii := 0, 0
	var lastStart int
	var lastKind syntax.TokenKind
	var lastInline bool

	for pos := 0; pos < n; {
		for ti < len(toks) && clampUTF8Boundary(line, toks[ti].End, true) <= pos {
			ti++
		}
		tokEnd := n
		kind := syntax.TokenText
		if ti < len(toks) {
			tokEnd = clampUTF8Boundary(line, toks[ti].End, true)
			kind = toks[ti].Kind
		}

		inlineEdge := n
		inInline := false
		if useInline {
			for ii < len(inline) {
				rStart := clampUTF8Boundary(line, inline[ii].start, false)
				rEnd := clampUTF8Boundary(line, inline[ii].end, true)
				if rEnd <= pos || rStart >= rEnd {
					ii++
					continue
				}
				if pos < rStart {
					inlineEdge = rStart
				} else {
					inInline = true
					inlineEdge = rEnd
				}
				break
			}
		}

		segEnd := min(tokEnd, inlineEdge)
		if segEnd <= pos {
			segEnd = nextUTF8Boundary(line, pos)
		}

		if len(spans) > 0 && kind == lastKind && inInline == lastInline {
			spans[len(spans)-1].Text = line[lastStart:segEnd]
		} else {
			spans = append(spans, ui.Span{
				Text:  line[pos:segEnd],
				Style: tokenSpanStyle(kind, inInline, inlineBg, edTheme),
			})
			lastStart = pos
			lastKind = kind
			lastInline = inInline
		}
		pos = segEnd
	}
	return spans
}

func clampUTF8Boundary(line string, pos int, roundUp bool) int {
	if pos <= 0 {
		return 0
	}
	if pos >= len(line) {
		return len(line)
	}
	if utf8.RuneStart(line[pos]) {
		return pos
	}
	if roundUp {
		for pos < len(line) && !utf8.RuneStart(line[pos]) {
			pos++
		}
	} else {
		for pos > 0 && !utf8.RuneStart(line[pos]) {
			pos--
		}
	}
	return pos
}

func nextUTF8Boundary(line string, pos int) int {
	if pos >= len(line) {
		return len(line)
	}
	_, w := utf8.DecodeRuneInString(line[pos:])
	if w <= 0 {
		return pos + 1
	}
	return min(pos+w, len(line))
}

func tokenSpanStyle(kind syntax.TokenKind, inInline bool, inlineBg s.Color, edTheme *editor.Theme) s.Attr {
	fg := edTheme.Text
	var ts editor.TokenStyle
	if int(kind) < len(edTheme.Tokens) {
		fg = edTheme.TokenColor(kind)
		ts = edTheme.Tokens[kind]
	}
	attr := s.TextColor(fg)
	if ts.Bold {
		attr = s.Of(attr, s.FontWeight(s.Semibold))
	}
	if ts.Italic {
		attr = s.Of(attr, s.Italic(true))
	}
	if ts.Underline {
		attr = s.Of(attr, s.Underline(true))
	}
	if ts.Strikethrough {
		attr = s.Of(attr, s.Strikethrough(true))
	}
	if inInline && inlineBg.IsSet() {
		attr = s.Of(attr, s.Background(inlineBg))
	}
	return attr
}

type syntaxThemeKey struct {
	name string
	dark bool
}

var (
	syntaxThemeMu    sync.RWMutex
	syntaxThemeCache = map[syntaxThemeKey]*editor.Theme{}
)

func syntaxThemeFor(name string, pal *theme.Palette) *editor.Theme {
	if pal == nil {
		pal = theme.ForDark(false)
	}
	key := syntaxThemeKey{name: name, dark: pal.Dark}
	syntaxThemeMu.RLock()
	ct := syntaxThemeCache[key]
	syntaxThemeMu.RUnlock()
	if ct != nil {
		return ct
	}
	ct = buildSyntaxTheme(name, pal)
	syntaxThemeMu.Lock()
	syntaxThemeCache[key] = ct
	syntaxThemeMu.Unlock()
	return ct
}

func buildSyntaxTheme(name string, pal *theme.Palette) *editor.Theme {
	ct := editor.DefaultTheme(&ui.Theme{
		Dark:       pal.Dark,
		Background: pal.Card,
		Text:       pal.Text,
		TextMuted:  pal.TextMuted,
		Accent:     pal.Accent,
		Border:     pal.Divider,
		Selection:  pal.Accent.Alpha(0.25),
	})
	if name != theme.VSCode {
		return ct
	}
	tok := func(k syntax.TokenKind, hex string) { ct.Tokens[k].Color = s.Hex(hex) }
	if pal.Dark {
		tok(syntax.TokenKeyword, "#569cd6")
		tok(syntax.TokenOperator, "#d4d4d4")
		tok(syntax.TokenType, "#4ec9b0")
		tok(syntax.TokenFunction, "#dcdcaa")
		tok(syntax.TokenVariable, "#9cdcfe")
		tok(syntax.TokenProperty, "#9cdcfe")
		tok(syntax.TokenConstant, "#4fc1ff")
		tok(syntax.TokenNumber, "#b5cea8")
		tok(syntax.TokenString, "#ce9178")
		tok(syntax.TokenEscape, "#d7ba7d")
		tok(syntax.TokenRegexp, "#d16969")
		tok(syntax.TokenComment, "#6a9955")
		tok(syntax.TokenMeta, "#c586c0")
		tok(syntax.TokenTag, "#569cd6")
		tok(syntax.TokenAttribute, "#9cdcfe")
		tok(syntax.TokenHeading, "#569cd6")
		tok(syntax.TokenLink, "#ce9178")
		tok(syntax.TokenCode, "#ce9178")
		tok(syntax.TokenInserted, "#b5cea8")
		tok(syntax.TokenDeleted, "#ce9178")
		tok(syntax.TokenInvalid, "#f44747")
	} else {
		tok(syntax.TokenKeyword, "#0000ff")
		tok(syntax.TokenOperator, "#000000")
		tok(syntax.TokenType, "#267f99")
		tok(syntax.TokenFunction, "#795e26")
		tok(syntax.TokenVariable, "#001080")
		tok(syntax.TokenProperty, "#001080")
		tok(syntax.TokenConstant, "#0070c1")
		tok(syntax.TokenNumber, "#098658")
		tok(syntax.TokenString, "#a31515")
		tok(syntax.TokenEscape, "#ee0000")
		tok(syntax.TokenRegexp, "#811f3f")
		tok(syntax.TokenComment, "#008000")
		tok(syntax.TokenMeta, "#af00db")
		tok(syntax.TokenTag, "#800000")
		tok(syntax.TokenAttribute, "#e50000")
		tok(syntax.TokenHeading, "#800000")
		tok(syntax.TokenLink, "#a31515")
		tok(syntax.TokenCode, "#a31515")
		tok(syntax.TokenInserted, "#098658")
		tok(syntax.TokenDeleted, "#a31515")
		tok(syntax.TokenInvalid, "#cd3131")
	}
	return ct
}

func diffInlineBg(pal *theme.Palette, kind diffLineKind) s.Color {
	alpha := float32(0.22)
	if pal.Dark {
		alpha = 0.28
	}
	switch kind {
	case diffLineAdd:
		return pal.Success.Alpha(alpha)
	case diffLineDel:
		return pal.Danger.Alpha(alpha)
	default:
		return s.Color{}
	}
}
