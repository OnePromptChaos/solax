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

func (sh *Shell) syncTab(loc string) {
	if loc == "" {
		return
	}
	tabs := slices.Clone(sh.tabs.Peek())
	if strings.HasPrefix(loc, "/chat/") {
		if i := slices.Index(tabs, route.Chat); i >= 0 {
			if slices.Contains(tabs, loc) {
				tabs = slices.Delete(tabs, i, i+1)
			} else {
				tabs[i] = loc
			}
			sh.tabs.Set(tabs)
			return
		}
	}
	if slices.Contains(tabs, loc) {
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
	i := slices.Index(tabs, loc)
	if i < 0 {
		return
	}
	delete(sh.promoted, pathOf(loc))
	tabs = slices.Delete(tabs, i, i+1)
	if len(tabs) == 0 {
		tabs = []string{route.Chat}
		sh.tabs.Set(tabs)
		sh.main.Peek().Replace(route.Chat)
		sh.persistPlace()
		return
	}
	sh.tabs.Set(tabs)
	if sh.Location() == loc {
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

func (sh *Shell) OpenInTab(loc string) {
	if loc == "" {
		return
	}
	if sh.paneOf(loc) == Detail {
		sh.promoted[pathOf(loc)] = true
	}
	sh.syncTab(loc)
	sh.main.Peek().Push(loc)
}

func (sh *Shell) Tabs() []string { return slices.Clone(sh.tabs.Peek()) }

func (sh *Shell) tabBar(remRev *ui.Signal[uint64]) {
	ui.Row().Key("tabs").Style(
		s.Height(widget.WorkbenchBar), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 10), s.Gap(4),
		s.Background(theme.Rail),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Divider),
		s.Overflow(s.ClipX),
	).Children(func() {
		sh.tabPills(remRev)
		ui.Spacer()
	})
}

func (sh *Shell) tabPills(remRev *ui.Signal[uint64]) {
	ui.Dynamic(func() {
		_ = remRev.Get()
		cur := sh.main.Get().Location()
		tabs := sh.tabs.Get()
		canClose := len(tabs) > 1
		for _, loc := range tabs {
			sh.tabPill(loc, cur == loc, canClose)
		}
		if sh.onNewTab != nil {
			widget.IconButton(icon.Plus, locales.ChatNew(), sh.onNewTab)
		}
	})
}

func (sh *Shell) tabPill(loc string, active, canClose bool) {
	info := sh.tabMeta(loc)
	target := loc
	ui.Row().Key("tab-"+loc).Style(
		s.Height(26), s.MaxWidth(220), s.Radius(7), s.NoShrink(true), s.Align(s.Center),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				bg := pal.Control
				if !pal.Dark {
					bg = pal.Card
				}
				return s.Of(s.Background(bg), s.BorderColor(pal.Divider), s.TextColor(pal.Text))
			}
			return s.Of(
				s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(pal.TextMuted),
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
				s.FontSize(12.5), weight, s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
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
	case p == route.Chat:
		if ch, ok := sh.rem.DefaultChat(); ok {
			return chatTabInfo(ch)
		}
		return tabInfo{title: locales.NavChat(), svg: icon.Chat}
	case strings.HasPrefix(p, "/chat/"):
		id, _ := url.PathUnescape(strings.TrimPrefix(p, "/chat/"))
		if ch, ok := sh.rem.Chat(id); ok {
			return chatTabInfo(ch)
		}
		return tabInfo{title: locales.NavChat(), svg: icon.Chat}
	case strings.HasPrefix(p, "/tasks/"):
		if id, ok := route.TaskID(p); ok {
			if j, ok := sh.rem.Task(id); ok {
				state := ""
				if j.State.Active() || j.State == protocol.TaskFailed {
					state = string(j.State)
				}
				return tabInfo{title: j.Label(j.Title), svg: icon.Agent, state: state}
			}
			return tabInfo{title: id, svg: icon.Agent}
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
	case p == route.Workflows:
		return tabInfo{title: locales.NavWorkflows(), svg: icon.Workflow}
	case p == route.Agents:
		if q.Get("new") != "" {
			return tabInfo{title: locales.NewAgent(), svg: icon.Agent}
		}
		if name := q.Get("name"); name != "" {
			return tabInfo{title: name, svg: icon.Agent}
		}
		return tabInfo{title: locales.NavAgents(), svg: icon.Agent}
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
	}
	return tabInfo{title: p, svg: icon.Doc}
}

func chatTabInfo(ch protocol.Chat) tabInfo {
	title := ch.Title
	if title == "" {
		title = locales.NavChat()
	}
	state := ""
	if ch.Busy {
		state = "running"
	}
	return tabInfo{title: title, svg: icon.Chat, state: state}
}
