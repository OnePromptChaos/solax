package main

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

func (d *desktop) taskTree(c *ui.Context, r *ui.Router) {
	open, _ := route.TaskID(r.Path())
	d.openGroupOf(open)
	if len(d.rem.Tasks()) == 0 {
		return
	}
	pal := theme.For(c)
	d.tasksHead(c, pal)
	for _, g := range d.taskGroups() {
		d.groupView(c, pal, r, g, open)
	}
}

func (d *desktop) taskChips(c *ui.Context, r *ui.Router) {
	pal := theme.For(c)
	d.footerChip(c, pal, r, "running", false, locales.FooterLive, func(j protocol.Task) bool { return j.State.Active() })
	d.footerChip(c, pal, r, "failed", true, locales.FooterFailed, func(j protocol.Task) bool { return j.State == protocol.TaskFailed && d.inb.Unread(j.ID) })
	d.footerChip(c, pal, r, "done", true, locales.FooterDone, func(j protocol.Task) bool { return j.State == protocol.TaskDone && d.inb.Unread(j.ID) })
}

func (d *desktop) chatStatus(c *ui.Context) {
	if d.rem.Super().Busy {
		widget.StatusIcon(c, "running", false, 12)
	}
}

func (d *desktop) tasksStatus(c *ui.Context) {
	if n := d.countTasks(func(j protocol.Task) bool { return j.State.Active() }); n > 0 {
		ui.Textf(c, "%d", n).FontSize(12).TextColor(theme.For(c).TextFaint).FontFeatures("tnum")
	}
}

func (d *desktop) tasksHead(c *ui.Context, pal *theme.Palette) {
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
				if m.Item(g.menu()).Radio(d.grouping == g.id).Chosen() {
					d.grouping = g.id
					d.savePrefs()
				}
			}
		})
	})
}

func (d *desktop) groupingView(c *ui.Context) {
	widget.Row(c, "grouping", locales.GroupTasksBy(), locales.GroupTasksHelp(), func() {
		ui.Row(c).Width(180).Children(func() {
			if id, ok := widget.Choose(c, "grouping", d.grouping, groupingIDs(), groupingLabel); ok {
				d.grouping = id
				d.savePrefs()
			}
		})
	})
}

func (d *desktop) taskGroups() []taskGroup {
	return groupTasks(d.rem.Tasks(), d.rem.Agents(), d.rem.Projects(), d.grouping)
}

func (d *desktop) groupView(c *ui.Context, pal *theme.Palette, r *ui.Router, g taskGroup, open string) {
	if g.title == "" {
		for _, j := range g.tasks {
			d.taskRow(c, pal, r, j, false, open)
		}
		return
	}
	closed := d.groupClosed(g.key)
	head := widget.SideRow(c, "group-"+g.key, false).Label(g.title)
	if g.tip != "" {
		head.Tooltip(g.tip)
	}
	head.Children(func() {
		ui.Icon(c, g.icon).Size(14, 14).TextColor(pal.TextMuted).Shrink(0)
		ui.Text(c, g.title).FontSize(13).FontWeight(500).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if closed || head.Hovered() {
			ui.Icon(c, icon.Chevron).Size(8, 8).TextColor(pal.TextFaint).Rotate(90 * b2f(!closed)).Shrink(0)
		}
	})
	if head.Clicked() {
		d.setGroupClosed(g.key, !closed)
	}
	if closed {
		return
	}
	for _, j := range g.tasks {
		d.taskRow(c, pal, r, j, true, open)
	}
}

func (d *desktop) groupClosed(key string) bool { return slices.Contains(d.closedGroups, key) }

func (d *desktop) setGroupClosed(key string, closed bool) {
	d.closedGroups = slices.DeleteFunc(d.closedGroups, func(k string) bool { return k == key })
	if closed {
		d.closedGroups = append(d.closedGroups, key)
	}
	d.savePrefs()
}

func (d *desktop) openGroupOf(id string) {
	if id == "" || id == d.lastOpenedID {
		return
	}
	j, ok := d.rem.Task(id)
	if !ok {
		return
	}
	d.lastOpenedID = id
	if d.grouping == "none" {
		return
	}
	if key := groupOf(j, d.rem.Agents(), d.rem.Projects(), d.grouping).key; d.groupClosed(key) {
		d.setGroupClosed(key, false)
	}
}

func (d *desktop) taskRow(c *ui.Context, pal *theme.Palette, r *ui.Router, j protocol.Task, inGroup bool, open string) {
	selected := j.ID == open
	unread := d.inb.Unread(j.ID)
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
		showTask(r, j.ID)
	}
}

func showTask(r *ui.Router, id string) {
	if _, ok := route.TaskID(r.Path()); ok {
		r.Replace(route.Task(id))
		return
	}
	r.Push(route.Task(id))
}

func (d *desktop) footerChip(c *ui.Context, pal *theme.Palette, r *ui.Router, state string, unread bool, say func(int) string, is func(protocol.Task) bool) {
	n := d.countTasks(is)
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
		d.jumpTo(r, is)
	}
}

func (d *desktop) countTasks(is func(protocol.Task) bool) int {
	n := 0
	for _, j := range d.rem.Tasks() {
		if is(j) {
			n++
		}
	}
	return n
}

func (d *desktop) jumpTo(r *ui.Router, is func(protocol.Task) bool) {
	open, _ := route.TaskID(r.Path())
	tasks := sidebarTasks(d.taskGroups())
	start := 0
	for i, j := range tasks {
		if j.ID == open {
			start = i + 1
		}
	}
	for k := range tasks {
		j := tasks[(start+k)%len(tasks)]
		if is(j) {
			showTask(r, j.ID)
			return
		}
	}
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
