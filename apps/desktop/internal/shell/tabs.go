package shell

import (
	"net/url"
	"slices"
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

const maxTabs = 12

type tabInfo struct {
	title string
	svg   *ui.SVG
	state string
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
	if loc == "" || p == route.Chat || p == route.Home || (p == route.Settings && sh.openSettings != nil) {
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
	if sh.paneOf(loc) == Detail {
		sh.promoted[pathOf(loc)] = true
	}
	sh.syncTab(loc)
	sh.main.Peek().Push(loc)
}

func (sh *Shell) Tabs() []string { return slices.Clone(sh.tabs.Peek()) }

func (sh *Shell) tabBar(remRev *ui.Signal[uint64]) {
	ui.Show(func() bool { return len(sh.tabs.Get()) > 0 }, func() {
		ui.Row().Key("tabs").Style(
			s.Height(widget.WorkbenchBar), s.NoShrink(true), s.Align(s.Center), s.Padding(4, 10, 0, 10), s.Gap(4),
			s.Background(theme.Chrome),
			s.Overflow(s.ClipX),
		).Children(func() {
			sh.tabPills(remRev)
			ui.Spacer()
		})
	})
}

func (sh *Shell) tabPills(remRev *ui.Signal[uint64]) {
	ui.Dynamic(func() {
		_ = remRev.Get()
		cur := sh.main.Get().Location()
		tabs := sh.tabs.Get()
		for _, loc := range tabs {
			active := sameTab(cur, loc)
			sh.tabPill(loc, active, true)
		}
		if sh.onNewTab != nil {
			widget.IconButton(icon.Plus, locales.ProjectNewSession(), sh.onNewTab)
		}
	})
}

func (sh *Shell) tabPill(loc string, active, canClose bool) {
	info := sh.tabMeta(loc)
	target := loc
	ui.Row().Key("tab-"+loc).Style(
		s.Height(26), s.MaxWidth(220), s.Radius(7), s.NoShrink(true), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
			}
			return s.Of(
				s.Background(s.Transparent), s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		padRight := float32(10)
		if canClose {
			padRight = 4
		}
		ui.ButtonBase().Key("sel-"+loc).Label(info.title).Role(ui.RoleTab).Selected(active).Style(
			s.Height(26), s.Padding(0, padRight, 0, 10), s.Gap(7), s.Radius(6), s.Align(s.Center), s.MinWidth(0), s.Shrink(1),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				col := pal.TextMuted
				if active {
					col = pal.Text
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(col),
					s.Checked(s.Background(s.Transparent), s.TextColor(pal.Text)),
					s.Hover(s.Background(s.Transparent), s.TextColor(pal.Text)),
				)
			}),
		).Children(func() {
			if info.state != "" {
				widget.StatusIcon(info.state, false, 11)
			} else if info.svg != nil {
				ui.Icon(info.svg).Style(s.Width(13), s.Height(13), s.NoShrink(true))
			}
			weight := s.FontWeight(400)
			if active {
				weight = s.FontWeight(500)
			}
			ui.Text(info.title).Style(
				theme.FontSize(12.5), weight, s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
		}).OnClick(func() {
			if sh.Location() != target {
				sh.main.Peek().Push(target)
			}
		})

		if canClose {
			ui.ButtonBase().Key("close-"+loc).Label(locales.CloseTab()).Tooltip(locales.CloseTab()).Style(
				s.Width(18), s.Height(18), s.Margin(0, 4, 0, 0), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
				}),
			).Children(func() {
				ui.Icon(icon.Close).Style(s.Width(9), s.Height(9))
			}).OnClick(func() { sh.CloseTab(target) })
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
		title := fileBaseName(q.Get("path"))
		if title == "" {
			title = locales.PanelFiles()
		}
		return tabInfo{title: title, svg: icon.Doc}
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
