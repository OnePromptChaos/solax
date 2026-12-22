package activity

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	Agent     string `json:"agent,omitempty"`
	Tab       string `json:"tab,omitempty"`
}

const (
	tabWorkspaces = "workspaces"
	tabAgents     = "agents"
)

type Sidebar struct {
	rem   *remote.State
	inb   *inbox.State
	store *local.Store
	open  func(loc string)

	now func() time.Time

	space      *ui.Signal[string]
	agent      *ui.Signal[string]
	tab        *ui.Signal[string]
	more       *ui.Set[string]
	closed     *ui.Set[string]
	dockOpen   *ui.Set[string]
	spaces     *ui.Signal[bool]
	agentsOpen *ui.Signal[bool]
}

func New(rem *remote.State, inb *inbox.State, store *local.Store, open func(loc string)) *Sidebar {
	sb := &Sidebar{
		rem: rem, inb: inb, store: store, open: open, now: time.Now,
		space:      ui.NewSignal(""),
		agent:      ui.NewSignal(""),
		tab:        ui.NewSignal(tabWorkspaces),
		more:       ui.NewSet[string](),
		closed:     ui.NewSet[string](),
		dockOpen:   ui.NewSet[string](),
		spaces:     ui.NewSignal(false),
		agentsOpen: ui.NewSignal(false),
	}
	sb.Reset()
	return sb
}

func (sb *Sidebar) Reset() {
	var p prefs
	sb.store.ReadProfile(prefsSection, &p)
	sb.space.Set(p.Workspace)
	sb.agent.Set(p.Agent)
	if p.Tab == tabAgents {
		sb.tab.Set(tabAgents)
	} else {
		sb.tab.Set(tabWorkspaces)
	}
	sb.more.Clear()
	sb.closed.Clear()
	sb.dockOpen.Clear()
	sb.spaces.Set(false)
	sb.agentsOpen.Set(false)
}

func (sb *Sidebar) savePrefs() {
	sb.store.WriteProfile(prefsSection, prefs{
		Workspace: sb.space.Peek(),
		Agent:     sb.agent.Peek(),
		Tab:       sb.tab.Peek(),
	})
}

func (sb *Sidebar) setSpace(id string) {
	sb.space.Set(id)
	sb.savePrefs()
}

func (sb *Sidebar) setAgent(key string) {
	sb.agent.Set(key)
	sb.savePrefs()
}

func (sb *Sidebar) setTab(tab string) {
	if tab != tabAgents {
		tab = tabWorkspaces
	}
	sb.tab.Set(tab)
	sb.savePrefs()
}

func (sb *Sidebar) project(id string) (protocol.Project, bool) {
	for _, p := range sb.rem.Projects() {
		if p.ID == id {
			return p, true
		}
	}
	return protocol.Project{}, false
}

func (sb *Sidebar) NeedsCount() int {
	return len(work.Split(sb.rem.Tasks(), sb.rem.Workflows().Runs, sb.inb.Unread).Needs)
}

func (sb *Sidebar) Subtitle() string {
	l := work.Split(sb.rem.Tasks(), sb.rem.Workflows().Runs, sb.inb.Unread)
	n := len(l.Needs) + len(l.Working)
	if n == 0 {
		n = len(l.Ended)
	}
	if n == 0 {
		return ""
	}
	return locales.SideActivitySub(n)
}

func (sb *Sidebar) View(shown func(loc string) bool) {
	sb.ViewMain(shown)
	sb.Dock(shown)
}

func (sb *Sidebar) ViewMain(shown func(loc string) bool) {
	remRev := widget.Track(sb.rem)
	inbRev := widget.Track(sb.inb)
	hasWorking := ui.NewMemo(func() bool {
		_ = remRev.Get()
		_ = inbRev.Get()
		all := work.Split(sb.rem.Tasks(), sb.rem.Workflows().Runs, sb.inb.Unread)
		sp := ""
		if p, ok := sb.project(sb.space.Get()); ok {
			sp = p.ID
		}
		agID, agName := sb.resolveTarget(sb.agent.Get())
		return len(all.In(sp).ByTarget(agID, agName).Working) > 0
	})

	tick := widget.Ticking(hasWorking.Get)

	ui.Dynamic(func() {
		_ = remRev.Get()
		_ = inbRev.Get()
		tasks, runs := sb.rem.Tasks(), sb.rem.Workflows().Runs
		if len(tasks) == 0 && len(runs) == 0 {
			widget.Note(locales.NoActivityYet())
			return
		}
		all := work.Split(tasks, runs, sb.inb.Unread)
		sp := ""
		proj, hasProj := sb.project(sb.space.Get())
		if hasProj {
			sp = proj.ID
		}
		agID, agName := sb.resolveTarget(sb.agent.Get())
		hasAg := agName != ""
		sb.filters(all, proj, hasProj, agID, agName)
		l := all.In(sp).ByTarget(agID, agName)
		sb.collapsibleList("needs", locales.SideNeedsYou(), all.Needs, needsShown, shown, sb.needsRow)
		sb.collapsibleList("working", locales.SideWorking(), l.Working, workingShown, shown, func(it work.Item, shown func(string) bool) {
			sb.workingRow(it, shown, tick)
		})
		today, _, _ := days(l.Ended, sb.now())
		sb.collapsibleList("today", locales.SideToday(), today, endedShown, shown, sb.endedRow)
		if (hasProj || hasAg) && len(l.Working)+len(l.Ended) == 0 {
			msg := ""
			switch {
			case hasProj && hasAg:
				msg = locales.SideEmptyInFor(agName, proj.Name)
			case hasProj:
				msg = locales.SideEmptyIn(proj.Name)
			default:
				msg = locales.SideEmptyFor(agName)
			}
			ui.Text(msg).Style(
				theme.FontSize(12.5), s.TextColor(theme.TextFaint), s.Padding(10, 10, 0, 10),
			)
		}
	})
}

func (sb *Sidebar) Dock(shown func(loc string) bool) {
	remRev := widget.Track(sb.rem)
	inbRev := widget.Track(sb.inb)
	ui.Dynamic(func() {
		_ = remRev.Get()
		_ = inbRev.Get()
		tasks := sb.rem.Tasks()
		wfs := sb.rem.Workflows()
		all := work.Split(tasks, wfs.Runs, sb.inb.Unread)
		sp := ""
		if p, ok := sb.project(sb.space.Get()); ok {
			sp = p.ID
		}
		agID, agName := sb.resolveTarget(sb.agent.Get())
		l := all.In(sp).ByTarget(agID, agName)
		_, yesterday, earlier := days(l.Ended, sb.now())
		saved := wfs.Saved
		if len(yesterday) == 0 && len(earlier) == 0 && len(saved) == 0 {
			return
		}
		yOpen, yMore := sb.dockOpen.Has("yesterday"), sb.more.Has("yesterday")
		eOpen, eMore := sb.dockOpen.Has("earlier"), sb.more.Has("earlier")
		sOpen := sb.dockOpen.Has("saved")
		ui.Column().Key("side-dock").Style(
			s.NoShrink(true), s.MaxHeight(260),
			s.Padding(6, 8, 8, 8), s.Gap(2),
		).Children(func() {
			sb.dockList("yesterday", locales.SideYesterday(), yesterday, yOpen, yMore, shown)
			sb.dockList("earlier", locales.SideEarlier(), earlier, eOpen, eMore, shown)
			sb.dockSaved(saved, sOpen, shown)
		})
	})
}

func (sb *Sidebar) dockList(key, title string, items []work.Item, open, moreOpen bool, shown func(string) bool) {
	if len(items) == 0 {
		return
	}
	widget.AccordionHead(key, title, len(items), open, nil, func() {
		sb.dockOpen.Toggle(key)
	})
	if !open {
		return
	}
	ui.ScrollView().Key("dock-scroll-"+key).Style(s.MaxHeight(160), s.Gap(2)).Children(func() {
		for i, it := range items {
			if i == endedShown && !moreOpen {
				break
			}
			sb.endedRow(it, shown)
		}
		if len(items) > endedShown {
			moreButton(key, len(items)-endedShown, moreOpen, func() { sb.more.Toggle(key) })
		}
	})
}

func (sb *Sidebar) dockSaved(saved []protocol.SavedWorkflow, open bool, shown func(string) bool) {
	if len(saved) == 0 {
		return
	}
	widget.AccordionHead("saved", locales.SideSavedWorkflows(), len(saved), open, nil, func() {
		sb.dockOpen.Toggle("saved")
	})
	if !open {
		return
	}
	ui.ScrollView().Key("dock-scroll-saved").Style(s.MaxHeight(140), s.Gap(2)).Children(func() {
		for _, w := range saved {
			name := w.Name
			target := route.Workflow(name)
			selected := func() bool { return shown(target) }
			row := widget.SideRow("saved-"+name, selected).Label(name).Tooltip(w.Description).Style(
				s.Height(28), s.Padding(0, 8), s.Align(s.Center),
			)
			row.Children(func() {
				ui.Icon(icon.Workflow).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint), s.NoShrink(true))
				ui.Text(name).Style(theme.FontSize(12.5), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				ui.Icon(icon.Play).Style(s.Width(11), s.Height(11), s.TextColor(theme.TextFaint), s.NoShrink(true))
			})
			row.OnClick(func() {
				if sb.open != nil {
					sb.open(target)
				}
			})
		}
	})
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

func heading(key, title string, n int) {
	ui.Row().Key("head-"+key).Style(
		s.Height(26), s.Margin(8, 0, 2, 0), s.Padding(0, 8, 0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(title).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
		if n > 0 {
			ui.Textf("%d", n).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"))
		}
	})
}

type rowView func(it work.Item, shown func(loc string) bool)

func (sb *Sidebar) collapsibleList(key, title string, items []work.Item, limit int, shown func(string) bool, row rowView) {
	if len(items) == 0 {
		return
	}
	open := !sb.closed.Has(key)
	widget.AccordionHead(key, title, len(items), open, nil, func() {
		sb.closed.Toggle(key)
	}).Style(s.Margin(8, 0, 2, 0))
	if !open {
		return
	}
	moreOpen := sb.more.Has(key)
	for i, it := range items {
		if i == limit && !moreOpen {
			break
		}
		row(it, shown)
	}
	if len(items) > limit {
		moreButton(key, len(items)-limit, moreOpen, func() { sb.more.Toggle(key) })
	}
}

func moreButton(key string, hidden int, open bool, onClick func()) {
	label := locales.ShowMore(hidden)
	if open {
		label = locales.ShowLess()
	}
	ui.ButtonBase().Key("more-"+key).Label(label).Style(
		s.Height(26), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.TextColor(pal.TextMuted)))
		}),
	).Children(func() {
		ui.Text(label).Style(theme.FontSize(12))
	}).OnClick(onClick)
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

// NeedsYouStrip renders a quiet triage section at the top of the Explorer
// sidebar ONLY when workflows or failed tasks need user attention.
func (sb *Sidebar) NeedsYouStrip(shown func(loc string) bool) {
	remRev := widget.Track(sb.rem)
	inbRev := widget.Track(sb.inb)
	ui.Dynamic(func() {
		_ = remRev.Get()
		_ = inbRev.Get()
		all := work.Split(sb.rem.Tasks(), sb.rem.Workflows().Runs, sb.inb.Unread)
		if len(all.Needs) == 0 {
			return
		}
		sb.collapsibleList("needs", locales.SideNeedsYou(), all.Needs, needsShown, shown, sb.needsRow)
		ui.Box().Style(s.Height(1), s.Margin(8, 6, 4, 6), s.Background(theme.Divider), s.NoShrink(true))
	})
}

func taskTip(j protocol.Task) string {
	return j.Label(j.TargetLabel()) + "\n" + text.Clip(j.Prompt, 300)
}

func (sb *Sidebar) subline(it work.Item) string {
	var parts []string
	if it.Task != nil {
		if it.Task.Number > 0 {
			parts = append(parts, it.Task.Code())
		}
		if label := sb.rem.TaskTargetLabel(*it.Task); label != "" {
			parts = append(parts, label)
		}
		if p, ok := sb.project(it.Task.ProjectID); ok {
			parts = append(parts, p.Name)
		}
	} else if it.Run != nil {
		parts = append(parts, text.StateWord(string(it.Run.State)))
		if len(it.Tasks) > 0 {
			if p, ok := sb.project(it.Tasks[0].ProjectID); ok {
				parts = append(parts, p.Name)
			}
			parts = append(parts, locales.SubchatSteps(len(it.Tasks)))
		}
	}
	return strings.Join(parts, " · ")
}

func (sb *Sidebar) item(it work.Item, shown func(string) bool, lead, tail func()) {
	target := loc(it)
	selected := func() bool { return shown(target) }
	sub := sb.subline(it)
	row := widget.SideRow(it.ID(), selected).Label(it.Title()).Tooltip(tip(it)).Style(
		s.Height(s.Auto), s.MinHeight(40), s.Padding(5, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(15), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(lead)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				attrs := []s.Attr{theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)}
				if it.Unread {
					attrs = append(attrs, s.FontWeight(600))
				}
				ui.Text(it.Title()).Style(attrs...)
				tail()
			})
			if sub != "" {
				ui.Text(sub).Style(
					theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
	})
	row.OnClick(func() {
		if !ui.Untrack(selected) {
			sb.open(target)
		}
	})
}

func (sb *Sidebar) needsRow(it work.Item, shown func(string) bool) {
	sb.item(it, shown, func() { widget.StatusIcon(it.State(), true, 12) }, func() {
		if it.Pending() {
			widget.Chip(locales.TagReview(), widget.MarkWarn)
			return
		}
		if it.Asks() {
			widget.Chip(locales.TagAsks(), widget.MarkWarn)
			return
		}
		widget.Chip(locales.TagFailed(), widget.MarkBad)
	})
}

func (sb *Sidebar) workingRow(it work.Item, shown func(string) bool, tick *ui.Signal[uint64]) {
	started := it.Started()
	sb.item(it, shown, func() { widget.StatusIcon(it.State(), false, 12) }, func() {
		ui.Text(func() string {
			_ = tick.Get()
			return text.Elapsed(sb.now().Sub(started))
		}).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	})
	for _, j := range it.Tasks {
		sb.step(j, shown)
	}
}

func (sb *Sidebar) step(j protocol.Task, shown func(string) bool) {
	target := route.Task(j.ID)
	selected := func() bool { return shown(target) }
	row := widget.SideRow(j.ID, selected).Label(j.Title).Tooltip(taskTip(j)).Style(
		s.Height(26), s.Padding(0, 8, 0, 26),
	)
	row.Children(func() {
		widget.StatusIcon(string(j.State), false, 11)
		taskNumber(j)
		ui.Text(j.Title).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		ui.Text(sb.rem.TaskTargetLabel(j)).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
	})
	row.OnClick(func() {
		if !ui.Untrack(selected) {
			sb.open(target)
		}
	})
}

func taskNumber(j protocol.Task) {
	if j.Number > 0 {
		ui.Text(j.Code()).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	}
}

func (sb *Sidebar) endedRow(it work.Item, shown func(string) bool) {
	svg := icon.Agent
	if it.Run != nil {
		svg = icon.Workflow
	}
	sb.item(it, shown, func() {
		if it.Failed() {
			widget.StatusIcon(it.State(), false, 12)
			return
		}
		ui.Icon(svg).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint))
	}, func() {
		ui.Text(text.Since(it.At())).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	})
}
