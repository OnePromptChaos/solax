package activity

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/work"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const prefsSection = "activity"

const (
	needsShown   = 5
	workingShown = 8
	endedShown   = 10
)

type prefs struct {
	Workspace string `json:"workspace,omitempty"`
}

type Sidebar struct {
	rem   *remote.State
	inb   *inbox.State
	store *local.Store
	open  func(loc string)

	now func() time.Time

	space  string
	more   map[string]bool
	spaces bool
}

func New(rem *remote.State, inb *inbox.State, store *local.Store, open func(loc string)) *Sidebar {
	s := &Sidebar{rem: rem, inb: inb, store: store, open: open, now: time.Now}
	s.Reset()
	return s
}

func (s *Sidebar) Reset() {
	var p prefs
	s.store.ReadProfile(prefsSection, &p)
	s.space, s.more, s.spaces = p.Workspace, nil, false
}

func (s *Sidebar) setSpace(id string) {
	s.space = id
	s.store.WriteProfile(prefsSection, prefs{Workspace: id})
}

func (s *Sidebar) project() (protocol.Project, bool) {
	for _, p := range s.rem.Projects() {
		if p.ID == s.space {
			return p, true
		}
	}
	return protocol.Project{}, false
}

func (s *Sidebar) View(c *ui.Context, detail string) {
	tasks, runs := s.rem.Tasks(), s.rem.Workflows().Runs
	if len(tasks) == 0 && len(runs) == 0 {
		return
	}
	pal := theme.For(c)
	all := work.Split(tasks, runs, s.inb.Unread)
	space := ""
	if p, ok := s.project(); ok {
		space = p.ID
	}
	s.workspaces(c, pal, all, space)
	l := all.In(space)
	s.list(c, pal, "needs", locales.SideNeedsYou(), all.Needs, needsShown, detail, s.needsRow)
	s.list(c, pal, "working", locales.SideWorking(), l.Working, workingShown, detail, s.workingRow)
	today, yesterday, earlier := days(l.Ended, s.now())
	s.list(c, pal, "today", locales.SideToday(), today, endedShown, detail, s.endedRow)
	s.list(c, pal, "yesterday", locales.SideYesterday(), yesterday, endedShown, detail, s.endedRow)
	s.list(c, pal, "earlier", locales.SideEarlier(), earlier, endedShown, detail, s.endedRow)
	if p, ok := s.project(); ok && len(l.Working)+len(l.Ended) == 0 {
		ui.Text(c, locales.SideEmptyIn(p.Name)).FontSize(12.5).TextColor(pal.TextFaint).Padding(10, 10, 0, 10)
	}
	if len(l.Working) > 0 && !c.WindowHidden() {
		c.After(time.Second)
	}
}

func days(items []work.Item, now time.Time) (today, yesterday, earlier []work.Item) {
	y, m, d := now.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	for _, it := range items {
		switch at := it.At(); {
		case !at.Before(start):
			today = append(today, it)
		case !at.Before(start.AddDate(0, 0, -1)):
			yesterday = append(yesterday, it)
		default:
			earlier = append(earlier, it)
		}
	}
	return today, yesterday, earlier
}

func heading(c *ui.Context, pal *theme.Palette, key, title string, n int) {
	ui.Row(c.Key("head-"+key)).Height(28).Margin(14, 0, 2, 0).Padding(0, 8, 0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(pal.TextFaint).SingleLine()
		if n > 0 {
			ui.Textf(c, "%d", n).FontSize(12).TextColor(pal.TextFaint).FontFeatures("tnum")
		}
	})
}

type rowView func(c *ui.Context, pal *theme.Palette, it work.Item, detail string)

func (s *Sidebar) list(c *ui.Context, pal *theme.Palette, key, title string, items []work.Item, shown int, detail string, row rowView) {
	if len(items) == 0 {
		return
	}
	heading(c, pal, key, title, len(items))
	open := s.more[key]
	for i, it := range items {
		if i == shown && !open {
			break
		}
		row(c, pal, it, detail)
	}
	if len(items) > shown && moreButton(c, pal, key, len(items)-shown, open) {
		if s.more == nil {
			s.more = map[string]bool{}
		}
		s.more[key] = !open
	}
}

func moreButton(c *ui.Context, pal *theme.Palette, key string, hidden int, open bool) bool {
	label := locales.ShowMore(hidden)
	if open {
		label = locales.ShowLess()
	}
	b := ui.ButtonBase(c.Key("more-" + key)).Height(26).Radius(7).Center().Label(label)
	fg := pal.TextFaint
	if b.Hovered() {
		fg = pal.TextMuted
	}
	b.Children(func() { ui.Text(c, label).FontSize(12).TextColor(fg) })
	return b.Clicked()
}

func loc(it work.Item) string {
	if it.Run != nil {
		return route.Workflow(it.Run.ID)
	}
	return route.Task(it.Task.ID)
}

func tip(it work.Item) string {
	if it.Run != nil {
		if it.Run.Name != "" && it.Run.Name != it.Run.Title {
			return it.Run.Name + "\n" + it.Run.Title
		}
		return it.Run.Title
	}
	return taskTip(*it.Task)
}

func taskTip(j protocol.Task) string {
	head := j.Agent
	if j.Number > 0 {
		head = j.Code() + " · " + head
	}
	return head + "\n" + text.Clip(j.Prompt, 300)
}

func (s *Sidebar) item(c *ui.Context, pal *theme.Palette, it work.Item, detail string, lead, tail func()) {
	target := loc(it)
	selected := detail == target
	row := widget.SideRow(c, it.ID(), selected).Label(it.Title()).Tooltip(tip(it))
	row.Children(func() {
		ui.Row(c).Width(14).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(lead)
		if it.Task != nil && it.Task.Number > 0 {
			ui.Text(c, it.Task.Code()).FontSize(11.5).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		name := ui.Text(c, it.Title()).FontSize(13).TextColor(pal.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if it.Unread {
			name.FontWeight(600)
		}
		tail()
	})
	if row.Clicked() && !selected {
		s.open(target)
	}
}

func (s *Sidebar) needsRow(c *ui.Context, pal *theme.Palette, it work.Item, detail string) {
	s.item(c, pal, it, detail, func() { widget.StatusIcon(c, it.State(), true, 12) }, func() {
		if it.Asks() {
			widget.Chip(c, locales.TagAsks(), widget.MarkWarn)
			return
		}
		widget.Chip(c, locales.TagFailed(), widget.MarkBad)
	})
}

func (s *Sidebar) workingRow(c *ui.Context, pal *theme.Palette, it work.Item, detail string) {
	s.item(c, pal, it, detail, func() { widget.StatusIcon(c, it.State(), false, 12) }, func() {
		ui.Text(c, text.Elapsed(s.now().Sub(it.Started()))).FontSize(12).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	})
	for _, j := range it.Tasks {
		s.step(c, pal, j, detail)
	}
}

func (s *Sidebar) step(c *ui.Context, pal *theme.Palette, j protocol.Task, detail string) {
	target := route.Task(j.ID)
	selected := detail == target
	row := widget.SideRow(c, j.ID, selected).Height(26).Padding(0, 8, 0, 30).Label(j.Title).Tooltip(taskTip(j))
	row.Children(func() {
		widget.StatusIcon(c, string(j.State), false, 11)
		if j.Number > 0 {
			ui.Text(c, j.Code()).FontSize(11.5).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		ui.Text(c, j.Title).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		ui.Text(c, j.Agent).FontSize(12).TextColor(pal.TextFaint).SingleLine().Shrink(0)
	})
	if row.Clicked() && !selected {
		s.open(target)
	}
}

func (s *Sidebar) endedRow(c *ui.Context, pal *theme.Palette, it work.Item, detail string) {
	svg := icon.Agent
	if it.Run != nil {
		svg = icon.Workflow
	}
	s.item(c, pal, it, detail, func() {
		if it.Failed() {
			widget.StatusIcon(c, it.State(), false, 12)
			return
		}
		ui.Icon(c, svg).Size(13, 13).TextColor(pal.TextFaint)
	}, func() {
		ui.Text(c, text.Since(it.At())).FontSize(12).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	})
}
