package files

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

// CodeQuoteHost connects the file viewer's "Add to chat" workflow to project
// lookup, recent superchat tracking, and session composer attachment.
type CodeQuoteHost struct {
	ProjectForFile     func(machineID, filePath string) (protocol.Project, bool)
	RecentSuperchat    func(projectID string) string
	AttachToTask       func(taskID string, quote widget.CodeQuote, openChat bool)
	AttachToNewSession func(projectID string, quote widget.CodeQuote, openChat bool)
}

type codeQuotePickerState struct {
	open       bool
	seq        uint64
	paneKey    string
	quote      widget.CodeQuote
	project    protocol.Project
	hasProject bool
}

type codeQuoteTarget struct {
	key       string
	isNew     bool
	taskID    string
	projectID string
	title     string
	subtitle  string
	state     string
	when      string
	isRecent  bool
	score     int
}

// SetCodeQuoteHost configures the host callbacks used to attach code snippets
// from the file viewer to project superchats.
func (p *Page) SetCodeQuoteHost(h CodeQuoteHost) {
	p.quoteHost = h
}

func (p *Page) canAttachCodeQuote() bool {
	return p.quoteHost.AttachToTask != nil || p.quoteHost.AttachToNewSession != nil
}

// extractCodeQuote extracts the active editor selection as a CodeQuote, or falls
// back to the current cursor line when the selection is empty.
func extractCodeQuote(st *editor.State, machineID, filePath, relPath string) (widget.CodeQuote, bool) {
	if st == nil || st.Buffer == nil || filePath == "" {
		return widget.CodeQuote{}, false
	}
	buf := st.Buffer
	if buf.LineCount() == 0 || buf.Len() == 0 {
		return widget.CodeQuote{}, false
	}
	sel := st.Selection()
	startOff, endOff := sel.Start(), sel.End()
	var startLine, endLine int
	var snippet string

	if startOff < endOff {
		startPos := buf.Pos(startOff)
		endPos := buf.Pos(endOff)
		startLine = startPos.Line + 1
		endLine = endPos.Line + 1
		snippet = buf.Slice(startOff, endOff)
		// Linewise selections ending right after '\n' place endPos at Col 0 of the
		// following line; clamp EndLine back to the last included line.
		if endPos.Col == 0 && endPos.Line > startPos.Line {
			endLine = endPos.Line
			snippet = strings.TrimSuffix(snippet, "\n")
		}
	} else {
		cur := st.CursorPos()
		lineIdx := max(0, min(cur.Line, buf.LineCount()-1))
		startLine = lineIdx + 1
		endLine = startLine
		snippet = buf.Line(lineIdx)
	}

	return widget.CodeQuote{
		MachineID: machineID,
		FilePath:  cleanRemotePath(filePath),
		RelPath:   relPath,
		Language:  codeFenceLanguage(filePath),
		StartLine: startLine,
		EndLine:   endLine,
		Text:      snippet,
	}, true
}

func quoteRelativePath(projectRoot, filePath string) string {
	cleanFile := cleanRemotePath(filePath)
	cleanRoot := cleanRemotePath(projectRoot)
	if cleanRoot == "" || cleanFile == "" {
		return cleanFile
	}
	if rel, ok := relativeRemotePath(cleanRoot, cleanFile); ok && rel != "" {
		return rel
	}
	fileRel, fileHome := stripRemoteHome(cleanFile)
	rootRel, rootHome := stripRemoteHome(cleanRoot)
	if fileHome && rootHome {
		if rootRel == "" && fileRel != "" {
			return fileRel
		}
		if rel, ok := strings.CutPrefix(fileRel, rootRel+"/"); ok && rel != "" {
			return rel
		}
	}
	return cleanFile
}

func stripRemoteHome(p string) (string, bool) {
	if p == "~" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return rest, true
	}
	for _, base := range []string{"/Users/", "/home/"} {
		if rest, ok := strings.CutPrefix(p, base); ok {
			if rest == "" {
				return "", false
			}
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				return rest[slash+1:], true
			}
			return "", true
		}
	}
	if p == "/root" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(p, "/root/"); ok {
		return rest, true
	}
	return "", false
}

func codeFenceLanguage(filePath string) string {
	base := baseRemoteName(filePath)
	switch strings.ToLower(base) {
	case "dockerfile":
		return "dockerfile"
	case "makefile", "gnumakefile":
		return "makefile"
	}
	switch strings.ToLower(path.Ext(base)) {
	case ".go":
		return "go"
	case ".ts", ".mts", ".cts":
		return "ts"
	case ".tsx":
		return "tsx"
	case ".js", ".mjs", ".cjs":
		return "js"
	case ".jsx":
		return "jsx"
	case ".py", ".pyi":
		return "py"
	case ".rs":
		return "rust"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx":
		return "cpp"
	case ".json", ".jsonc":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".md", ".markdown", ".mdx":
		return "md"
	case ".sh", ".bash", ".zsh":
		return "sh"
	case ".sql":
		return "sql"
	case ".toml":
		return "toml"
	case ".css", ".scss":
		return "css"
	case ".html", ".htm":
		return "html"
	case ".xml", ".svg":
		return "xml"
	case ".java":
		return "java"
	case ".kt", ".kts":
		return "kotlin"
	case ".swift":
		return "swift"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".proto":
		return "proto"
	default:
		return ""
	}
}

func quoteDisplayRef(q widget.CodeQuote) string {
	disp := q.DisplayPath()
	if q.StartLine <= 0 {
		return disp
	}
	if q.EndLine > q.StartLine {
		return fmt.Sprintf("%s:%d-%d", disp, q.StartLine, q.EndLine)
	}
	return fmt.Sprintf("%s:%d", disp, q.StartLine)
}

func quoteLineCount(q widget.CodeQuote) int {
	if q.StartLine > 0 && q.EndLine >= q.StartLine {
		return q.EndLine - q.StartLine + 1
	}
	if q.Text == "" {
		return 0
	}
	return len(strings.Split(strings.TrimRight(q.Text, "\n"), "\n"))
}

func snippetPreviewLines(snippet string, maxLines int) ([]string, bool) {
	if maxLines <= 0 {
		return nil, false
	}
	raw := strings.TrimRight(snippet, "\r\n")
	lines := strings.Split(raw, "\n")
	truncated := len(lines) > maxLines
	if truncated {
		lines = lines[:maxLines]
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		if utf8.RuneCountInString(line) > 120 {
			r := []rune(line)
			line = string(r[:120]) + "…"
		}
		out[i] = line
	}
	return out, truncated
}

func (p *Page) openCodeQuotePicker(paneKey string) {
	if !p.canAttachCodeQuote() {
		return
	}
	resolved, ctx, st, ok := p.paneLSPContext(paneKey)
	if !ok {
		return
	}
	var proj protocol.Project
	var hasProj bool
	if p.quoteHost.ProjectForFile != nil {
		proj, hasProj = p.quoteHost.ProjectForFile(ctx.machineID, ctx.filePath)
	}
	relPath := cleanRemotePath(ctx.filePath)
	if hasProj && proj.Path != "" {
		relPath = quoteRelativePath(proj.Path, ctx.filePath)
	}
	q, ok := extractCodeQuote(st, ctx.machineID, ctx.filePath, relPath)
	if !ok {
		return
	}

	p.clearLSPNotice(resolved)
	nextSeq := p.quotePicker.Peek().seq + 1
	p.quotePickerQuery.Set("")
	p.quotePickerIndex.Set(0)
	p.quotePickerReveal.Update(func(n uint64) uint64 { return n + 1 })
	p.quotePicker.Set(codeQuotePickerState{
		open:       true,
		seq:        nextSeq,
		paneKey:    resolved,
		quote:      q,
		project:    proj,
		hasProject: hasProj,
	})
}

func (p *Page) closeCodeQuotePicker(paneKey string) {
	resolved := p.resolvePaneKey(paneKey)
	cur := p.quotePicker.Peek()
	if !cur.open {
		return
	}
	if paneKey != "" && cur.paneKey != resolved {
		return
	}
	p.quotePicker.Set(codeQuotePickerState{seq: cur.seq})
}

func (p *Page) buildCodeQuoteTargets(st codeQuotePickerState, query string) []codeQuoteTarget {
	query = strings.TrimSpace(query)
	projectID := ""
	if st.hasProject {
		projectID = st.project.ID
	}

	var recentID string
	if p.quoteHost.RecentSuperchat != nil {
		recentID = p.quoteHost.RecentSuperchat(projectID)
		if recentID == "" && !st.hasProject {
			recentID = p.quoteHost.RecentSuperchat("")
		}
	}

	var eligible []protocol.Task
	if p.quoteHost.AttachToTask != nil {
		for _, j := range p.rem.ProjectSessions(projectID) {
			if j.ParentSessionID != "" || j.State == protocol.TaskCancelled || !p.rem.TaskAccess(j).CanPrompt {
				continue
			}
			eligible = append(eligible, j)
		}
	}

	makeTaskTarget := func(j protocol.Task, recent bool) codeQuoteTarget {
		title := cmp.Or(j.Title, locales.SessionUntitled())
		sub := p.rem.TaskTargetLabel(j)
		if !st.hasProject && j.Project != "" {
			if sub != "" {
				sub = j.Project + " · " + sub
			} else {
				sub = j.Project
			}
		}
		when := ""
		if at := cmp.Or(j.UpdatedAt, j.CreatedAt); !at.IsZero() {
			when = text.Since(at)
		}
		return codeQuoteTarget{
			key:       "qtask-" + j.ID,
			taskID:    j.ID,
			projectID: j.ProjectID,
			title:     title,
			subtitle:  sub,
			state:     string(j.State),
			when:      when,
			isRecent:  recent,
		}
	}

	var ordered []codeQuoteTarget
	if recentID != "" {
		for _, j := range eligible {
			if j.ID == recentID {
				ordered = append(ordered, makeTaskTarget(j, true))
				break
			}
		}
	}
	for _, j := range eligible {
		if j.ID == recentID {
			continue
		}
		ordered = append(ordered, makeTaskTarget(j, false))
	}

	if p.quoteHost.AttachToNewSession != nil {
		newTitle := locales.ProjectNewSession()
		if st.hasProject && st.project.Name != "" {
			newTitle = locales.ProjectSessionHere(st.project.Name)
		}
		ordered = append(ordered, codeQuoteTarget{
			key:       "qnew-" + projectID,
			isNew:     true,
			projectID: projectID,
			title:     newTitle,
		})
	}

	if query == "" {
		return ordered
	}

	var filtered []codeQuoteTarget
	for _, tgt := range ordered {
		hay := tgt.title + " " + tgt.subtitle + " " + tgt.taskID
		if tgt.isNew {
			hay += " new session"
		}
		sc := lspFuzzyScore(query, hay)
		if t := lspFuzzyScore(query, tgt.title); t >= 0 {
			sc = max(sc, t+50)
		}
		if sc < 0 {
			continue
		}
		tgt.score = sc
		filtered = append(filtered, tgt)
	}
	slices.SortStableFunc(filtered, func(a, b codeQuoteTarget) int { return b.score - a.score })
	return filtered
}

func (p *Page) codeQuoteOverlay(paneKey string) {
	open := ui.NewSignal(false)
	remRev := widget.Track(p.rem)

	wantOpen := ui.NewMemo(func() bool {
		st := p.quotePicker.Get()
		return st.open && st.paneKey == paneKey
	})
	ui.Watch(wantOpen.Get, func(want, _ bool) {
		if open.Peek() != want {
			open.Set(want)
		}
	})
	ui.Watch(open.Get, func(isOpen, prev bool) {
		if prev && !isOpen {
			p.closeCodeQuotePicker(paneKey)
		}
	})

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		targets := ui.NewMemoFunc(func() []codeQuoteTarget {
			_ = remRev.Get()
			st := p.quotePicker.Get()
			if !st.open || st.paneKey != paneKey {
				return nil
			}
			return p.buildCodeQuoteTargets(st, p.quotePickerQuery.Get())
		}, nil)

		closeModal := func() {
			open.Set(false)
			p.closeCodeQuotePicker(paneKey)
		}

		attachTarget := func(tgt codeQuoteTarget, openChat bool) {
			st := p.quotePicker.Peek()
			q := st.quote
			closeModal()
			if tgt.isNew {
				if p.quoteHost.AttachToNewSession != nil {
					p.quoteHost.AttachToNewSession(tgt.projectID, q, openChat)
				}
			} else {
				if p.quoteHost.AttachToTask != nil {
					p.quoteHost.AttachToTask(tgt.taskID, q, openChat)
				}
			}
			if !openChat {
				p.showLSPNotice(paneKey, locales.FilesQuoteAddedTo(q.Label(), tgt.title))
			}
		}

		submitCurrent := func(openChat bool) {
			list := targets.Peek()
			if len(list) == 0 {
				return
			}
			idx := min(max(p.quotePickerIndex.Peek(), 0), len(list)-1)
			attachTarget(list[idx], openChat)
		}

		move := func(delta int) {
			list := targets.Peek()
			if len(list) == 0 {
				return
			}
			idx := min(max(p.quotePickerIndex.Peek()+delta, 0), len(list)-1)
			p.quotePickerIndex.Set(idx)
			p.quotePickerReveal.Update(func(n uint64) uint64 { return n + 1 })
		}

		ui.Shortcut(0, ui.KeyDown, func() { move(1) })
		ui.Shortcut(ui.Ctrl, ui.KeyN, func() { move(1) })
		ui.Shortcut(0, ui.KeyUp, func() { move(-1) })
		ui.Shortcut(ui.Ctrl, ui.KeyP, func() { move(-1) })
		ui.Shortcut(0, ui.KeyEnter, func() { submitCurrent(true) })
		ui.Shortcut(ui.Shift, ui.KeyEnter, func() { submitCurrent(false) })

		backdrop.Style(s.Background(theme.Overlay), s.Justify(s.Start), s.Padding(64, 16, 24, 16))
		panel.Key("code-quote-panel").Label(locales.FilesQuoteAddToChat()).Style(
			s.Width(s.Fill), s.MaxWidth(580), s.MaxHeight(520), s.Radius(12),
			s.Background(theme.Popover), s.Overflow(s.Clip),
			theme.Floating(),
		)

		// Header: chat icon + title + optional project chip + close button.
		ui.Row().Key("code-quote-header").Style(
			s.Height(40), s.NoShrink(true), s.Padding(0, 10, 0, 14), s.Gap(8), s.Align(s.Center),
			s.Background(theme.Panel),
		).Children(func() {
			ui.Icon(icon.Chat).Style(s.Width(13), s.Height(13), s.TextColor(theme.Accent), s.NoShrink(true))
			ui.Text(locales.FilesQuoteAddToChat()).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
			ui.Dynamic(func() {
				st := p.quotePicker.Get()
				if st.hasProject && st.project.Name != "" {
					widget.Chip(st.project.Name, widget.MarkQuiet)
				}
			})
			ui.Spacer()
			subtleIconButton("code-quote-close", icon.Close, locales.Close(), closeModal)
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Divider))

		// Code snippet preview card.
		ui.Dynamic(func() {
			st := p.quotePicker.Get()
			q := st.quote
			if q.FilePath == "" {
				return
			}
			lines, truncated := snippetPreviewLines(q.Text, 4)
			count := quoteLineCount(q)
			ui.Column().Key("code-quote-preview").Style(
				s.NoShrink(true), s.Padding(10, 14), s.Gap(6),
				s.Background(theme.Chrome), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Divider),
			).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Icon(icon.Doc).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextMuted), s.NoShrink(true))
					ui.Text(quoteDisplayRef(q)).Style(
						s.Font("monospace"), theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
					if count > 0 {
						ui.Text(locales.FilesQuoteLineCount(count)).Style(
							theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextMuted),
							s.FontFeatures("tnum"), s.Padding(1, 6), s.Radius(5), s.Background(theme.Chip),
							s.SingleLine(true), s.NoShrink(true),
						)
					}
				})
				ui.Column().Style(
					s.Padding(7, 10), s.Gap(2), s.Radius(6),
					s.Background(theme.Card), s.BorderWidth(1), s.BorderColor(theme.Divider),
				).Children(func() {
					for i, line := range lines {
						displayLine := line
						if displayLine == "" {
							displayLine = " "
						}
						ui.Text(displayLine).Key(i).Style(
							s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextMuted),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					}
					if truncated {
						ui.Text("…").Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true))
					}
				})
			})
		})

		// Filter input with Enter (add & open) and Shift+Enter (add & stay).
		ui.Row().Key("code-quote-filter").Style(
			s.Height(40), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icon.Search).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextFaint), s.NoShrink(true))
			in := ui.TextInputBase(p.quotePickerQuery).
				Placeholder(locales.FilesQuoteFilterPlaceholder()).
				OnChange(func() {
					p.quotePickerIndex.Set(0)
					p.quotePickerReveal.Update(func(n uint64) uint64 { return n + 1 })
				}).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						if k.Mods == ui.Shift {
							submitCurrent(false)
							return true
						}
						if k.Mods == 0 {
							submitCurrent(true)
							return true
						}
					}
					return false
				}).
				OnSubmit(func() { submitCurrent(true) })
			in.Key("code-quote-input").Label(locales.FilesQuoteFilterPlaceholder()).AutoFocus().Style(s.Grow(1), s.MinWidth(0), theme.FontSize(13))
			ui.Show(func() bool { return p.quotePickerQuery.Get() != "" }, func() {
				subtleIconButton("code-quote-clear", icon.Close, locales.ClearFilter(), func() {
					p.quotePickerQuery.Set("")
					p.quotePickerIndex.Set(0)
					p.quotePickerReveal.Update(func(n uint64) uint64 { return n + 1 })
				})
			})
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Divider))

		// Target superchats list.
		ui.ScrollView().Key("code-quote-results").Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).Children(func() {
			ui.Dynamic(func() {
				list := targets.Get()
				if len(list) == 0 {
					ui.Row().Style(s.Padding(16, 12), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.FilesQuoteNoMatches()).Style(theme.FontSize(12.5), s.TextColor(theme.TextFaint))
					})
					return
				}
				for i, tgt := range list {
					idx, cur := i, tgt
					el := ui.ButtonBase().Key(cur.key).Label(cur.title).Style(
						s.Width(s.Fill), s.Radius(7), s.Align(s.Stretch),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							if p.quotePickerIndex.Get() == idx {
								return s.Background(pal.RowSelected)
							}
							return s.Of(s.Background(s.Transparent), s.Hover(s.Background(pal.RowHover)))
						}),
					)
					ui.Effect(func() {
						_ = p.quotePickerReveal.Get()
						if p.quotePickerIndex.Get() == idx {
							el.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
					el.OnClick(func() { attachTarget(cur, true) })
					el.Children(func() {
						codeQuoteTargetRow(cur)
					})
				}
			})
		})

		// Footer: keyboard hints + Add & stay / Add & open chat buttons.
		ui.Row().Key("code-quote-footer").Style(
			s.Height(42), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
			s.Background(theme.Panel), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Divider),
		).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				for _, k := range [][2]string{
					{"↑↓", locales.PaletteMove()},
					{"⇧↩", locales.FilesQuoteAddStay()},
				} {
					ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
						widget.Kbd(k[0])
						ui.Text(k[1]).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true))
					})
				}
			})
			ui.Spacer()
			noTargets := func() bool { return len(targets.Get()) == 0 }
			widget.Button(locales.FilesQuoteAddStay(), widget.PlainButton, noTargets, func() {
				submitCurrent(false)
			})
			widget.Button(locales.FilesQuoteAddOpen(), widget.PrimaryButton, noTargets, func() {
				submitCurrent(true)
			})
		})
	})
}

func codeQuoteTargetRow(tgt codeQuoteTarget) {
	if tgt.isNew {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(34), s.Padding(6, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Plus).Style(s.Width(13), s.Height(13), s.TextColor(theme.Accent), s.NoShrink(true))
			ui.Text(tgt.title).Style(
				theme.FontSize(12.5), s.FontWeight(500), s.TextColor(theme.Accent),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})
		return
	}
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(40), s.Padding(6, 10), s.Gap(9), s.Align(s.Center)).Children(func() {
		widget.StatusIcon(tgt.state, false, 12)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(tgt.title).Style(
					theme.FontSize(12.5), s.FontWeight(500), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				if tgt.isRecent {
					widget.Chip(locales.FilesQuoteRecent(), widget.MarkAccent)
				}
			})
			if tgt.subtitle != "" {
				ui.Text(tgt.subtitle).Style(
					theme.FontSize(11), s.TextColor(theme.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
		if tgt.when != "" {
			ui.Text(tgt.when).Style(
				theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
				s.SingleLine(true), s.NoShrink(true),
			)
		}
	})
}
