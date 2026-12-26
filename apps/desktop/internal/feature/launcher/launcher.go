package launcher

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const recentTasks = 6

type Actions struct {
	Run     func(id string) bool
	Handles func(id string) bool
	Open    func(loc string)
}

type Overlay struct {
	rem  *remote.State
	inb  *inbox.State
	acts Actions

	open      *ui.Signal[bool]
	query     *ui.Signal[string]
	index     *ui.Signal[int]
	revealSeq *ui.Signal[uint64]
}

type item struct {
	group  string
	title  string
	detail string
	keys   string
	icon   *ui.SVG
	task   *protocol.Task
	run    func()
	score  int
}

func New(rem *remote.State, inb *inbox.State, acts Actions) *Overlay {
	return &Overlay{
		rem: rem, inb: inb, acts: acts,
		open:      ui.NewSignal(false),
		query:     ui.NewSignal(""),
		index:     ui.NewSignal(0),
		revealSeq: ui.NewSignal(uint64(0)),
	}
}

func (o *Overlay) Open() {
	o.Reset()
	o.open.Set(true)
	o.revealSeq.Update(func(n uint64) uint64 { return n + 1 })
}

func (o *Overlay) Reset() {
	o.open.Set(false)
	o.query.Set("")
	o.index.Set(0)
}

func (o *Overlay) items() []item {
	return slices.Concat(o.taskItems(), o.projectItems(), o.actionItems(), o.settingsItems(), o.botItems())
}

func (o *Overlay) taskItems() []item {
	var out []item
	tasks := o.rem.Tasks()
	for i := range tasks {
		j := &tasks[i]
		id := j.ID
		out = append(out, item{
			group: locales.NavChats(), title: j.Title,
			detail: j.Label(o.rem.TaskTargetLabel(*j) + " · " + text.StateWord(string(j.State)) + " · " + text.Ago(j.CreatedAt)),
			task:   j, run: func() { o.acts.Open(route.Task(id)) },
		})
	}
	return out
}

func (o *Overlay) projectItems() []item {
	var out []item
	for _, pr := range o.rem.Projects() {
		id := pr.ID
		out = append(out, item{
			group: locales.NavProjects(), title: pr.Name,
			detail: pr.Machine + " · " + pr.Path, icon: icon.Folder,
			run: func() { o.acts.Open(route.Project(id)) },
		})
	}
	return out
}

func (o *Overlay) settingsItems() []item {
	entries := []struct {
		sec   string
		title string
		svg   *ui.SVG
	}{
		{route.SettingsAppearance, locales.Look(), icon.Sparkles},
		{route.SettingsServer, locales.SettingsServerProfiles(), icon.Globe},
		{route.SettingsMachines, locales.NavMachines(), icon.Machine},
		{route.SettingsBots, locales.NavBots(), icon.Bot},
		{route.SettingsProjects, locales.NavProjects(), icon.Folder},
		{route.SettingsWorkflows, locales.NavWorkflows(), icon.Workflow},
	}
	out := make([]item, 0, len(entries))
	for _, e := range entries {
		sec := e.sec
		out = append(out, item{
			group: locales.Settings(), title: locales.Settings() + ": " + e.title,
			icon: e.svg,
			run:  func() { o.acts.Open(route.SettingsSection(sec)) },
		})
	}
	return out
}

func (o *Overlay) actionItems() []item {
	var out []item
	for _, a := range actions.All {
		id := a.ID
		if id == "palette.open" || !o.acts.Handles(id) {
			continue
		}
		out = append(out, item{
			group: locales.PaletteActions(), title: strings.TrimSuffix(text.ActionTitle(id), "…"),
			detail: text.MenuTitle(a.Menu),
			keys:   actions.Glyphs(a.Keys), icon: cmp.Or(icon.Action(id), icon.Return),
			run: func() { o.acts.Run(id) },
		})
	}
	return out
}

func (o *Overlay) botItems() []item {
	var out []item
	for _, b := range o.rem.Bots() {
		id := b.ID
		detail := string(b.Runtime) + " · " + b.Machine
		out = append(out, item{
			group: locales.NavBots(), title: b.Name, detail: detail, icon: icon.Runtime(b.Runtime),
			run: func() { o.acts.Open(route.Bot(id)) },
		})
	}
	return out
}

func matches(items []item, query string) []item {
	var out []item
	tasks := 0
	for _, it := range items {
		if query == "" {
			if it.task != nil {
				if tasks++; tasks > recentTasks {
					continue
				}
			}
			out = append(out, it)
			continue
		}
		sc := fuzzy(query, it.title+" "+it.detail)
		if t := fuzzy(query, it.title); t >= 0 {
			sc = max(sc, t+50)
		}
		if sc < 0 {
			continue
		}
		it.score = sc
		out = append(out, it)
	}
	if query != "" {
		slices.SortStableFunc(out, func(x, y item) int { return y.score - x.score })
	}
	return out
}

func fuzzy(query, str string) int { return text.FuzzyScore(query, str) }

func (o *Overlay) View() {
	ui.DialogBase(o.open, func(backdrop, panel ui.Element) {
		remRev := widget.Track(o.rem)
		inbRev := widget.Track(o.inb)

		results := ui.NewMemoFunc(func() []item {
			_ = remRev.Get()
			return matches(o.items(), o.query.Get())
		}, nil)

		choose := func(fn func()) {
			if fn == nil {
				return
			}
			o.open.Set(false)
			fn()
		}
		chooseCurrent, resetIndex := widget.BindPickerNav(widget.PickerNavSpec[item]{
			Items:   results.Peek,
			Index:   o.index,
			Reveal:  o.revealSeq,
			OnEnter: func(it item) { choose(it.run) },
		})

		backdrop.Style(s.Background(theme.Overlay), s.Justify(s.Start), s.Padding(96, 0, 0, 0))
		panel.Label(locales.GoTo()).Style(
			s.Width(560), s.MaxHeight(440), s.Radius(14),
			s.Background(theme.Popover), s.Overflow(s.Clip),
			theme.Floating(),
		)

		ui.Row().Style(s.Height(46), s.NoShrink(true), s.Padding(0, 14), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Search).Style(s.Width(15), s.Height(15), s.TextColor(theme.TextFaint))
			in := ui.TextInputBase(o.query).Placeholder(locales.PalettePlaceholder()).
				OnChange(resetIndex).
				OnSubmit(chooseCurrent)
			in.Key("q").Label(locales.PaletteSearch()).AutoFocus().Style(s.Grow(1), theme.FontSize(14))
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Divider))

		ui.ScrollView().Key("results").Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).Children(func() {
			ui.Dynamic(func() {
				_ = inbRev.Get()
				its := results.Get()
				if len(its) == 0 {
					ui.Text(locales.PaletteNoMatches()).Style(theme.FontSize(13), s.TextColor(theme.TextFaint), s.Padding(12))
					return
				}
				showGroups := o.query.Get() == ""
				group := ""
				for i, it := range its {
					idx, cur := i, it
					if showGroups && cur.group != group {
						group = cur.group
						ui.Text(group).Style(
							theme.FontSize(12), s.FontWeight(500), s.TextColor(theme.TextFaint), s.Padding(10, 10, 4, 10),
						)
					}
					widget.PickerRow(idx, cur.title, idx, o.index, o.revealSeq, func() { choose(cur.run) }, []s.Attr{
						s.Height(34), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(8),
					}, func() {
						if cur.task != nil {
							widget.StatusIcon(string(cur.task.State), o.inb.Unread(cur.task.ID), 14)
						} else {
							ui.Icon(cur.icon).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextFaint))
						}
						ui.Text(cur.title).Style(
							theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(300),
						)
						ui.Text(cur.detail).Style(
							theme.FontSize(12.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
						)
						if cur.keys != "" {
							widget.Kbd(cur.keys)
						}
					})
				}
			})
		})

		widget.PickerFooter([][2]string{{"↑↓", locales.PaletteMove()}, {"↩", locales.PaletteOpen()}, {"esc", locales.Close()}})
	})
}
