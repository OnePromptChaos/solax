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

// ActiveChatTarget describes the promptable chat or draft session currently open
// in the left workbench group for one-click direct code-quote attachment.
type ActiveChatTarget struct {
	TaskID       string
	NewProjectID string
	IsNewSession bool
	Title        string
	Runtime      protocol.Kind
}

// CodeQuoteHost connects the file viewer's "Add to chat" workflow to project
// lookup, active-chat detection, recent superchat tracking, and composer attachment.
type CodeQuoteHost struct {
	ProjectForFile     func(machineID, filePath string) (protocol.Project, bool)
	ProjectsForFile    func(machineID, filePath string) []protocol.Project
	ActiveChat         func() (ActiveChatTarget, bool)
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
	projects   []protocol.Project
	hasProject bool
}

type codeQuoteTarget struct {
	key           string
	isNew         bool
	taskID        string
	projectID     string
	title         string
	subtitle      string
	runtime       protocol.Kind
	state         string
	when          string
	isRecent      bool
	fromWorkspace string
	score         int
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

func (p *Page) peekActiveChat() (ActiveChatTarget, bool) {
	if p.quoteHost.ActiveChat == nil {
		return ActiveChatTarget{}, false
	}
	type res struct {
		tgt ActiveChatTarget
		ok  bool
	}
	got := ui.Untrack(func() res {
		tgt, ok := p.quoteHost.ActiveChat()
		return res{tgt: tgt, ok: ok}
	})
	if !got.ok {
		return ActiveChatTarget{}, false
	}
	if got.tgt.IsNewSession {
		if p.quoteHost.AttachToNewSession == nil {
			return ActiveChatTarget{}, false
		}
		return got.tgt, true
	}
	if got.tgt.TaskID == "" || p.quoteHost.AttachToTask == nil {
		return ActiveChatTarget{}, false
	}
	return got.tgt, true
}

func (p *Page) extractPaneQuote(paneKey string) (string, widget.CodeQuote, []protocol.Project, bool) {
	resolved, ctx, st, ok := p.paneLSPContext(paneKey)
	if !ok {
		return "", widget.CodeQuote{}, nil, false
	}
	var projects []protocol.Project
	if p.quoteHost.ProjectsForFile != nil {
		projects = p.quoteHost.ProjectsForFile(ctx.machineID, ctx.filePath)
	}
	var proj protocol.Project
	var hasProj bool
	if len(projects) > 0 {
		proj = projects[0]
		hasProj = true
	} else if p.quoteHost.ProjectForFile != nil {
		proj, hasProj = p.quoteHost.ProjectForFile(ctx.machineID, ctx.filePath)
		if hasProj {
			projects = []protocol.Project{proj}
		}
	}
	relPath := cleanRemotePath(ctx.filePath)
	if hasProj && proj.Path != "" {
		relPath = quoteRelativePath(proj.Path, ctx.filePath)
	}
	q, ok := extractCodeQuote(st, ctx.machineID, ctx.filePath, relPath)
	if !ok {
		return "", widget.CodeQuote{}, nil, false
	}
	return resolved, q, projects, true
}

// addCodeQuoteToActiveOrPick attaches the selection directly to the active
// left-pane chat when one is open, or opens the target picker modal otherwise.
func (p *Page) addCodeQuoteToActiveOrPick(paneKey string) {
	if !p.canAttachCodeQuote() {
		return
	}
	if tgt, ok := p.peekActiveChat(); ok {
		resolved, q, _, ok := p.extractPaneQuote(paneKey)
		if !ok {
			return
		}
		if tgt.IsNewSession {
			p.quoteHost.AttachToNewSession(tgt.NewProjectID, q, false)
		} else {
			p.quoteHost.AttachToTask(tgt.TaskID, q, false)
		}
		targetName := cmp.Or(tgt.Title, locales.SessionUntitled())
		p.showLSPNotice(resolved, locales.FilesQuoteAddedTo(q.Label(), targetName))
		return
	}
	p.openCodeQuotePicker(paneKey)
}

func (p *Page) openCodeQuotePicker(paneKey string) {
	if !p.canAttachCodeQuote() {
		return
	}
	resolved, q, projects, ok := p.extractPaneQuote(paneKey)
	if !ok {
		return
	}
	var proj protocol.Project
	hasProj := len(projects) > 0
	if hasProj {
		proj = projects[0]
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
		projects:   projects,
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
	projects := st.projects
	if len(projects) == 0 && st.hasProject {
		projects = []protocol.Project{st.project}
	}
	primaryID := ""
	if len(projects) > 0 {
		primaryID = projects[0].ID
	}

	promptableFor := func(projectID string) []protocol.Task {
		if p.quoteHost.AttachToTask == nil {
			return nil
		}
		var out []protocol.Task
		for _, j := range p.rem.ProjectSessions(projectID) {
			if j.ParentSessionID != "" || j.State == protocol.TaskCancelled || !p.rem.TaskAccess(j).CanPrompt {
				continue
			}
			out = append(out, j)
		}
		return out
	}

	var eligible []protocol.Task
	var recentID string
	var fromWorkspace string

	if len(projects) > 0 {
		// 1. Prefer the primary project's own root superchats strictly when present.
		eligible = promptableFor(primaryID)
		if len(eligible) > 0 {
			if p.quoteHost.RecentSuperchat != nil {
				recentID = p.quoteHost.RecentSuperchat(primaryID)
			}
		} else {
			// 2. When the primary project has 0 sessions, fall back to the nearest
			// enclosing workspace project (deepest-first) that has eligible superchats.
			for _, enc := range projects[1:] {
				encSessions := promptableFor(enc.ID)
				if len(encSessions) == 0 {
					continue
				}
				eligible = encSessions
				fromWorkspace = cmp.Or(enc.Name, enc.ID)
				if p.quoteHost.RecentSuperchat != nil {
					recentID = p.quoteHost.RecentSuperchat(enc.ID)
					if recentID == "" {
						if globalID := p.quoteHost.RecentSuperchat(""); globalID != "" {
							for _, j := range encSessions {
								if j.ID == globalID {
									recentID = globalID
									break
								}
							}
						}
					}
				}
				break
			}
		}
	} else {
		eligible = promptableFor("")
		if p.quoteHost.RecentSuperchat != nil {
			recentID = p.quoteHost.RecentSuperchat("")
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
			key:           "qtask-" + j.ID,
			taskID:        j.ID,
			projectID:     j.ProjectID,
			title:         title,
			subtitle:      sub,
			runtime:       p.rem.TaskRuntime(j),
			state:         string(j.State),
			when:          when,
			isRecent:      recent,
			fromWorkspace: fromWorkspace,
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
			key:       "qnew-" + primaryID,
			isNew:     true,
			projectID: primaryID,
			title:     newTitle,
		})
	}

	if query == "" {
		return ordered
	}

	var filtered []codeQuoteTarget
	for _, tgt := range ordered {
		hay := tgt.title + " " + tgt.subtitle + " " + tgt.taskID + " " + tgt.fromWorkspace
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
			s.Width(s.Fill), s.MaxWidth(480), s.MaxHeight(440), s.Radius(10),
			s.Background(theme.Popover), s.BorderWidth(1), s.BorderColor(theme.Divider),
			s.Overflow(s.Clip), theme.Floating(),
		)

		// Unified compact top header + single recessed quote snippet card.
		ui.Row().Key("code-quote-header").Style(
			s.NoShrink(true), s.Padding(11, 10, 8, 14), s.Gap(7), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icon.Chat).Style(s.Width(13), s.Height(13), s.TextColor(theme.Accent), s.NoShrink(true))
			ui.Text(locales.FilesQuoteAddToChat()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
			ui.Dynamic(func() {
				st := p.quotePicker.Get()
				if st.hasProject && st.project.Name != "" {
					ui.Text(st.project.Name).Style(
						theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextMuted),
						s.Padding(1, 6), s.Radius(5), s.Background(theme.Chip), s.SingleLine(true), s.NoShrink(true),
					)
				}
			})
			ui.Spacer()
			subtleIconButton("code-quote-close", icon.Close, locales.Close(), closeModal)
		})

		ui.Dynamic(func() {
			st := p.quotePicker.Get()
			q := st.quote
			if q.FilePath == "" {
				return
			}
			lines, truncated := snippetPreviewLines(q.Text, 3)
			count := quoteLineCount(q)
			extColor := quoteFileIconColor(q.FilePath)
			ui.Column().Key("code-quote-preview").Style(
				s.NoShrink(true), s.Margin(0, 12, 10, 12), s.Padding(8, 10), s.Gap(4), s.Radius(7),
				s.Background(theme.Card), s.BorderWidth(1),
				s.Dynamic(func() s.Attr { return s.BorderColor(theme.For().Divider.Alpha(0.75)) }),
			).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Icon(icon.Doc).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(func() s.Color {
						if extColor != nil {
							return extColor(theme.For())
						}
						return theme.For().TextMuted
					}))
					ui.Text(quoteDisplayRef(q)).Style(
						s.Font("monospace"), theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
					if count > 0 {
						ui.Text(locales.FilesQuoteLineCount(count)).Style(
							theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
							s.SingleLine(true), s.NoShrink(true),
						)
					}
				})
				ui.Column().Style(s.Gap(1), s.MinWidth(0)).Children(func() {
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

		// Seamless filter input row.
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(func() s.Color {
			return theme.For().Divider.Alpha(0.7)
		}))
		ui.Row().Key("code-quote-filter").Style(
			s.Height(34), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icon.Search).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint), s.NoShrink(true))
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
			in.Key("code-quote-input").Label(locales.FilesQuoteFilterPlaceholder()).AutoFocus().Style(s.Grow(1), s.MinWidth(0), theme.FontSize(12.5))
			ui.Show(func() bool { return p.quotePickerQuery.Get() != "" }, func() {
				subtleIconButton("code-quote-clear", icon.Close, locales.ClearFilter(), func() {
					p.quotePickerQuery.Set("")
					p.quotePickerIndex.Set(0)
					p.quotePickerReveal.Update(func(n uint64) uint64 { return n + 1 })
				})
			})
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(func() s.Color {
			return theme.For().Divider.Alpha(0.45)
		}))

		// Target superchats list.
		ui.ScrollView().Key("code-quote-results").Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).Children(func() {
			ui.Dynamic(func() {
				st := p.quotePicker.Get()
				query := strings.TrimSpace(p.quotePickerQuery.Get())
				list := targets.Get()
				if len(list) == 0 {
					ui.Row().Style(s.Padding(16, 12), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.FilesQuoteNoMatches()).Style(theme.FontSize(12), s.TextColor(theme.TextFaint))
					})
					return
				}

				hasTaskRows := false
				for _, tgt := range list {
					if !tgt.isNew {
						hasTaskRows = true
						break
					}
				}
				if !hasTaskRows && query == "" && st.hasProject && st.project.Name != "" {
					ui.Row().Style(s.Padding(4, 10, 6, 10)).Children(func() {
						ui.Text(locales.FilesQuoteNoSessions(st.project.Name)).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true))
					})
				}

				shownWorkspaceHeader := false
				seenTask := false
				for i, tgt := range list {
					idx, cur := i, tgt
					if !cur.isNew && cur.fromWorkspace != "" && !shownWorkspaceHeader {
						shownWorkspaceHeader = true
						ui.Row().Style(s.Padding(3, 10, 4, 10)).Children(func() {
							ui.Text(locales.FilesQuoteFromWorkspace(cur.fromWorkspace)).Style(
								theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true),
							)
						})
					}
					if cur.isNew && seenTask {
						ui.Box().Style(s.Height(1), s.Margin(4, 8), s.NoShrink(true), s.Background(func() s.Color {
							return theme.For().Divider.Alpha(0.55)
						}))
					}
					if !cur.isNew {
						seenTask = true
					}

					el := ui.ButtonBase().Key(cur.key).Label(cur.title).Style(
						s.Width(s.Fill), s.Radius(7), s.Align(s.Stretch), s.BorderWidth(1),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							if p.quotePickerIndex.Get() == idx {
								return s.Of(
									s.Background(pal.Accent.Alpha(0.13)),
									s.BorderColor(pal.Accent.Alpha(0.28)),
								)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.BorderColor(s.Transparent),
								s.Hover(s.Background(pal.RowHover)),
							)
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
						codeQuoteTargetRow(cur, func() bool { return p.quotePickerIndex.Get() == idx })
					})
				}
			})
		})

		// Slim balanced footer: quiet key hints + compact 26px buttons.
		ui.Row().Key("code-quote-footer").Style(
			s.Height(38), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
			s.Background(theme.Panel), s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr { return s.BorderColor(theme.For().Divider.Alpha(0.6)) }),
		).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				for _, k := range [][2]string{
					{"↵", locales.FilesQuoteKeyOpen()},
					{"⇧↵", locales.FilesQuoteKeyStay()},
				} {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						widget.Kbd(k[0])
						ui.Text(k[1]).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true))
					})
				}
			})
			ui.Spacer()
			noTargets := func() bool { return len(targets.Get()) == 0 }
			quoteFooterButton("code-quote-stay", locales.FilesQuoteAddStay(), false, noTargets, func() {
				submitCurrent(false)
			})
			quoteFooterButton("code-quote-open", locales.FilesQuoteAddOpen(), true, noTargets, func() {
				submitCurrent(true)
			})
		})
	})
}

func quoteFooterButton(key, label string, primary bool, disabled func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Disabled(disabled).Style(
		s.Height(26), s.Padding(0, 10), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Disabled(s.Opacity(0.45)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if primary {
				return s.Of(
					s.Background(pal.Accent),
					s.TextColor(pal.OnSolid),
					s.Hover(s.Background(pal.Accent.Alpha(0.88))),
				)
			}
			return s.Of(
				s.Background(pal.Control),
				s.BorderWidth(1), s.BorderColor(pal.Divider),
				s.TextColor(pal.Text),
				s.Hover(s.Background(pal.ControlHover)),
			)
		}),
	).Children(func() {
		ui.Text(label).Style(theme.FontSize(11.5), s.FontWeight(500), s.SingleLine(true))
	}).OnClick(onClick)
}

func codeQuoteTargetRow(tgt codeQuoteTarget, selected func() bool) {
	if tgt.isNew {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(32), s.Padding(5, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Plus).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(func() s.Color {
				pal := theme.For()
				if selected() {
					return pal.Accent
				}
				return pal.TextMuted
			}))
			ui.Text(tgt.title).Style(
				theme.FontSize(12), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				s.TextColor(func() s.Color {
					pal := theme.For()
					if selected() {
						return pal.Text
					}
					return pal.TextMuted
				}),
			)
		})
		return
	}
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(36), s.Padding(6, 10), s.Gap(9), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			ui.Icon(icon.Runtime(tgt.runtime)).Style(s.Width(14), s.Height(14), s.TextColor(func() s.Color {
				pal := theme.For()
				if selected() {
					return pal.Text
				}
				return pal.TextMuted
			}))
			if tgt.state == string(protocol.TaskRunning) || tgt.state == string(protocol.TaskQueued) || tgt.state == string(protocol.TaskFailed) {
				isFailed := tgt.state == string(protocol.TaskFailed)
				ui.Box().Style(
					s.Position(s.Absolute), s.Right(-1), s.Bottom(-1),
					s.Width(6), s.Height(6), s.Radius(3),
					s.BorderWidth(1), s.BorderColor(theme.Popover),
					s.Background(func() s.Color {
						pal := theme.For()
						if isFailed {
							return pal.Danger
						}
						return pal.Success
					}),
				)
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(tgt.title).Style(
					theme.FontSize(12.5), s.FontWeight(500), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				if tgt.isRecent {
					ui.Text(locales.FilesQuoteRecent()).Style(
						theme.FontSize(10), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true),
						s.Padding(1, 5), s.Radius(4),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							return s.Of(s.Background(pal.Accent.Alpha(0.12)), s.TextColor(pal.Accent))
						}),
					)
				}
				if tgt.fromWorkspace != "" {
					ui.Text(tgt.fromWorkspace).Style(
						theme.FontSize(10), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true),
						s.Padding(1, 5), s.Radius(4), s.Background(theme.Chip), s.TextColor(theme.TextMuted),
					)
				}
			})
			if tgt.subtitle != "" {
				ui.Text(tgt.subtitle).Style(
					theme.FontSize(11), s.TextColor(theme.TextFaint),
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

func quoteFileIconColor(fp string) func(*theme.Palette) s.Color {
	switch strings.ToLower(path.Ext(strings.TrimSpace(fp))) {
	case ".go":
		return func(pal *theme.Palette) s.Color {
			if pal.Dark {
				return s.Hex("#4ec9e1")
			}
			return s.Hex("#007d9c")
		}
	case ".md", ".markdown":
		return func(pal *theme.Palette) s.Color { return pal.Accent }
	case ".json", ".yaml", ".yml", ".toml":
		return func(pal *theme.Palette) s.Color { return pal.Attention }
	case ".ts", ".tsx":
		return func(pal *theme.Palette) s.Color {
			if pal.Dark {
				return s.Hex("#60a5fa")
			}
			return s.Hex("#2563eb")
		}
	case ".js", ".jsx", ".mjs", ".cjs":
		return func(pal *theme.Palette) s.Color {
			if pal.Dark {
				return s.Hex("#e5c07b")
			}
			return s.Hex("#a16207")
		}
	default:
		return nil
	}
}
