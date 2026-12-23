package files

import (
	"context"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type diagCacheEntry struct {
	available   bool
	language    string
	server      string
	diagnostics []protocol.LSPDiagnostic
	errors      int
	warnings    int
	info        int
	loading     bool
	loaded      bool
}

type lspNoticeState struct {
	paneKey string
	message string
	seq     uint64
}

type lspPickerKind uint8

const (
	lspPickerNone lspPickerKind = iota
	lspPickerLocations
	lspPickerSymbols
	lspPickerDiagnostics
)

type lspFlatSymbol struct {
	name      string
	detail    string
	container string
	kind      int
	depth     int
	line      int // 1-based
	col       int // 1-based rune column
}

type lspDiagItem struct {
	severity int
	source   string
	code     string
	message  string
	line     int // 1-based
	col      int // 1-based rune column
}

type lspPickerState struct {
	open        bool
	seq         uint64
	paneKey     string
	kind        lspPickerKind
	title       string
	machineID   string
	filePath    string
	inPanel     bool
	locations   []protocol.LSPLocation
	symbols     []lspFlatSymbol
	diagnostics []lspDiagItem
}

// byteColToUTF16 converts a UTF-8 byte offset within line into a zero-based
// UTF-16 code unit offset as required by the Language Server Protocol.
func byteColToUTF16(line string, byteCol int) int {
	if byteCol <= 0 {
		return 0
	}
	if byteCol > len(line) {
		byteCol = len(line)
	}
	units := 0
	for i, r := range line {
		if i >= byteCol {
			break
		}
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		units += n
	}
	return units
}

// utf16ColToByteCol converts a zero-based UTF-16 code unit offset within line
// into a valid UTF-8 byte offset, clamped to line bounds.
func utf16ColToByteCol(line string, utf16Col int) int {
	if utf16Col <= 0 {
		return 0
	}
	units := 0
	for i, r := range line {
		if units >= utf16Col {
			return i
		}
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		units += n
	}
	return len(line)
}

// utf16ColToRuneCol converts a zero-based UTF-16 code unit offset within line
// into a zero-based rune index.
func utf16ColToRuneCol(line string, utf16Col int) int {
	byteCol := utf16ColToByteCol(line, utf16Col)
	return utf8.RuneCountInString(line[:byteCol])
}

// byteOffsetToLSPPosition converts a buffer byte offset into a zero-based LSP
// line and UTF-16 character position. Out-of-range offsets are clamped.
func byteOffsetToLSPPosition(buf *editor.Buffer, offset int) protocol.LSPPosition {
	if buf == nil || buf.LineCount() == 0 {
		return protocol.LSPPosition{}
	}
	if offset < 0 {
		offset = 0
	}
	if n := buf.Len(); offset > n {
		offset = n
	}
	pos := buf.Pos(offset)
	lineIdx := max(0, min(pos.Line, buf.LineCount()-1))
	lineText := buf.Line(lineIdx)
	return protocol.LSPPosition{
		Line:      lineIdx,
		Character: byteColToUTF16(lineText, pos.Col),
	}
}

// lspPositionToByteOffset converts a zero-based LSP line and UTF-16 character
// position into a UTF-8 byte offset within buf. Out-of-range values are clamped.
func lspPositionToByteOffset(buf *editor.Buffer, pos protocol.LSPPosition) int {
	if buf == nil || buf.LineCount() == 0 {
		return 0
	}
	if pos.Line < 0 {
		return 0
	}
	if pos.Line >= buf.LineCount() {
		return buf.Len()
	}
	lineText := buf.Line(pos.Line)
	byteCol := utf16ColToByteCol(lineText, pos.Character)
	return buf.Offset(editor.Pos{Line: pos.Line, Col: byteCol})
}

// lspRangeToByteRange converts an LSP range into clamped UTF-8 byte offsets.
func lspRangeToByteRange(buf *editor.Buffer, r protocol.LSPRange) (start, end int) {
	start = lspPositionToByteOffset(buf, r.Start)
	end = lspPositionToByteOffset(buf, r.End)
	if end < start {
		end = start
	}
	return start, end
}

func mapLSPSeverity(sev int) editor.Severity {
	switch sev {
	case 1:
		return editor.SeverityError
	case 2:
		return editor.SeverityWarning
	case 3:
		return editor.SeverityInfo
	case 4:
		return editor.SeverityHint
	default:
		return editor.SeverityInfo
	}
}

func formatDiagnosticSource(source, code string) string {
	source = strings.TrimSpace(source)
	code = strings.TrimSpace(code)
	switch {
	case source != "" && code != "":
		return source + " · " + code
	case source != "":
		return source
	default:
		return code
	}
}

func convertDiagnostics(buf *editor.Buffer, diags []protocol.LSPDiagnostic) []editor.Diagnostic {
	if buf == nil || len(diags) == 0 {
		return nil
	}
	out := make([]editor.Diagnostic, 0, len(diags))
	for _, d := range diags {
		start, end := lspRangeToByteRange(buf, d.Range)
		out = append(out, editor.Diagnostic{
			Start:    start,
			End:      end,
			Severity: mapLSPSeverity(d.Severity),
			Message:  d.Message,
			Source:   formatDiagnosticSource(d.Source, d.Code),
		})
	}
	return out
}

func hasDiagnosticAt(st *editor.State, offset int) bool {
	if st == nil {
		return false
	}
	for _, d := range st.Diagnostics() {
		if offset >= d.Start && offset <= max(d.End, d.Start+1) {
			return true
		}
	}
	return false
}

func (p *Page) resolvePaneKey(key string) string {
	if _, ok := p.paneCtx[key]; ok {
		return key
	}
	if mapped, ok := p.paneSlots[key]; ok {
		return mapped
	}
	return key
}

func (p *Page) paneLSPContext(paneKey string) (resolved string, ctx paneTarget, st *editor.State, ok bool) {
	resolved = p.resolvePaneKey(paneKey)
	ctx, ok = p.paneCtx[resolved]
	if !ok || ctx.machineID == "" || ctx.filePath == "" {
		return resolved, paneTarget{}, nil, false
	}
	st = p.editors.State(resolved)
	if st == nil || st.Buffer == nil {
		return resolved, ctx, nil, false
	}
	return resolved, ctx, st, true
}

func (p *Page) nextLSPActionSeq(paneKey string) uint64 {
	p.lspActionSeq[paneKey]++
	return p.lspActionSeq[paneKey]
}

func (p *Page) nextLSPHoverSeq(paneKey string) uint64 {
	p.lspHoverSeq[paneKey]++
	return p.lspHoverSeq[paneKey]
}

func (p *Page) showLSPNotice(paneKey, msg string) {
	if msg == "" {
		return
	}
	resolved := p.resolvePaneKey(paneKey)
	p.lspNoticeSeq++
	p.lspNotice.Set(lspNoticeState{
		paneKey: resolved,
		message: msg,
		seq:     p.lspNoticeSeq,
	})
}

func (p *Page) clearLSPNotice(paneKey string) {
	resolved := p.resolvePaneKey(paneKey)
	if cur := p.lspNotice.Peek(); cur.message != "" && (paneKey == "" || cur.paneKey == resolved) {
		p.lspNotice.Set(lspNoticeState{})
	}
}

func (p *Page) openLSPPicker(state lspPickerState) {
	p.clearLSPNotice(state.paneKey)
	nextSeq := p.lspPicker.Peek().seq + 1
	state.open = true
	state.seq = nextSeq
	p.lspPickerQuery.Set("")
	p.lspPickerIndex.Set(0)
	p.lspPickerReveal.Update(func(n uint64) uint64 { return n + 1 })
	p.lspPicker.Set(state)
}

func (p *Page) closeLSPPicker(paneKey string) {
	resolved := p.resolvePaneKey(paneKey)
	cur := p.lspPicker.Peek()
	if !cur.open {
		return
	}
	if paneKey != "" && cur.paneKey != resolved {
		return
	}
	p.lspPicker.Set(lspPickerState{seq: cur.seq})
}

func (p *Page) diagnosticsSummary(machineID, path string) (errors, warnings, info, total int) {
	entry := p.diagCache[fileKey{machineID: machineID, path: cleanRemotePath(path)}]
	if !entry.available || len(entry.diagnostics) == 0 {
		return 0, 0, 0, 0
	}
	return entry.errors, entry.warnings, entry.info, len(entry.diagnostics)
}

// fetchDiagnostics requests LSP diagnostics for a loaded text file in the
// background. Missing language servers or errors degrade silently.
func (p *Page) fetchDiagnostics(machineID, path string) {
	path = cleanRemotePath(path)
	if machineID == "" || path == "" {
		return
	}
	m, ok := p.machine(machineID)
	if !ok || !m.Online {
		return
	}
	key := fileKey{machineID: machineID, path: path}
	p.diagReq[key]++
	reqID := p.diagReq[key]

	cur := p.diagCache[key]
	cur.loading = true
	p.diagCache[key] = cur

	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineLSPDiagnostics(ctx, machineID, protocol.LSPDocumentRequest{Path: path})
		return func() {
			if p.diagReq[key] != reqID {
				return
			}
			var errs, warns, infos int
			for _, d := range res.Diagnostics {
				switch d.Severity {
				case 1:
					errs++
				case 2:
					warns++
				default:
					infos++
				}
			}
			p.diagCache[key] = diagCacheEntry{
				available:   res.Available,
				language:    res.Language,
				server:      res.Server,
				diagnostics: slices.Clone(res.Diagnostics),
				errors:      errs,
				warnings:    warns,
				info:        infos,
				loading:     false,
				loaded:      true,
			}
			p.diagRev.Update(func(n uint64) uint64 { return n + 1 })
			p.applyDiagnosticsForFile(key)
		}, err
	}, func(err error) {
		if err == nil || p.diagReq[key] != reqID {
			return
		}
		prev := p.diagCache[key]
		p.diagCache[key] = diagCacheEntry{
			available: false,
			loading:   false,
			loaded:    true,
		}
		if prev.available && len(prev.diagnostics) > 0 {
			p.diagRev.Update(func(n uint64) uint64 { return n + 1 })
			p.applyDiagnosticsForFile(key)
		}
	})
}

func (p *Page) applyDiagnosticsForFile(key fileKey) {
	for paneKey, ctx := range p.paneCtx {
		if ctx.machineID == key.machineID && ctx.filePath == key.path {
			p.applyDiagnosticsToPane(paneKey, key.machineID, key.path)
		}
	}
}

func (p *Page) applyDiagnosticsToPane(paneKey, machineID, filePath string) {
	resolved := p.resolvePaneKey(paneKey)
	filePath = cleanRemotePath(filePath)
	ctx, ok := p.paneCtx[resolved]
	if !ok || ctx.machineID != machineID || ctx.filePath != filePath {
		return
	}
	st := p.editors.State(resolved)
	if st == nil || st.Buffer == nil {
		return
	}
	entry := p.diagCache[fileKey{machineID: machineID, path: filePath}]
	if !entry.available || len(entry.diagnostics) == 0 {
		if len(st.Diagnostics()) > 0 {
			st.SetDiagnostics(st.Buffer.Version(), nil)
			st.Refresh()
		}
		return
	}
	st.SetDiagnostics(st.Buffer.Version(), convertDiagnostics(st.Buffer, entry.diagnostics))
	st.Refresh()
}

func (p *Page) requestDefinition(paneKey string, offset int) {
	resolved, ctx, st, ok := p.paneLSPContext(paneKey)
	if !ok {
		return
	}
	if m, exists := p.machine(ctx.machineID); !exists || !m.Online {
		p.showLSPNotice(resolved, locales.FilesLspOffline())
		return
	}
	p.clearLSPNotice(resolved)
	pos := byteOffsetToLSPPosition(st.Buffer, offset)
	seq := p.nextLSPActionSeq(resolved)
	machineID, filePath, inPanel := ctx.machineID, ctx.filePath, ctx.inPanel

	p.rem.DoQuiet(func(rctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineLSPDefinition(rctx, machineID, protocol.LSPPositionRequest{
			Path:      filePath,
			Line:      pos.Line,
			Character: pos.Character,
		})
		return func() {
			if p.lspActionSeq[resolved] != seq {
				return
			}
			if !res.Available {
				p.showLSPNotice(resolved, locales.FilesLspUnavailable())
				return
			}
			switch len(res.Locations) {
			case 0:
				p.showLSPNotice(resolved, locales.FilesLspNoDefinition())
			case 1:
				loc := res.Locations[0]
				if p.sameRemoteFile(machineID, filePath, loc.Path) && lspPositionOnTarget(pos, loc.Range) {
					p.requestReferences(resolved, offset)
					return
				}
				p.jumpToLSPLocation(resolved, machineID, inPanel, loc)
			default:
				p.openLSPPicker(lspPickerState{
					paneKey:   resolved,
					kind:      lspPickerLocations,
					title:     locales.FilesLspDefinitions(),
					machineID: machineID,
					filePath:  filePath,
					inPanel:   inPanel,
					locations: slices.Clone(res.Locations),
				})
			}
		}, err
	}, func(err error) {
		if err == nil || p.lspActionSeq[resolved] != seq {
			return
		}
		p.showLSPNotice(resolved, locales.FilesLspError())
	})
}

func (p *Page) requestReferences(paneKey string, offset int) {
	resolved, ctx, st, ok := p.paneLSPContext(paneKey)
	if !ok {
		return
	}
	if m, exists := p.machine(ctx.machineID); !exists || !m.Online {
		p.showLSPNotice(resolved, locales.FilesLspOffline())
		return
	}
	p.clearLSPNotice(resolved)
	pos := byteOffsetToLSPPosition(st.Buffer, offset)
	seq := p.nextLSPActionSeq(resolved)
	machineID, filePath, inPanel := ctx.machineID, ctx.filePath, ctx.inPanel

	p.rem.DoQuiet(func(rctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineLSPReferences(rctx, machineID, protocol.LSPPositionRequest{
			Path:               filePath,
			Line:               pos.Line,
			Character:          pos.Character,
			IncludeDeclaration: true,
		})
		return func() {
			if p.lspActionSeq[resolved] != seq {
				return
			}
			if !res.Available {
				p.showLSPNotice(resolved, locales.FilesLspUnavailable())
				return
			}
			if len(res.Locations) == 0 {
				p.showLSPNotice(resolved, locales.FilesLspNoReferences())
				return
			}
			p.openLSPPicker(lspPickerState{
				paneKey:   resolved,
				kind:      lspPickerLocations,
				title:     locales.FilesLspReferences(),
				machineID: machineID,
				filePath:  filePath,
				inPanel:   inPanel,
				locations: slices.Clone(res.Locations),
			})
		}, err
	}, func(err error) {
		if err == nil || p.lspActionSeq[resolved] != seq {
			return
		}
		p.showLSPNotice(resolved, locales.FilesLspError())
	})
}

func (p *Page) requestImplementation(paneKey string, offset int) {
	resolved, ctx, st, ok := p.paneLSPContext(paneKey)
	if !ok {
		return
	}
	if m, exists := p.machine(ctx.machineID); !exists || !m.Online {
		p.showLSPNotice(resolved, locales.FilesLspOffline())
		return
	}
	p.clearLSPNotice(resolved)
	pos := byteOffsetToLSPPosition(st.Buffer, offset)
	seq := p.nextLSPActionSeq(resolved)
	machineID, filePath, inPanel := ctx.machineID, ctx.filePath, ctx.inPanel

	p.rem.DoQuiet(func(rctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineLSPImplementation(rctx, machineID, protocol.LSPPositionRequest{
			Path:      filePath,
			Line:      pos.Line,
			Character: pos.Character,
		})
		return func() {
			if p.lspActionSeq[resolved] != seq {
				return
			}
			if !res.Available {
				p.showLSPNotice(resolved, locales.FilesLspUnavailable())
				return
			}
			switch len(res.Locations) {
			case 0:
				p.showLSPNotice(resolved, locales.FilesLspNoImplementation())
			case 1:
				loc := res.Locations[0]
				if p.sameRemoteFile(machineID, filePath, loc.Path) && lspPositionOnTarget(pos, loc.Range) {
					p.requestReferences(resolved, offset)
					return
				}
				p.jumpToLSPLocation(resolved, machineID, inPanel, loc)
			default:
				p.openLSPPicker(lspPickerState{
					paneKey:   resolved,
					kind:      lspPickerLocations,
					title:     locales.FilesLspImplementations(),
					machineID: machineID,
					filePath:  filePath,
					inPanel:   inPanel,
					locations: slices.Clone(res.Locations),
				})
			}
		}, err
	}, func(err error) {
		if err == nil || p.lspActionSeq[resolved] != seq {
			return
		}
		p.showLSPNotice(resolved, locales.FilesLspError())
	})
}

func (p *Page) requestHover(paneKey string, req editor.HoverRequest) {
	p.requestHoverInternal(paneKey, req.Offset, req.Version, false)
}

func (p *Page) requestHoverAt(paneKey string, offset int, explicit bool) {
	resolved := p.resolvePaneKey(paneKey)
	var ver uint64
	if st := p.editors.State(resolved); st != nil && st.Buffer != nil {
		ver = st.Buffer.Version()
	}
	p.requestHoverInternal(resolved, offset, ver, explicit)
}

func (p *Page) requestHoverInternal(paneKey string, offset int, bufVersion uint64, explicit bool) {
	resolved, ctx, st, ok := p.paneLSPContext(paneKey)
	if !ok {
		return
	}
	if m, exists := p.machine(ctx.machineID); !exists || !m.Online {
		if explicit {
			p.showLSPNotice(resolved, locales.FilesLspOffline())
		}
		return
	}
	if explicit {
		p.clearLSPNotice(resolved)
	}
	pos := byteOffsetToLSPPosition(st.Buffer, offset)
	seq := p.nextLSPHoverSeq(resolved)
	machineID, filePath := ctx.machineID, ctx.filePath

	p.rem.DoQuiet(func(rctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineLSPHover(rctx, machineID, protocol.LSPPositionRequest{
			Path:      filePath,
			Line:      pos.Line,
			Character: pos.Character,
		})
		return func() {
			if p.lspHoverSeq[resolved] != seq {
				return
			}
			curCtx, curOK := p.paneCtx[resolved]
			if !curOK || curCtx.machineID != machineID || curCtx.filePath != filePath {
				return
			}
			curSt := p.editors.State(resolved)
			if curSt == nil || curSt.Buffer == nil {
				return
			}
			if bufVersion != 0 && curSt.Buffer.Version() != bufVersion {
				return
			}
			md := strings.TrimSpace(res.Markdown)
			if !res.Available {
				if explicit {
					if hasDiagnosticAt(curSt, offset) {
						clamped := max(0, min(offset, curSt.Buffer.Len()))
						curSt.ShowHover(clamped, clamped, "", nil)
						curSt.Refresh()
						return
					}
					p.showLSPNotice(resolved, locales.FilesLspUnavailable())
				}
				return
			}
			if md == "" {
				if explicit {
					if hasDiagnosticAt(curSt, offset) {
						clamped := max(0, min(offset, curSt.Buffer.Len()))
						curSt.ShowHover(clamped, clamped, "", nil)
						curSt.Refresh()
						return
					}
					p.showLSPNotice(resolved, locales.FilesLspNoHover())
				}
				return
			}
			start, end := offset, offset
			if res.Range != nil {
				start, end = lspRangeToByteRange(curSt.Buffer, *res.Range)
			}
			start = max(0, min(start, curSt.Buffer.Len()))
			end = max(start, min(end, curSt.Buffer.Len()))
			fontSize := curSt.Font.Size
			if fontSize <= 0 {
				fontSize = 12
			}
			curSt.ShowHover(start, end, "", hoverContentView(md, fontSize))
			curSt.Refresh()
		}, err
	}, func(err error) {
		if err == nil || p.lspHoverSeq[resolved] != seq {
			return
		}
		if explicit {
			p.showLSPNotice(resolved, locales.FilesLspError())
		}
	})
}

func hoverContentView(md string, fontSize float32) func() {
	return func() {
		ui.Column().Style(s.MaxWidth(560)).Children(func() {
			markdown.View(md, &markdown.Options{
				Theme: &markdown.Theme{FontSize: fontSize},
			})
		})
	}
}

func (p *Page) requestSymbols(paneKey string) {
	resolved, ctx, _, ok := p.paneLSPContext(paneKey)
	if !ok {
		return
	}
	if m, exists := p.machine(ctx.machineID); !exists || !m.Online {
		p.showLSPNotice(resolved, locales.FilesLspOffline())
		return
	}
	p.clearLSPNotice(resolved)
	seq := p.nextLSPActionSeq(resolved)
	machineID, filePath, inPanel := ctx.machineID, ctx.filePath, ctx.inPanel

	p.rem.DoQuiet(func(rctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineLSPSymbols(rctx, machineID, protocol.LSPDocumentRequest{
			Path: filePath,
		})
		return func() {
			if p.lspActionSeq[resolved] != seq {
				return
			}
			if !res.Available {
				p.showLSPNotice(resolved, locales.FilesLspUnavailable())
				return
			}
			var buf *editor.Buffer
			if st := p.editors.State(resolved); st != nil {
				buf = st.Buffer
			}
			flat := flattenDocumentSymbols(buf, res.Symbols)
			if len(flat) == 0 {
				p.showLSPNotice(resolved, locales.FilesLspNoSymbols())
				return
			}
			p.openLSPPicker(lspPickerState{
				paneKey:   resolved,
				kind:      lspPickerSymbols,
				title:     locales.FilesLspOutline(),
				machineID: machineID,
				filePath:  filePath,
				inPanel:   inPanel,
				symbols:   flat,
			})
		}, err
	}, func(err error) {
		if err == nil || p.lspActionSeq[resolved] != seq {
			return
		}
		p.showLSPNotice(resolved, locales.FilesLspError())
	})
}

func (p *Page) openDiagnosticsPicker(paneKey, machineID, filePath string, inPanel bool) {
	resolved := p.resolvePaneKey(paneKey)
	filePath = cleanRemotePath(filePath)
	entry := p.diagCache[fileKey{machineID: machineID, path: filePath}]
	if !entry.available || len(entry.diagnostics) == 0 {
		return
	}
	var buf *editor.Buffer
	if st := p.editors.State(resolved); st != nil {
		if ctx, ok := p.paneCtx[resolved]; ok && ctx.machineID == machineID && ctx.filePath == filePath {
			buf = st.Buffer
		}
	}
	items := make([]lspDiagItem, 0, len(entry.diagnostics))
	for _, d := range entry.diagnostics {
		line, col := lspPosToJumpLineCol(buf, d.Range.Start)
		items = append(items, lspDiagItem{
			severity: d.Severity,
			source:   d.Source,
			code:     d.Code,
			message:  d.Message,
			line:     line,
			col:      col,
		})
	}
	slices.SortStableFunc(items, func(a, b lspDiagItem) int {
		if a.severity != b.severity {
			return a.severity - b.severity
		}
		if a.line != b.line {
			return a.line - b.line
		}
		return a.col - b.col
	})
	p.openLSPPicker(lspPickerState{
		paneKey:     resolved,
		kind:        lspPickerDiagnostics,
		title:       locales.FilesLspDiagnostics(),
		machineID:   machineID,
		filePath:    filePath,
		inPanel:     inPanel,
		diagnostics: items,
	})
}

func (p *Page) sameRemoteFile(machineID, openPath, targetPath string) bool {
	openClean := cleanRemotePath(openPath)
	targetClean := cleanRemotePath(targetPath)
	if openClean == "" || targetClean == "" {
		return false
	}
	if openClean == targetClean {
		return true
	}
	if doc, ok := p.fileCache[fileKey{machineID: machineID, path: openClean}]; ok && doc.result.AbsolutePath != "" {
		return cleanRemotePath(doc.result.AbsolutePath) == targetClean
	}
	return false
}

func lspPositionCompare(a, b protocol.LSPPosition) int {
	if a.Line != b.Line {
		return a.Line - b.Line
	}
	return a.Character - b.Character
}

func lspPositionOnTarget(pos protocol.LSPPosition, r protocol.LSPRange) bool {
	if lspPositionCompare(r.End, r.Start) <= 0 {
		return pos.Line == r.Start.Line
	}
	return lspPositionCompare(r.Start, pos) <= 0 && lspPositionCompare(pos, r.End) <= 0
}

func (p *Page) jumpToLSPLocation(paneKey, machineID string, inPanel bool, loc protocol.LSPLocation) {
	resolved := p.resolvePaneKey(paneKey)
	targetPath := cleanRemotePath(loc.Path)
	if targetPath == "" {
		return
	}
	// Reuse the current pane's path spelling (such as "~/...") when LSP returns
	// the expanded absolute path for the same open file.
	if ctx, ok := p.paneCtx[resolved]; ok && ctx.machineID == machineID {
		if doc, exists := p.fileCache[fileKey{machineID: machineID, path: ctx.filePath}]; exists {
			if cleanRemotePath(doc.result.AbsolutePath) == targetPath {
				targetPath = ctx.filePath
			}
		}
	}
	line, col := p.lspLocationJumpLineCol(resolved, machineID, targetPath, loc.Range.Start)
	p.jumpTo(resolved, JumpLocation{
		MachineID: machineID,
		Path:      targetPath,
		Line:      line,
		Col:       col,
		InPanel:   inPanel,
	})
}

func (p *Page) lspLocationJumpLineCol(paneKey, machineID, targetPath string, pos protocol.LSPPosition) (line, col int) {
	if ctx, ok := p.paneCtx[paneKey]; ok && ctx.machineID == machineID && ctx.filePath == targetPath {
		if st := p.editors.State(paneKey); st != nil && st.Buffer != nil {
			return lspPosToJumpLineCol(st.Buffer, pos)
		}
	}
	if doc, ok := p.fileCache[fileKey{machineID: machineID, path: targetPath}]; ok && doc.content != "" {
		if lineText, found := lineAtText(doc.content, pos.Line); found {
			return max(1, pos.Line+1), utf16ColToRuneCol(lineText, pos.Character) + 1
		}
	}
	return max(1, pos.Line+1), max(1, pos.Character+1)
}

func lspPosToJumpLineCol(buf *editor.Buffer, pos protocol.LSPPosition) (line, col int) {
	line = max(1, pos.Line+1)
	if buf != nil && pos.Line >= 0 && pos.Line < buf.LineCount() {
		return line, utf16ColToRuneCol(buf.Line(pos.Line), pos.Character) + 1
	}
	return line, max(1, pos.Character+1)
}

func lineAtText(content string, lineIdx int) (string, bool) {
	if lineIdx < 0 {
		return "", false
	}
	cur := 0
	start := 0
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' {
			if cur == lineIdx {
				line := content[start:i]
				return strings.TrimSuffix(line, "\r"), true
			}
			cur++
			start = i + 1
		}
	}
	if cur == lineIdx {
		return strings.TrimSuffix(content[start:], "\r"), true
	}
	return "", false
}

func flattenDocumentSymbols(buf *editor.Buffer, syms []protocol.LSPDocumentSymbol) []lspFlatSymbol {
	var out []lspFlatSymbol
	var walk func(list []protocol.LSPDocumentSymbol, depth int, container string)
	walk = func(list []protocol.LSPDocumentSymbol, depth int, container string) {
		for _, sym := range list {
			pos := sym.SelectionRange.Start
			if sym.SelectionRange == (protocol.LSPRange{}) {
				pos = sym.Range.Start
			}
			line, col := lspPosToJumpLineCol(buf, pos)
			out = append(out, lspFlatSymbol{
				name:      sym.Name,
				detail:    strings.TrimSpace(sym.Detail),
				container: container,
				kind:      sym.Kind,
				depth:     depth,
				line:      line,
				col:       col,
			})
			if len(sym.Children) > 0 {
				walk(sym.Children, depth+1, sym.Name)
			}
		}
	}
	walk(syms, 0, "")
	return out
}

type symbolKindMeta struct {
	badge string
	cat   uint8 // 0=muted, 1=accent(type), 2=success(func), 3=attention(var/field)
}

func lspSymbolKindMeta(kind int) symbolKindMeta {
	switch kind {
	case 1:
		return symbolKindMeta{"file", 0}
	case 2:
		return symbolKindMeta{"mod", 1}
	case 3:
		return symbolKindMeta{"ns", 1}
	case 4:
		return symbolKindMeta{"pkg", 1}
	case 5:
		return symbolKindMeta{"class", 1}
	case 6:
		return symbolKindMeta{"method", 2}
	case 7:
		return symbolKindMeta{"prop", 3}
	case 8:
		return symbolKindMeta{"field", 3}
	case 9:
		return symbolKindMeta{"ctor", 2}
	case 10:
		return symbolKindMeta{"enum", 1}
	case 11:
		return symbolKindMeta{"iface", 1}
	case 12:
		return symbolKindMeta{"fn", 2}
	case 13:
		return symbolKindMeta{"var", 3}
	case 14:
		return symbolKindMeta{"const", 3}
	case 15:
		return symbolKindMeta{"str", 0}
	case 16:
		return symbolKindMeta{"num", 0}
	case 17:
		return symbolKindMeta{"bool", 0}
	case 18:
		return symbolKindMeta{"arr", 0}
	case 19:
		return symbolKindMeta{"obj", 1}
	case 20:
		return symbolKindMeta{"key", 0}
	case 21:
		return symbolKindMeta{"null", 0}
	case 22:
		return symbolKindMeta{"member", 3}
	case 23:
		return symbolKindMeta{"struct", 1}
	case 24:
		return symbolKindMeta{"event", 3}
	case 25:
		return symbolKindMeta{"op", 2}
	case 26:
		return symbolKindMeta{"type", 1}
	default:
		return symbolKindMeta{"sym", 0}
	}
}
