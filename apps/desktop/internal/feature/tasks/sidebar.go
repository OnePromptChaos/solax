package tasks

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) Sidebar(c *ui.Context, r *ui.Router) {
	open, _ := route.TaskID(r.Path())
	p.openGroupOf(open)
	if len(p.rem.Tasks()) == 0 {
		return
	}
	pal := theme.For(c)
	p.head(c, pal)
	for _, g := range p.groups() {
		p.groupView(c, pal, r, g, open)
	}
}

func (p *Page) Footer(c *ui.Context, r *ui.Router) {
	pal := theme.For(c)
	p.chip(c, pal, r, "running", false, locales.FooterLive, active)
	p.chip(c, pal, r, "failed", true, locales.FooterFailed, func(j protocol.Task) bool { return j.State == protocol.TaskFailed && p.inb.Unread(j.ID) })
	p.chip(c, pal, r, "done", true, locales.FooterDone, func(j protocol.Task) bool { return j.State == protocol.TaskDone && p.inb.Unread(j.ID) })
}

func (p *Page) GroupingView(c *ui.Context) {
	widget.Row(c, "grouping", locales.GroupTasksBy(), locales.GroupTasksHelp(), func() {
		ui.Row(c).Width(180).Children(func() {
			if id, ok := widget.Choose(c, "grouping", p.grouping, groupingIDs(), groupingLabel); ok {
				p.setGrouping(id)
			}
		})
	})
}

func (p *Page) head(c *ui.Context, pal *theme.Palette) {
	ui.Row(c.Key("tasks-head")).Height(28).Margin(14, 0, 2, 0).Padding(0, 2, 0, 8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.RecentTasks()).FontSize(12).FontWeight(500).TextColor(pal.TextFaint).Grow(1)
		b := ui.ButtonBase(c.Key("organize")).Size(24, 22).Radius(6).Center().TextColor(pal.TextFaint).
			Label(locales.GroupTasks()).Tooltip(locales.GroupTasks())
		if b.Hovered() {
			b.Background(pal.RowHover).TextColor(pal.Text)
		}
		b.Children(func() { ui.Icon(c, icon.Organize).Size(14, 14) })
		b.Menu(func(m *ui.Menu) {
			for _, g := range groupings {
				if m.Item(g.menu()).Radio(p.grouping == g.id).Chosen() {
					p.setGrouping(g.id)
				}
			}
		})
	})
}

func (p *Page) groups() []taskGroup {
	return groupTasks(p.rem.Tasks(), p.rem.Agents(), p.rem.Projects(), p.grouping)
}

func (p *Page) groupView(c *ui.Context, pal *theme.Palette, r *ui.Router, g taskGroup, open string) {
	if g.title == "" {
		for _, j := range g.tasks {
			p.row(c, pal, r, j, false, open)
		}
		return
	}
	closed := p.groupClosed(g.key)
	head := widget.SideRow(c, "group-"+g.key, false).Label(g.title)
	if g.tip != "" {
		head.Tooltip(g.tip)
	}
	head.Children(func() {
		ui.Icon(c, g.icon).Size(14, 14).TextColor(pal.TextMuted).Shrink(0)
		ui.Text(c, g.title).FontSize(13).FontWeight(500).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if closed || head.Hovered() {
			turn := float32(90)
			if closed {
				turn = 0
			}
			ui.Icon(c, icon.Chevron).Size(8, 8).TextColor(pal.TextFaint).Rotate(turn).Shrink(0)
		}
	})
	if head.Clicked() {
		p.setGroupClosed(g.key, !closed)
	}
	if closed {
		return
	}
	for _, j := range g.tasks {
		p.row(c, pal, r, j, true, open)
	}
}

func (p *Page) groupClosed(key string) bool { return slices.Contains(p.closedGroups, key) }

func (p *Page) setGroupClosed(key string, closed bool) {
	p.closedGroups = slices.DeleteFunc(p.closedGroups, func(k string) bool { return k == key })
	if closed {
		p.closedGroups = append(p.closedGroups, key)
	}
	p.store.WriteProfile(closedSection, closedPrefs{ClosedGroups: p.closedGroups})
}

func (p *Page) openGroupOf(id string) {
	if id == "" || id == p.lastOpenedID {
		return
	}
	j, ok := p.rem.Task(id)
	if !ok {
		return
	}
	p.lastOpenedID = id
	if p.grouping == "none" {
		return
	}
	if key := groupOf(j, p.rem.Agents(), p.rem.Projects(), p.grouping).key; p.groupClosed(key) {
		p.setGroupClosed(key, false)
	}
}

func (p *Page) row(c *ui.Context, pal *theme.Palette, r *ui.Router, j protocol.Task, inGroup bool, open string) {
	selected := j.ID == open
	unread := p.inb.Unread(j.ID)
	row := widget.SideRow(c, j.ID, selected).Label(j.Title).Tooltip(j.Agent + "\n" + text.Clip(j.Prompt, 300))
	if inGroup {
		row.Padding(0, 8, 0, 30)
	}
	row.Children(func() {
		name := ui.Text(c, j.Title).FontSize(13).TextColor(pal.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if unread {
			name.FontWeight(600)
		}
		if j.State.Active() || j.State == protocol.TaskFailed || unread {
			ui.Box(c).Width(24).Shrink(0).AlignItems(ui.End).Children(func() { widget.StatusIcon(c, string(j.State), unread, 12) })
		} else {
			ui.Text(c, text.Since(j.CreatedAt)).FontSize(12).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
	})
	if row.Clicked() && !selected {
		show(r, j.ID)
	}
}

func show(r *ui.Router, id string) {
	if _, ok := route.TaskID(r.Path()); ok {
		r.Replace(route.Task(id))
		return
	}
	r.Push(route.Task(id))
}

func (p *Page) chip(c *ui.Context, pal *theme.Palette, r *ui.Router, state string, unread bool, say func(int) string, is func(protocol.Task) bool) {
	n := p.count(is)
	if n == 0 {
		return
	}
	words := say(n)
	b := ui.ButtonBase(c.Key("chip-"+state)).Height(24).Padding(0, 8, 0, 6).Gap(5).Radius(12).AlignItems(ui.Center).
		Label(words).Tooltip(locales.FooterOpenNext(words))
	if b.Hovered() {
		b.Background(pal.RowHover)
	}
	b.Children(func() {
		widget.StatusIcon(c, state, unread, 12)
		ui.Textf(c, "%d", n).FontSize(12).FontWeight(500).TextColor(pal.TextMuted).FontFeatures("tnum")
	})
	if b.Clicked() {
		p.jumpTo(r, is)
	}
}

func (p *Page) jumpTo(r *ui.Router, is func(protocol.Task) bool) {
	open, _ := route.TaskID(r.Path())
	tasks := sidebarTasks(p.groups())
	start := 0
	for i, j := range tasks {
		if j.ID == open {
			start = i + 1
		}
	}
	for k := range tasks {
		j := tasks[(start+k)%len(tasks)]
		if is(j) {
			show(r, j.ID)
			return
		}
	}
}
