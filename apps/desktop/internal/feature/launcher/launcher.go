package launcher

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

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

	open   bool
	query  string
	index  int
	reveal bool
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
	return &Overlay{rem: rem, inb: inb, acts: acts}
}

func (o *Overlay) Open() {
	o.Reset()
	o.open, o.reveal = true, true
}

func (o *Overlay) Reset() {
	o.open, o.query, o.index, o.reveal = false, "", 0, false
}

func (o *Overlay) items() []item {
	return slices.Concat(o.taskItems(), o.actionItems(), o.agentItems())
}

func (o *Overlay) taskItems() []item {
	var out []item
	tasks := o.rem.Tasks()
	for i := range tasks {
		j := &tasks[i]
		id := j.ID
		detail := j.Agent + " · " + text.StateWord(string(j.State)) + " · " + text.Ago(j.CreatedAt)
		if j.Number > 0 {
			detail = j.Code() + " · " + detail
		}
		out = append(out, item{group: locales.NavTasks(), title: j.Title, detail: detail,
			task: j, run: func() { o.acts.Open(route.Task(id)) }})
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
		out = append(out, item{group: locales.PaletteActions(), title: strings.TrimSuffix(text.ActionTitle(id), "…"), detail: text.MenuTitle(a.Menu),
			keys: actions.Glyphs(a.Keys), icon: cmp.Or(icon.Action(id), icon.Return), run: func() { o.acts.Run(id) }})
	}
	return out
}

func (o *Overlay) agentItems() []item {
	var out []item
	for _, a := range o.rem.Agents() {
		detail := string(a.Runtime) + " · " + a.Machine
		if a.Role == "super" {
			detail = locales.NavChat() + " · " + detail
		}
		name := a.Name
		out = append(out, item{group: locales.NavAgents(), title: a.Name, detail: detail, icon: icon.Agent,
			run: func() { o.acts.Open(route.Agent(name)) }})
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

func fuzzy(query, s string) int {
	if query == "" {
		return 0
	}
	q := []rune(strings.ToLower(query))
	r := []rune(strings.ToLower(s))
	score, qi, run := 0, 0, 0
	for i := 0; i < len(r) && qi < len(q); i++ {
		if q[qi] == ' ' {
			qi++
			continue
		}
		if r[i] == q[qi] {
			bonus := 1
			if i == 0 || !unicode.IsLetter(r[i-1]) && !unicode.IsDigit(r[i-1]) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
	}
	for qi < len(q) && q[qi] == ' ' {
		qi++
	}
	if qi < len(q) {
		return -1
	}
	return score*10 - len(r)
}

func (o *Overlay) View(c *ui.Context) {
	if !o.open {
		return
	}
	pal := theme.For(c)
	items := matches(o.items(), o.query)
	o.index = min(max(o.index, 0), max(len(items)-1, 0))
	var chosen func()
	ui.DialogBase(c.Key("palette"), &o.open, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.Overlay).Justify(ui.Start).Padding(96, 0, 0, 0)
		theme.Floating(panel.Width(560).MaxHeight(440).Radius(14).Background(pal.Popover), pal).Clip().Label(locales.GoTo())
		ui.Row(c).Height(46).Shrink(0).Padding(0, 14).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon.Search).Size(15, 15).TextColor(pal.TextFaint)
			in := ui.TextInputBase(c.Key("q"), &o.query).Grow(1).FontSize(14).
				Placeholder(locales.PalettePlaceholder()).Label(locales.PaletteSearch()).AutoFocus()
			if in.Changed() {
				o.index, o.reveal = 0, true
			}
			if c.Shortcut(0, ui.KeyDown) || c.Shortcut(ui.Ctrl, ui.KeyN) {
				o.index, o.reveal = min(o.index+1, len(items)-1), true
			}
			if c.Shortcut(0, ui.KeyUp) || c.Shortcut(ui.Ctrl, ui.KeyP) {
				o.index, o.reveal = max(o.index-1, 0), true
			}
			if (in.Submitted() || c.Shortcut(0, ui.KeyEnter)) && len(items) > 0 {
				chosen = items[o.index].run
			}
		})
		ui.Box(c).Height(1).Shrink(0).Background(pal.Divider)
		reveal := o.reveal
		o.reveal = false
		ui.Scroll(c.Key("results")).Grow(1).MinHeight(0).Padding(6).Children(func() {
			if len(items) == 0 {
				ui.Text(c, locales.PaletteNoMatches()).FontSize(13).TextColor(pal.TextFaint).Padding(12)
			}
			group := ""
			for i, it := range items {
				if o.query == "" && it.group != group {
					group = it.group
					ui.Text(c, group).FontSize(12).FontWeight(500).TextColor(pal.TextFaint).Padding(10, 10, 4, 10)
				}
				row := ui.Row(c.Key(i)).Height(34).Padding(0, 10).Gap(10).AlignItems(ui.Center).Radius(8).Label(it.title)
				if i == o.index {
					row.Background(pal.RowSelected)
					if reveal {
						row.ScrollIntoView()
					}
				} else if row.Hovered() {
					row.Background(pal.RowHover)
				}
				if row.Clicked() {
					chosen = it.run
				}
				row.Children(func() {
					if it.task != nil {
						widget.StatusIcon(c, string(it.task.State), o.inb.Unread(it.task.ID), 14)
					} else {
						ui.Icon(c, it.icon).Size(14, 14).TextColor(pal.TextFaint)
					}
					ui.Text(c, it.title).FontSize(13).TextColor(pal.Text).SingleLine().Ellipsis("…").Shrink(0).MaxWidth(300)
					ui.Text(c, it.detail).FontSize(12.5).TextColor(pal.TextFaint).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					if it.keys != "" {
						widget.Kbd(c, it.keys)
					}
				})
			}
		})
		ui.Row(c).Height(34).Shrink(0).Padding(0, 14).Gap(14).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(pal.Divider).Children(func() {
			for _, k := range [][2]string{{"↑↓", locales.PaletteMove()}, {"↩", locales.PaletteOpen()}, {"esc", locales.Close()}} {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					widget.Kbd(c, k[0])
					ui.Text(c, k[1]).FontSize(12).TextColor(pal.TextFaint).SingleLine()
				})
			}
		})
	})
	if chosen != nil {
		o.open = false
		chosen()
	}
}
