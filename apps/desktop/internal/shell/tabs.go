package shell

import (
	"math"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	maxTabs = 12

	tabHeight        float32 = 26
	tabMaxWidth      float32 = 180
	tabMinWidth      float32 = 64
	tabRowGap        float32 = 2
	tabItemGap       float32 = 3
	tabSepWidth      float32 = 1
	tabBarPadX       float32 = 12
	tabBarFallbackW  float32 = 900
	tabScrollMaxH    float32 = 132
	tabLabelFont     float32 = 12
	tabChromeWidth   float32 = 54
	tabActionReserve float32 = 30
)

type tabBarRows struct {
	all          []string
	rows         [][]int
	actionOwnRow bool
}

func tabBarRowsEqual(a, b tabBarRows) bool {
	if a.actionOwnRow != b.actionOwnRow || !slices.Equal(a.all, b.all) || len(a.rows) != len(b.rows) {
		return false
	}
	for i := range a.rows {
		if !slices.Equal(a.rows[i], b.rows[i]) {
			return false
		}
	}
	return true
}

func estimateTabWidth(title string, measure func(string) float32) float32 {
	w := float32(math.Ceil(float64(measure(title)))) + tabChromeWidth
	if w < tabMinWidth {
		return tabMinWidth
	}
	if w > tabMaxWidth {
		return tabMaxWidth
	}
	return w
}

// computeTabRows packs tabs left-to-right into wrapped rows that fit within barW
// without clipping any tab, and reports whether a trailing action icon fits on the last row.
func computeTabRows(barW float32, tabs []string, widths []float32, hasAction bool) tabBarRows {
	n := len(tabs)
	if n == 0 {
		return tabBarRows{}
	}
	if barW <= 0 {
		barW = tabBarFallbackW
	}
	avail := max(barW-tabBarPadX, tabMaxWidth)
	pairGap := 2*tabItemGap + tabSepWidth

	var rows [][]int
	var cur []int
	var curW float32
	for i := range n {
		w := widths[i]
		if len(cur) == 0 {
			cur = append(cur, i)
			curW = w
			continue
		}
		step := pairGap + w
		if curW+step > avail {
			rows = append(rows, cur)
			cur = []int{i}
			curW = w
			continue
		}
		cur = append(cur, i)
		curW += step
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	actionOwnRow := hasAction && curW+tabActionReserve > avail
	return tabBarRows{
		all:          slices.Clone(tabs),
		rows:         rows,
		actionOwnRow: actionOwnRow,
	}
}

type tabInfo struct {
	title     string
	svg       *ui.SVG
	iconColor func(*theme.Palette) s.Color
	state     string
}

func isSingletonTab(p string) bool {
	return p == route.Settings || p == route.NewSession
}

// tabKey returns the canonical identity of a tab slot so singleton routes and
// file routes at different line or column positions reuse the same tab.
func tabKey(loc string) string {
	p := pathOf(loc)
	if isSingletonTab(p) {
		return p
	}
	if p == route.File {
		if machine, fp, ok := route.ParseFileTab(loc); ok {
			return route.FileTab(machine, fp)
		}
	}
	return loc
}

func sameTab(a, b string) bool {
	return a == b || tabKey(a) == tabKey(b)
}

func (sh *Shell) syncTab(loc string) {
	p := pathOf(loc)
	if loc == "" || p == route.Chat || p == route.Home || isEditorRoute(loc) || (p == route.Settings && sh.openSettings != nil) {
		return
	}
	tabs := slices.Clone(sh.tabs.Peek())
	if idx := slices.IndexFunc(tabs, func(t string) bool { return sameTab(t, loc) }); idx >= 0 {
		if tabs[idx] != loc {
			tabs[idx] = loc
			sh.tabs.Set(tabs)
		}
		return
	}
	tabs = append(tabs, loc)
	if len(tabs) > maxTabs {
		tabs = tabs[len(tabs)-maxTabs:]
	}
	sh.tabs.Set(tabs)
}

func (sh *Shell) CloseTab(loc string) {
	if isEditorRoute(loc) {
		tabs := slices.Clone(sh.editor.tabs.Peek())
		i := slices.IndexFunc(tabs, func(t string) bool { return sameTab(t, loc) })
		if i < 0 {
			return
		}
		closed := tabs[i]
		tabs = slices.Delete(tabs, i, i+1)
		if len(tabs) == 0 {
			sh.editor.clear()
			sh.activeGroup.Set(groupMain)
			sh.persistPlace()
			return
		}
		sh.editor.tabs.Set(tabs)
		if rt := sh.editor.router.Peek(); rt != nil && sameTab(ui.Untrack(rt.Location), closed) {
			next := tabs[min(i, len(tabs)-1)]
			rt.Replace(next)
		}
		sh.persistPlace()
		return
	}
	tabs := slices.Clone(sh.tabs.Peek())
	i := slices.IndexFunc(tabs, func(t string) bool { return sameTab(t, loc) })
	if i < 0 {
		return
	}
	closed := tabs[i]
	delete(sh.promoted, pathOf(closed))
	tabs = slices.Delete(tabs, i, i+1)
	if len(tabs) == 0 {
		sh.tabs.Set(nil)
		sh.main.Peek().Replace(route.Home)
		sh.persistPlace()
		return
	}
	sh.tabs.Set(tabs)
	if sameTab(sh.Location(), closed) {
		next := tabs[min(i, len(tabs)-1)]
		sh.main.Peek().Replace(next)
	}
	sh.persistPlace()
}

func (sh *Shell) PromotePanel() {
	loc, ok := sh.panel.peekLocation()
	if !ok || loc == "" {
		return
	}
	if route.IsTaskInfo(loc) {
		loc = pathOf(loc)
	}
	sh.OpenInTab(loc)
	sh.panel.close()
}

func (sh *Shell) OpenSession(taskID string) {
	if sh.closeSettings != nil {
		sh.closeSettings()
	}
	sh.activeGroup.Set(groupMain)
	loc := route.Task(taskID)
	if current, shown := sh.Panel(); shown && pathOf(current) == loc {
		sh.panel.close()
	}
	if pathOf(sh.Location()) == route.NewSession {
		sh.promoted[pathOf(loc)] = true
		tabs := slices.Clone(sh.tabs.Peek())
		if idx := slices.IndexFunc(tabs, func(t string) bool { return pathOf(t) == route.NewSession }); idx >= 0 {
			if existing := slices.Index(tabs, loc); existing >= 0 {
				tabs = slices.Delete(tabs, idx, idx+1)
			} else {
				tabs[idx] = loc
			}
			sh.tabs.Set(tabs)
		} else {
			sh.syncTab(loc)
		}
		sh.main.Peek().Replace(loc)
		sh.persistPlace()
		return
	}
	sh.OpenInTab(loc)
}

func (sh *Shell) OpenInTab(loc string) {
	if loc == "" {
		return
	}
	if pathOf(loc) == route.Settings && sh.openSettings != nil {
		sh.openSettings(route.SettingsSectionOf(loc))
		return
	}
	if sh.closeSettings != nil {
		sh.closeSettings()
	}
	if isEditorRoute(loc) {
		sh.openEditor(loc, false)
		return
	}
	if sh.paneOf(loc) == Detail {
		sh.promoted[pathOf(loc)] = true
	}
	sh.activeGroup.Set(groupMain)
	sh.syncTab(loc)
	sh.main.Peek().Push(loc)
}

func (sh *Shell) Tabs() []string { return slices.Clone(sh.tabs.Peek()) }

func (sh *Shell) tabBar(remRev *ui.Signal[uint64]) {
	var trailing func()
	if sh.onNewTab != nil {
		trailing = sh.newTabButton
	}
	sh.renderTabBar(
		"tabs",
		remRev,
		sh.tabs.Get,
		func() string { return sh.main.Get().Location() },
		func(target string) {
			sh.activeGroup.Set(groupMain)
			if sh.Location() != target {
				sh.main.Peek().Push(target)
			}
		},
		sh.CloseTab,
		trailing,
	)
}

func (sh *Shell) editorTabBar(remRev *ui.Signal[uint64]) {
	sh.renderTabBar(
		"editor-tabs",
		remRev,
		sh.editor.tabs.Get,
		sh.editor.location,
		func(target string) {
			sh.activeGroup.Set(groupEditor)
			if rt := sh.editor.router.Peek(); rt != nil && ui.Untrack(rt.Location) != target {
				rt.Push(target)
			}
		},
		sh.CloseTab,
		sh.closeEditorGroupButton,
	)
}

func (sh *Shell) renderTabBar(
	barKey string,
	remRev *ui.Signal[uint64],
	tabs func() []string,
	curLoc func() string,
	onSelect func(string),
	onClose func(string),
	trailing func(),
) {
	ui.Show(func() bool { return len(tabs()) > 0 }, func() {
		ctx := ui.Current()
		ui.Column().Key(barKey+"-wrap").Style(s.NoShrink(true), s.Background(theme.Panel)).Children(func() {
			host := ui.Column().Key(barKey).Style(s.Width(s.Fill), s.Padding(4, 6), s.NoShrink(true))
			size := host.Size()
			layout := ui.NewMemoFunc(func() tabBarRows {
				_ = remRev.Get()
				list := tabs()
				font := s.FontSize(theme.FontPoints(tabLabelFont))
				measure := func(title string) float32 {
					return ctx.ShapeText(title, font, 0).Width
				}
				widths := make([]float32, len(list))
				for i, loc := range list {
					widths[i] = estimateTabWidth(sh.tabMeta(loc).title, measure)
				}
				return computeTabRows(size.Get().Width, list, widths, trailing != nil)
			}, tabBarRowsEqual)

			host.Children(func() {
				ui.ScrollView().Key(barKey+"-scroll").Style(s.Width(s.Fill), s.MaxHeight(tabScrollMaxH)).Children(func() {
					ui.Dynamic(func() {
						_ = remRev.Get()
						cur := curLoc()
						lay := layout.Get()
						ui.Column().Style(s.Width(s.Fill), s.Gap(tabRowGap)).Children(func() {
							for rIdx, row := range lay.rows {
								isLast := rIdx == len(lay.rows)-1
								ui.Row().Key(barKey+"-row-"+strconv.Itoa(rIdx)).Style(
									s.Width(s.Fill), s.Height(tabHeight), s.Gap(tabItemGap), s.Align(s.Center),
								).Children(func() {
									for pos, idx := range row {
										loc := lay.all[idx]
										active := sameTab(cur, loc)
										if pos > 0 {
											prevActive := sameTab(cur, lay.all[row[pos-1]])
											tabSeparator(!prevActive && !active)
										}
										sh.tabPill(barKey, loc, active, onSelect, onClose)
									}
									if isLast && trailing != nil && !lay.actionOwnRow {
										ui.Spacer()
										trailing()
									}
								})
							}
							if trailing != nil && lay.actionOwnRow {
								ui.Row().Key(barKey+"-row-actions").Style(
									s.Width(s.Fill), s.Height(tabHeight), s.Align(s.Center), s.Justify(s.End),
								).Children(func() {
									trailing()
								})
							}
						})
					})
				})
			})
			ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(func() s.Color {
				return theme.For().Divider.Alpha(0.75)
			}))
		})
	})
}

func tabSeparator(visible bool) {
	ui.Box().Style(
		s.Width(tabSepWidth), s.Height(14), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			if !visible {
				return s.Background(s.Transparent)
			}
			return s.Background(theme.For().Divider.Alpha(0.55))
		}),
	)
}

func (sh *Shell) newTabButton() {
	ui.ButtonBase().Key("tab-new").Label(locales.ProjectNewSession()).Tooltip(locales.ProjectNewSession()).Style(
		s.Width(24), s.Height(24), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(icon.Plus).Style(s.Width(13), s.Height(13))
	}).OnClick(sh.onNewTab)
}

func (sh *Shell) closeEditorGroupButton() {
	ui.ButtonBase().Key("editor-close-group").Label(locales.Close()).Tooltip(locales.Close()).Style(
		s.Width(24), s.Height(24), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(icon.Close).Style(s.Width(11), s.Height(11))
	}).OnClick(sh.CloseEditorGroup)
}

func (sh *Shell) tabPill(barKey, loc string, active bool, onSelect, onClose func(string)) {
	info := sh.tabMeta(loc)
	target := loc
	canClose := onClose != nil
	hovered := ui.NewSignal(false)
	var rowIn, selIn, closeIn bool
	syncHover := func() { hovered.Set(rowIn || selIn || closeIn) }

	ui.Row().Key(barKey+"-tab-"+loc).Style(
		s.Height(tabHeight), s.MaxWidth(tabMaxWidth), s.Radius(6), s.NoShrink(true),
		s.Align(s.Center), s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(
					s.Background(pal.Card),
					s.BorderWidth(1), s.BorderColor(pal.Divider.Alpha(0.85)),
					s.TextColor(pal.Text),
				)
			}
			bg := s.Transparent
			fg := pal.TextMuted
			if hovered.Get() {
				bg = pal.RowHover
				fg = pal.Text
			}
			return s.Of(
				s.Background(bg),
				s.BorderWidth(1), s.BorderColor(s.Transparent),
				s.TextColor(fg),
			)
		}),
	).OnHover(func(in bool) {
		rowIn = in
		syncHover()
	}).Children(func() {
		padRight := float32(8)
		if canClose {
			padRight = 3
		}
		ui.ButtonBase().Key(barKey+"-sel-"+loc).Label(info.title).Role(ui.RoleTab).Selected(active).Style(
			s.Height(tabHeight), s.Padding(0, padRight, 0, 8), s.Gap(6), s.Radius(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				col := pal.TextMuted
				if active || hovered.Get() {
					col = pal.Text
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(col),
					s.Checked(s.Background(s.Transparent), s.TextColor(pal.Text)),
					s.Hover(s.Background(s.Transparent), s.TextColor(pal.Text)),
				)
			}),
		).OnHover(func(in bool) {
			selIn = in
			syncHover()
		}).Children(func() {
			if info.state != "" {
				widget.StatusIcon(info.state, false, 11)
			} else if info.svg != nil {
				if info.iconColor != nil {
					colorFn := info.iconColor
					ui.Icon(info.svg).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(func() s.Color {
						return colorFn(theme.For())
					}))
				} else {
					ui.Icon(info.svg).Style(s.Width(13), s.Height(13), s.NoShrink(true))
				}
			}
			weight := s.FontWeight(400)
			if active {
				weight = s.FontWeight(500)
			}
			ui.Text(info.title).Style(
				theme.FontSize(tabLabelFont), weight, s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
		}).OnClick(func() {
			if onSelect != nil {
				onSelect(target)
			}
		})

		if canClose {
			ui.ButtonBase().Key(barKey+"-close-"+loc).Label(locales.CloseTab()).Tooltip(locales.CloseTab()).Style(
				s.Width(18), s.Height(18), s.Margin(0, 4, 0, 0), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Opacity(func() float32 {
					if active || hovered.Get() {
						return 1
					}
					return 0
				}),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
				}),
			).OnHover(func(in bool) {
				closeIn = in
				syncHover()
			}).Children(func() {
				ui.Icon(icon.Close).Style(s.Width(9), s.Height(9))
			}).OnClick(func() { onClose(target) })
		}
	})
}

func (sh *Shell) tabMeta(loc string) tabInfo {
	u, err := url.Parse(loc)
	p := pathOf(loc)
	var q url.Values
	if err == nil {
		q = u.Query()
	}
	switch {
	case strings.HasPrefix(p, "/chat/"):
		id, _ := url.PathUnescape(strings.TrimPrefix(p, "/chat/"))
		if ch, ok := sh.rem.Chat(id); ok {
			return chatTabInfo(ch)
		}
		return tabInfo{title: locales.ArchivedChats(), svg: icon.Chat}
	case strings.HasPrefix(p, "/tasks/"):
		if id, ok := route.TaskID(p); ok {
			if j, ok := sh.rem.Task(id); ok {
				state := ""
				if j.State.Active() || j.State == protocol.TaskFailed {
					state = string(j.State)
				}
				return tabInfo{title: j.Label(j.Title), svg: icon.Runtime(sh.rem.TaskRuntime(j)), state: state}
			}
			return tabInfo{title: id, svg: icon.Bot}
		}
	case strings.HasPrefix(p, "/workflows/"):
		if ref, ok := route.WorkflowRef(p); ok {
			if it, ok := sh.rem.Workflow(ref); ok {
				if it.Run != nil {
					state := ""
					if it.Run.State.Active() || it.Run.State == protocol.WorkflowWaiting || it.Run.State == protocol.WorkflowFailed {
						state = string(it.Run.State)
					}
					return tabInfo{title: it.Run.Title, svg: icon.Workflow, state: state}
				}
				if it.Saved != nil {
					return tabInfo{title: it.Saved.Name, svg: icon.Workflow}
				}
			}
			return tabInfo{title: ref, svg: icon.Workflow}
		}
	case p == route.Home:
		return tabInfo{title: locales.NavHome(), svg: icon.Brand}
	case p == route.NewSession:
		return tabInfo{title: locales.ProjectNewSession(), svg: icon.Plus}
	case p == route.Sessions:
		return tabInfo{title: locales.NavChats(), svg: icon.NavChat}
	case p == route.Workflows:
		return tabInfo{title: locales.NavWorkflows(), svg: icon.Workflow}
	case p == route.Bots:
		if q.Get("new") != "" {
			return tabInfo{title: locales.NewBot(), svg: icon.Bot}
		}
		if b, ok := sh.rem.BotByID(q.Get("id")); ok {
			return tabInfo{title: sh.rem.BotLabel(b), svg: icon.Bot}
		}
		return tabInfo{title: locales.NavBots(), svg: icon.Bot}
	case p == route.Projects:
		if q.Get("new") != "" {
			return tabInfo{title: locales.NewProject(), svg: icon.Folder}
		}
		if id := q.Get("id"); id != "" {
			for _, pr := range sh.rem.Projects() {
				if pr.ID == id {
					return tabInfo{title: pr.Name, svg: icon.Folder}
				}
			}
		}
		return tabInfo{title: locales.NavProjects(), svg: icon.Folder}
	case p == route.Machines:
		if id := q.Get("id"); id != "" {
			for _, m := range sh.rem.Machines() {
				if m.ID == id {
					return tabInfo{title: m.Name, svg: icon.Machine}
				}
			}
		}
		return tabInfo{title: locales.NavMachines(), svg: icon.Machine}
	case p == route.Settings:
		return tabInfo{title: locales.Settings(), svg: icon.Gear}
	case p == route.File:
		fp := q.Get("path")
		title := fileBaseName(fp)
		if title == "" {
			title = locales.PanelFiles()
		}
		return tabInfo{title: title, svg: icon.Doc, iconColor: fileExtIconColor(fp)}
	case p == route.Diff:
		fp := strings.TrimRight(q.Get("file"), "/")
		title := locales.GitAllChanges()
		if fp != "" {
			if at := strings.LastIndexByte(fp, '/'); at >= 0 && at+1 < len(fp) {
				title = fp[at+1:] + " · Diff"
			} else {
				title = fp + " · Diff"
			}
		}
		return tabInfo{title: title, svg: icon.GitBranch}
	}
	return tabInfo{title: p, svg: icon.Doc}
}

func fileBaseName(fp string) string {
	fp = strings.TrimSpace(fp)
	if fp == "" {
		return ""
	}
	if fp == "/" {
		return "/"
	}
	fp = strings.TrimRight(fp, "/")
	if fp == "" {
		return "/"
	}
	if at := strings.LastIndexByte(fp, '/'); at >= 0 && at+1 < len(fp) {
		return fp[at+1:]
	}
	return fp
}

func chatTabInfo(ch protocol.Chat) tabInfo {
	title := ch.Title
	if title == "" {
		title = locales.ChatUntitled()
	}
	return tabInfo{title: title, svg: icon.Chat}
}

// fileExtIconColor returns a subtle theme-safe tint for common source file
// extensions so wrapped file tabs scan quickly like VS Code.
func fileExtIconColor(fp string) func(*theme.Palette) s.Color {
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
