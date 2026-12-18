package activity

import (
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

func (sb *Sidebar) setAgent(name string) {
	sb.agent.Set(name)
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

func (sb *Sidebar) View(shown func(loc string) bool) {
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
		agID, agName := sb.resolveAgent(sb.agent.Get())
		return len(all.In(sp).ByAgent(agID, agName).Working) > 0
	})

	tick := widget.Ticking(hasWorking.Get)

	ui.Dynamic(func() {
		_ = remRev.Get()
		_ = inbRev.Get()
		chats := sb.rem.Chats()
		if len(chats) > 0 {
			sb.chats(chats, shown)
		}
		tasks, runs := sb.rem.Tasks(), sb.rem.Workflows().Runs
		if len(tasks) == 0 && len(runs) == 0 {
			return
		}
		all := work.Split(tasks, runs, sb.inb.Unread)
		sp := ""
		proj, hasProj := sb.project(sb.space.Get())
		if hasProj {
			sp = proj.ID
		}
		agID, agName := sb.resolveAgent(sb.agent.Get())
		hasAg := agName != ""
		sb.filters(all, proj, hasProj, agID, agName)
		l := all.In(sp).ByAgent(agID, agName)
		sb.list("needs", locales.SideNeedsYou(), all.Needs, needsShown, shown, sb.needsRow)
		sb.list("working", locales.SideWorking(), l.Working, workingShown, shown, func(it work.Item, shown func(string) bool) {
			sb.workingRow(it, shown, tick)
		})
		today, yesterday, earlier := days(l.Ended, sb.now())
		sb.list("today", locales.SideToday(), today, endedShown, shown, sb.endedRow)
		sb.list("yesterday", locales.SideYesterday(), yesterday, endedShown, shown, sb.endedRow)
		sb.list("earlier", locales.SideEarlier(), earlier, endedShown, shown, sb.endedRow)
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
				s.FontSize(12.5), s.TextColor(theme.TextFaint), s.Padding(10, 10, 0, 10),
			)
		}
	})
}

func (sb *Sidebar) chats(chats []protocol.Chat, shown func(string) bool) {
	ui.Row().Key("head-chats").Style(
		s.Height(28), s.Margin(8, 0, 2, 0), s.Padding(0, 4, 0, 8), s.Gap(6), s.Align(s.Center),
	).Children(func() {
		ui.Text(locales.SideChats()).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
		ui.Textf("%d", len(chats)).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"))
		ui.Spacer()
		widget.IconButton(icon.Plus, locales.ChatNew(), sb.newChat)
	})
	open := sb.more.Has("chats")
	for i, ch := range chats {
		if i == 5 && !open {
			break
		}
		sb.chatRow(ch, shown)
	}
	if len(chats) > 5 {
		moreButton("chats", len(chats)-5, open, func() { sb.more.Toggle("chats") })
	}
}

func (sb *Sidebar) chatRow(ch protocol.Chat, shown func(string) bool) {
	title := ch.Title
	if title == "" {
		title = locales.ChatUntitled()
	}
	target := route.ChatPath(ch.ID)
	row := widget.SideRow("chat-"+ch.ID, func() bool { return shown(target) }).Label(title).Tooltip(title)
	row.Children(func() {
		ui.Row().Style(s.Width(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			if ch.Busy {
				widget.StatusIcon("running", false, 12)
				return
			}
			sym := icon.Sparkles
			if ch.Queued {
				sym = icon.Clock
			}
			ui.Icon(sym).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint))
		})
		ui.Text(title).Style(s.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		if !ch.UpdatedAt.IsZero() {
			ui.Text(text.Since(ch.UpdatedAt)).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
		}
	})
	row.OnClick(func() { sb.open(target) })
}

func (sb *Sidebar) newChat() {
	sb.rem.CreateChat(func(ch protocol.Chat) { sb.open(route.ChatPath(ch.ID)) })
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
		s.Height(28), s.Margin(14, 0, 2, 0), s.Padding(0, 8, 0, 8), s.Gap(6), s.Align(s.Center),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
		if n > 0 {
			ui.Textf("%d", n).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"))
		}
	})
}

type rowView func(it work.Item, shown func(loc string) bool)

func (sb *Sidebar) list(key, title string, items []work.Item, limit int, shown func(string) bool, row rowView) {
	if len(items) == 0 {
		return
	}
	heading(key, title, len(items))
	open := sb.more.Has(key)
	for i, it := range items {
		if i == limit && !open {
			break
		}
		row(it, shown)
	}
	if len(items) > limit {
		moreButton(key, len(items)-limit, open, func() { sb.more.Toggle(key) })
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
		ui.Text(label).Style(s.FontSize(12))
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

func taskTip(j protocol.Task) string {
	return j.Label(j.Agent) + "\n" + text.Clip(j.Prompt, 300)
}

func (sb *Sidebar) item(it work.Item, shown func(string) bool, lead, tail func()) {
	target := loc(it)
	selected := func() bool { return shown(target) }
	row := widget.SideRow(it.ID(), selected).Label(it.Title()).Tooltip(tip(it))
	row.Children(func() {
		ui.Row().Style(s.Width(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(lead)
		if it.Task != nil {
			taskNumber(*it.Task)
		}
		attrs := []s.Attr{s.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)}
		if it.Unread {
			attrs = append(attrs, s.FontWeight(600))
		}
		ui.Text(it.Title()).Style(attrs...)
		tail()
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
		}).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	})
	for _, j := range it.Tasks {
		sb.step(j, shown)
	}
}

func (sb *Sidebar) step(j protocol.Task, shown func(string) bool) {
	target := route.Task(j.ID)
	selected := func() bool { return shown(target) }
	row := widget.SideRow(j.ID, selected).Label(j.Title).Tooltip(taskTip(j)).Style(
		s.Height(26), s.Padding(0, 8, 0, 30),
	)
	row.Children(func() {
		widget.StatusIcon(string(j.State), false, 11)
		taskNumber(j)
		ui.Text(j.Title).Style(s.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		ui.Text(j.Agent).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
	})
	row.OnClick(func() {
		if !ui.Untrack(selected) {
			sb.open(target)
		}
	})
}

func taskNumber(j protocol.Task) {
	if j.Number > 0 {
		ui.Text(j.Code()).Style(s.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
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
		ui.Text(text.Since(it.At())).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	})
}
