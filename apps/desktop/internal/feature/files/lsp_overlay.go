package files

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const lspNoticeDuration = 3500 * time.Millisecond

type lspPickerRow struct {
	key        string
	label      string
	kind       lspPickerKind
	loc        protocol.LSPLocation
	locBase    string
	locDir     string
	locLineCol string
	sym        lspFlatSymbol
	diag       lspDiagItem
	score      int
}

func (p *Page) lspOverlays(paneKey string) {
	p.lspNoticeOverlay(paneKey)
	p.lspPickerOverlay(paneKey)
}

func (p *Page) lspNoticeOverlay(paneKey string) {
	c := ui.Current()
	var stopTimer func()
	ui.OnCleanup(func() {
		if stopTimer != nil {
			stopTimer()
			stopTimer = nil
		}
	})
	ui.Watch(p.lspNotice.Get, func(cur, _ lspNoticeState) {
		if stopTimer != nil {
			stopTimer()
			stopTimer = nil
		}
		if cur.message == "" || cur.paneKey != paneKey || c == nil {
			return
		}
		seq := cur.seq
		stopTimer = c.After(lspNoticeDuration, func() {
			if n := p.lspNotice.Peek(); n.seq == seq && n.paneKey == paneKey {
				p.lspNotice.Set(lspNoticeState{})
			}
		})
	})

	visible := ui.NewMemo(func() bool {
		n := p.lspNotice.Get()
		return n.message != "" && n.paneKey == paneKey
	})

	ui.Show(visible.Get, func() {
		ui.Row().Key("lsp-notice-wrap").PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(16),
			s.Justify(s.Center), s.ZIndex(15), s.Padding(0, 16),
		).Children(func() {
			ui.Row().Key("lsp-notice-pill").Style(
				s.Padding(6, 8, 6, 12), s.Gap(8), s.Align(s.Center), s.Radius(10),
				s.Background(theme.Popover), theme.Floating(), s.MaxWidth(480),
			).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(theme.Attention), s.NoShrink(true))
				ui.Text(func() string { return p.lspNotice.Get().message }).Style(
					theme.FontSize(12), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				subtleIconButton("lsp-notice-close", icon.Close, locales.Close(), func() {
					p.clearLSPNotice(paneKey)
				})
			})
		})
	})
}

func (p *Page) lspPickerOverlay(paneKey string) {
	open := ui.NewSignal(false)

	wantOpen := ui.NewMemo(func() bool {
		st := p.lspPicker.Get()
		return st.open && st.paneKey == paneKey
	})
	ui.Watch(wantOpen.Get, func(want, _ bool) {
		if open.Peek() != want {
			open.Set(want)
		}
	})
	ui.Watch(open.Get, func(isOpen, prev bool) {
		if prev && !isOpen {
			p.closeLSPPicker(paneKey)
		}
	})

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		rows := ui.NewMemoFunc(func() []lspPickerRow {
			st := p.lspPicker.Get()
			if !st.open || st.paneKey != paneKey {
				return nil
			}
			return p.buildLSPPickerRows(st, p.lspPickerQuery.Get())
		}, nil)

		totalCount := ui.NewMemo(func() int {
			st := p.lspPicker.Get()
			switch st.kind {
			case lspPickerLocations:
				return len(st.locations)
			case lspPickerSymbols:
				return len(st.symbols)
			case lspPickerDiagnostics:
				return len(st.diagnostics)
			default:
				return 0
			}
		})

		closeModal := func() {
			open.Set(false)
			p.closeLSPPicker(paneKey)
		}

		chooseRow := func(row lspPickerRow) {
			st := p.lspPicker.Peek()
			closeModal()
			switch row.kind {
			case lspPickerLocations:
				p.jumpToLSPLocation(paneKey, st.machineID, st.inPanel, row.loc)
			case lspPickerSymbols:
				p.jumpTo(paneKey, JumpLocation{
					MachineID: st.machineID,
					Path:      st.filePath,
					Line:      row.sym.line,
					Col:       row.sym.col,
					InPanel:   st.inPanel,
				})
			case lspPickerDiagnostics:
				p.jumpTo(paneKey, JumpLocation{
					MachineID: st.machineID,
					Path:      st.filePath,
					Line:      row.diag.line,
					Col:       row.diag.col,
					InPanel:   st.inPanel,
				})
			}
		}

		chooseCurrent := func() {
			list := rows.Peek()
			if len(list) == 0 {
				return
			}
			idx := min(max(p.lspPickerIndex.Peek(), 0), len(list)-1)
			chooseRow(list[idx])
		}

		move := func(delta int) {
			list := rows.Peek()
			if len(list) == 0 {
				return
			}
			idx := min(max(p.lspPickerIndex.Peek()+delta, 0), len(list)-1)
			p.lspPickerIndex.Set(idx)
			p.lspPickerReveal.Update(func(n uint64) uint64 { return n + 1 })
		}

		ui.Shortcut(0, ui.KeyDown, func() { move(1) })
		ui.Shortcut(ui.Ctrl, ui.KeyN, func() { move(1) })
		ui.Shortcut(0, ui.KeyUp, func() { move(-1) })
		ui.Shortcut(ui.Ctrl, ui.KeyP, func() { move(-1) })
		// j/k navigate when the filter input does not hold text focus.
		ui.Shortcut(0, ui.KeyJ, func() { move(1) })
		ui.Shortcut(0, ui.KeyK, func() { move(-1) })
		ui.Shortcut(0, ui.KeyEnter, chooseCurrent)

		backdrop.Style(s.Background(theme.Overlay), s.Justify(s.Start), s.Padding(68, 16, 24, 16))
		panel.Key("lsp-picker-panel").Label(func() string { return p.lspPicker.Get().title }).Style(
			s.Width(s.Fill), s.MaxWidth(600), s.MaxHeight(460), s.Radius(12),
			s.Background(theme.Popover), s.Overflow(s.Clip),
			theme.Floating(),
		)

		// Modal title bar with match count and close button.
		ui.Row().Key("lsp-picker-header").Style(
			s.Height(38), s.NoShrink(true), s.Padding(0, 10, 0, 14), s.Gap(8), s.Align(s.Center),
			s.Background(theme.Panel),
		).Children(func() {
			ui.Dynamic(func() {
				st := p.lspPicker.Get()
				switch st.kind {
				case lspPickerSymbols:
					ui.Icon(icon.Tasks).Style(s.Width(13), s.Height(13), s.TextColor(theme.Accent), s.NoShrink(true))
				case lspPickerDiagnostics:
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(theme.Danger), s.NoShrink(true))
				default:
					ui.Icon(icon.Search).Style(s.Width(13), s.Height(13), s.TextColor(theme.Accent), s.NoShrink(true))
				}
				ui.Text(st.title).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
				if st.filePath != "" && (st.kind == lspPickerSymbols || st.kind == lspPickerDiagnostics) {
					ui.Text(baseRemoteName(st.filePath)).Style(
						s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextFaint),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				}
			})
			ui.Spacer()
			ui.Text(func() string {
				shown := len(rows.Get())
				total := totalCount.Get()
				if p.lspPickerQuery.Get() != "" {
					return fmt.Sprintf("%d / %d", shown, total)
				}
				return locales.FilesLspCount(total)
			}).Style(
				theme.FontSize(11), s.FontWeight(500), s.TextColor(theme.TextMuted),
				s.FontFeatures("tnum"), s.Padding(2, 7), s.Radius(6), s.Background(theme.Chip),
				s.SingleLine(true), s.NoShrink(true),
			)
			subtleIconButton("lsp-picker-close", icon.Close, locales.Close(), closeModal)
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Divider))

		// Live filter input.
		placeholderFn := func() string {
			switch p.lspPicker.Get().kind {
			case lspPickerSymbols:
				return locales.FilesLspFilterSymbols()
			case lspPickerDiagnostics:
				return locales.FilesLspFilterDiagnostics()
			default:
				return locales.FilesLspFilterLocations()
			}
		}
		ui.Row().Key("lsp-picker-filter").Style(
			s.Height(40), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icon.Search).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextFaint), s.NoShrink(true))
			in := ui.TextInputBase(p.lspPickerQuery).Placeholder(placeholderFn).
				OnChange(func() {
					p.lspPickerIndex.Set(0)
					p.lspPickerReveal.Update(func(n uint64) uint64 { return n + 1 })
				}).
				OnSubmit(chooseCurrent)
			in.Key("lsp-picker-input").Label(placeholderFn).AutoFocus().Style(s.Grow(1), s.MinWidth(0), theme.FontSize(13))
			ui.Show(func() bool { return p.lspPickerQuery.Get() != "" }, func() {
				subtleIconButton("lsp-picker-clear", icon.Close, locales.ClearFilter(), func() {
					p.lspPickerQuery.Set("")
					p.lspPickerIndex.Set(0)
					p.lspPickerReveal.Update(func(n uint64) uint64 { return n + 1 })
				})
			})
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Divider))

		// Results list.
		ui.ScrollView().Key("lsp-picker-results").Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).Children(func() {
			ui.Dynamic(func() {
				list := rows.Get()
				if len(list) == 0 {
					ui.Row().Style(s.Padding(16, 12), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.FilesLspNoMatches()).Style(theme.FontSize(12.5), s.TextColor(theme.TextFaint))
					})
					return
				}
				queryActive := strings.TrimSpace(p.lspPickerQuery.Get()) != ""
				for i, row := range list {
					idx, cur := i, row
					el := ui.ButtonBase().Key(cur.key).Label(cur.label).Style(
						s.Width(s.Fill), s.Radius(7), s.Align(s.Stretch),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							if p.lspPickerIndex.Get() == idx {
								return s.Background(pal.RowSelected)
							}
							return s.Of(s.Background(s.Transparent), s.Hover(s.Background(pal.RowHover)))
						}),
					)
					ui.Effect(func() {
						_ = p.lspPickerReveal.Get()
						if p.lspPickerIndex.Get() == idx {
							el.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
					el.OnClick(func() { chooseRow(cur) })
					el.Children(func() {
						switch cur.kind {
						case lspPickerLocations:
							lspLocationRowContent(cur)
						case lspPickerSymbols:
							lspSymbolRowContent(cur.sym, queryActive)
						case lspPickerDiagnostics:
							lspDiagnosticRowContent(cur.diag)
						}
					})
				}
			})
		})

		// Footer keyboard hints.
		ui.Row().Style(
			s.Height(32), s.NoShrink(true), s.Padding(0, 14), s.Gap(14), s.Align(s.Center),
			s.Background(theme.Panel), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Divider),
		).Children(func() {
			for _, k := range [][2]string{
				{"↑↓", locales.PaletteMove()},
				{"↩", locales.FilesLspJump()},
				{"esc", locales.Close()},
			} {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					widget.Kbd(k[0])
					ui.Text(k[1]).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true))
				})
			}
		})
	})
}

func lspLocationRowContent(row lspPickerRow) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(6, 10), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			ui.Text(row.locBase).Style(
				s.Font("monospace"), theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text),
				s.SingleLine(true), s.NoShrink(true),
			)
			if row.locDir != "" {
				ui.Text(row.locDir).Style(
					s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
			} else {
				ui.Spacer()
			}
			ui.Text(row.locLineCol).Style(
				s.Font("monospace"), theme.FontSize(11), s.FontWeight(500), s.TextColor(theme.Accent),
				s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			)
		})
		if preview := strings.TrimSpace(row.loc.Preview); preview != "" {
			ui.Text(preview).Style(
				s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextMuted),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		}
	})
}

func lspSymbolRowContent(sym lspFlatSymbol, queryActive bool) {
	meta := lspSymbolKindMeta(sym.kind)
	indent := float32(0)
	if !queryActive && sym.depth > 0 {
		indent = float32(min(sym.depth, 6) * 14)
	}
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(30), s.Padding(4, 10, 4, 10+indent), s.Gap(8), s.Align(s.Center),
	).Children(func() {
		ui.Text(meta.badge).Style(
			s.Font("monospace"), theme.FontSize(10), s.FontWeight(600),
			s.MinWidth(44), s.TextAlign(s.Center), s.Padding(1, 5), s.Radius(4),
			s.SingleLine(true), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				col := symbolCategoryColor(pal, meta.cat)
				return s.Of(s.TextColor(col), s.Background(col.Alpha(0.14)))
			}),
		)
		ui.Text(sym.name).Style(
			s.Font("monospace"), theme.FontSize(12.5), s.FontWeight(500), s.TextColor(theme.Text),
			s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		sub := sym.detail
		if sub == "" && queryActive && sym.container != "" {
			sub = sym.container
		}
		if sub != "" {
			ui.Text(sub).Style(
				s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		} else {
			ui.Spacer()
		}
		ui.Text(":" + strconv.Itoa(sym.line)).Style(
			s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint),
			s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
		)
	})
}

func lspDiagnosticRowContent(d lspDiagItem) {
	badge, mark := diagSeverityBadge(d.severity)
	src := formatDiagnosticSource(d.source, d.code)
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(6, 10), s.Gap(8), s.Align(s.Start)).Children(func() {
		ui.Text(badge).Style(
			s.Font("monospace"), theme.FontSize(10), s.FontWeight(600),
			s.MinWidth(38), s.TextAlign(s.Center), s.Padding(1, 5), s.Radius(4),
			s.Margin(1, 0, 0, 0), s.SingleLine(true), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				col := mark.Color(pal)
				return s.Of(s.TextColor(col), s.Background(col.Alpha(0.15)))
			}),
		)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(d.message).Style(
				theme.FontSize(12.5), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			if src != "" {
				ui.Text(src).Style(
					s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"),
				)
			}
		})
		ui.Text(fmt.Sprintf("%d:%d", d.line, d.col)).Style(
			s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextMuted),
			s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
		)
	})
}

func symbolCategoryColor(pal *theme.Palette, cat uint8) s.Color {
	switch cat {
	case 1:
		return pal.Accent
	case 2:
		return pal.Success
	case 3:
		return pal.Attention
	default:
		return pal.TextMuted
	}
}

func diagSeverityBadge(sev int) (string, widget.Mark) {
	switch sev {
	case 1:
		return "ERR", widget.MarkBad
	case 2:
		return "WARN", widget.MarkWarn
	case 3:
		return "INFO", widget.MarkAccent
	case 4:
		return "HINT", widget.MarkQuiet
	default:
		return "INFO", widget.MarkAccent
	}
}

func (p *Page) buildLSPPickerRows(st lspPickerState, query string) []lspPickerRow {
	query = strings.TrimSpace(query)
	var out []lspPickerRow

	switch st.kind {
	case lspPickerLocations:
		scopeRoot := ""
		if p.machineID == st.machineID {
			scopeRoot = p.root
		}
		for i, loc := range st.locations {
			clean := cleanRemotePath(loc.Path)
			base := baseRemoteName(clean)
			dir := formatLocationDir(clean, scopeRoot)
			lineCol := fmt.Sprintf("%d:%d", max(1, loc.Range.Start.Line+1), max(1, loc.Range.Start.Character+1))
			row := lspPickerRow{
				key:        fmt.Sprintf("loc-%d-%s-%s", i, clean, lineCol),
				label:      fmt.Sprintf("%s %s %s", base, lineCol, strings.TrimSpace(loc.Preview)),
				kind:       lspPickerLocations,
				loc:        loc,
				locBase:    base,
				locDir:     dir,
				locLineCol: lineCol,
			}
			if query != "" {
				sc := lspFuzzyScore(query, base+" "+dir+" "+clean+" "+lineCol+" "+loc.Preview)
				if b := lspFuzzyScore(query, base); b >= 0 {
					sc = max(sc, b+50)
				}
				if sc < 0 {
					continue
				}
				row.score = sc
			}
			out = append(out, row)
		}
	case lspPickerSymbols:
		for i, sym := range st.symbols {
			meta := lspSymbolKindMeta(sym.kind)
			row := lspPickerRow{
				key:   fmt.Sprintf("sym-%d-%s-%d", i, sym.name, sym.line),
				label: fmt.Sprintf("%s %s :%d", meta.badge, sym.name, sym.line),
				kind:  lspPickerSymbols,
				sym:   sym,
			}
			if query != "" {
				sc := lspFuzzyScore(query, sym.name+" "+meta.badge+" "+sym.detail+" "+sym.container)
				if n := lspFuzzyScore(query, sym.name); n >= 0 {
					sc = max(sc, n+50)
				}
				if sc < 0 {
					continue
				}
				row.score = sc
			}
			out = append(out, row)
		}
	case lspPickerDiagnostics:
		for i, d := range st.diagnostics {
			badge, _ := diagSeverityBadge(d.severity)
			row := lspPickerRow{
				key:   fmt.Sprintf("diag-%d-%d:%d", i, d.line, d.col),
				label: fmt.Sprintf("%s %s %d:%d", badge, d.message, d.line, d.col),
				kind:  lspPickerDiagnostics,
				diag:  d,
			}
			if query != "" {
				sc := lspFuzzyScore(query, badge+" "+d.message+" "+d.source+" "+d.code)
				if sc < 0 {
					continue
				}
				row.score = sc
			}
			out = append(out, row)
		}
	}

	if query != "" {
		slices.SortStableFunc(out, func(a, b lspPickerRow) int { return b.score - a.score })
	}
	return out
}

func formatLocationDir(fullPath, scopeRoot string) string {
	if scopeRoot != "" {
		if rel, ok := relativeRemotePath(scopeRoot, fullPath); ok && rel != "" {
			parent := parentRemotePath(rel)
			if parent == rel {
				return ""
			}
			return parent
		}
	}
	parent := parentRemotePath(fullPath)
	if parent == fullPath {
		return ""
	}
	return parent
}

func lspFuzzyScore(query, text string) int {
	if query == "" {
		return 0
	}
	ql := strings.ToLower(query)
	tl := strings.ToLower(text)
	if idx := strings.Index(tl, ql); idx >= 0 {
		bonus := 200
		if idx == 0 {
			bonus += 40
		}
		return bonus - idx - len(tl)
	}
	q := []rune(ql)
	r := []rune(tl)
	score, qi, run := 0, 0, 0
	for i := 0; i < len(r) && qi < len(q); i++ {
		if q[qi] == ' ' {
			qi++
			continue
		}
		if r[i] == q[qi] {
			bonus := 1
			if i == 0 || !unicode.IsLetter(r[i-1]) && !unicode.IsDigit(r[i-1]) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
	}
	for qi < len(q) && q[qi] == ' ' {
		qi++
	}
	if qi < len(q) {
		return -1
	}
	return score*10 - len(r)
}
