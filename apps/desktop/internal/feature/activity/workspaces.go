package activity

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/work"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const spacesShown = 4

type tile struct {
	id, name, tip  string
	agentID        string
	runtime        protocol.Kind
	isAgent        bool
	tasks, working int
	at             time.Time
	flag           widget.Mark
}

type filterTarget struct {
	id, name, machine string
	runtime           protocol.Kind
}

func (sb *Sidebar) filterTargets() []filterTarget {
	var out []filterTarget
	seenID := map[string]bool{}
	names := map[string]int{}
	for _, b := range sb.rem.Bots() {
		seenID[b.ID] = true
		names[b.Name]++
		out = append(out, filterTarget{id: b.ID, name: b.Name, machine: b.Machine, runtime: b.Runtime})
	}
	for _, j := range sb.rem.Tasks() {
		label := j.TargetLabel()
		if label == "" || (j.BotID != "" && seenID[j.BotID]) || (j.BotID == "" && names[label] != 0) {
			continue
		}
		if j.BotID != "" {
			seenID[j.BotID] = true
		}
		names[label]++
		out = append(out, filterTarget{id: j.BotID, name: label, runtime: j.Runtime})
	}
	for i := range out {
		a := &out[i]
		if names[a.name] > 1 {
			a.name += " · " + cmp.Or(a.machine, a.id)
		}
	}
	return out
}

func (sb *Sidebar) resolveTarget(key string) (id, name string) {
	if key == "" {
		return "", ""
	}
	for _, a := range sb.filterTargets() {
		if a.id == key {
			return a.id, a.name
		}
		if a.name == key {
			id, name = a.id, a.name
		}
	}
	return id, name
}

func (sb *Sidebar) tiles(l work.Lists) []tile {
	return sb.workspaceTiles(l, "", "")
}

func (sb *Sidebar) workspaceTiles(l work.Lists, botID, targetName string) []tile {
	all := tile{name: locales.SideAll()}
	at := map[string]int{}
	var out []tile
	for _, p := range sb.rem.Projects() {
		at[p.ID] = len(out)
		out = append(out, tile{id: p.ID, name: p.Name, tip: locales.DirOn(p.Path, p.Machine)})
	}
	for _, j := range sb.rem.Tasks() {
		if !work.TaskMatchesTarget(j, botID, targetName) {
			continue
		}
		all.tasks++
		if j.State.Active() {
			all.working++
		}
		i, ok := at[j.ProjectID]
		if !ok {
			continue
		}
		out[i].tasks++
		if j.State.Active() {
			out[i].working++
		}
	}
	scoped := l.ByTarget(botID, targetName)
	items := slices.Concat(scoped.Needs, scoped.Working, scoped.Ended)
	for i := range out {
		t := &out[i]
		for _, it := range items {
			if !it.In(t.id) {
				continue
			}
			if at := it.At(); at.After(t.at) {
				t.at = at
			}
			switch {
			case !it.NeedsYou():
			case it.Failed():
				t.flag = widget.MarkBad
			case t.flag != widget.MarkBad:
				t.flag = widget.MarkWarn
			}
		}
	}
	slices.SortStableFunc(out, func(a, b tile) int { return b.at.Compare(a.at) })
	return append([]tile{all}, out...)
}

func (sb *Sidebar) targetTiles(l work.Lists, projectID string) []tile {
	all := tile{name: locales.SideAll(), isAgent: true}
	targets := sb.filterTargets()
	atName := make(map[string]int, len(targets))
	atID := make(map[string]int, len(targets))
	out := make([]tile, 0, len(targets))
	for _, a := range targets {
		tip := ""
		switch {
		case a.runtime != "" && a.machine != "":
			tip = string(a.runtime) + " · " + a.machine
		case a.runtime != "":
			tip = string(a.runtime)
		case a.machine != "":
			tip = a.machine
		}
		idx := len(out)
		atName[a.name] = idx
		if a.id != "" {
			atID[a.id] = idx
		}
		out = append(out, tile{
			id: cmp.Or(a.id, a.name), agentID: a.id, name: a.name, tip: tip,
			runtime: a.runtime, isAgent: true,
		})
	}
	for _, j := range sb.rem.Tasks() {
		if projectID != "" && j.ProjectID != projectID {
			continue
		}
		all.tasks++
		if j.State.Active() {
			all.working++
		}
		idx, ok := -1, false
		if j.BotID != "" {
			idx, ok = atID[j.BotID]
		} else {
			idx, ok = atName[j.TargetLabel()]
		}
		if !ok {
			continue
		}
		out[idx].tasks++
		if j.State.Active() {
			out[idx].working++
		}
	}
	scoped := l.In(projectID)
	items := slices.Concat(scoped.Needs, scoped.Working, scoped.Ended)
	for i := range out {
		t := &out[i]
		for _, it := range items {
			if !it.ByTarget(t.agentID, t.name) {
				continue
			}
			if at := it.At(); at.After(t.at) {
				t.at = at
			}
			switch {
			case !it.NeedsYou():
			case it.Failed():
				t.flag = widget.MarkBad
			case t.flag != widget.MarkBad:
				t.flag = widget.MarkWarn
			}
		}
	}
	slices.SortStableFunc(out, func(a, b tile) int { return b.at.Compare(a.at) })
	return append([]tile{all}, out...)
}

func (sb *Sidebar) filters(all work.Lists, proj protocol.Project, hasProj bool, agID, agName string) {
	hasProjects := len(sb.rem.Projects()) > 0
	hasTargets := len(sb.filterTargets()) > 0
	if !hasProjects && !hasTargets {
		return
	}
	tab := sb.tab.Get()
	if tab == tabAgents && !hasTargets {
		tab = tabWorkspaces
	} else if tab != tabAgents && !hasProjects {
		tab = tabAgents
	}
	hasAg := agName != ""

	if hasProjects && hasTargets {
		sb.filterHeader(tab, hasProj, hasAg)
	} else if tab == tabAgents {
		heading("agents-filter", locales.NavBots(), 0)
	} else {
		heading("spaces", locales.SideWorkspaces(), 0)
	}

	var tiles []tile
	var selected string
	var openSig *ui.Signal[bool]
	var keyPrefix string
	var onPick func(string)
	if tab == tabAgents {
		tiles = sb.targetTiles(all, proj.ID)
		selected = cmp.Or(agID, agName)
		openSig = sb.agentsOpen
		keyPrefix = "agents"
		onPick = sb.setAgent
	} else {
		tiles = sb.workspaceTiles(all, agID, agName)
		selected = proj.ID
		openSig = sb.spaces
		keyPrefix = "spaces"
		onPick = sb.setSpace
	}

	open := openSig.Get()
	shown := tiles
	if !open && len(tiles) > spacesShown {
		shown = slices.Clone(tiles[:spacesShown])
		if i := slices.IndexFunc(tiles, func(t tile) bool { return t.id == selected }); i >= spacesShown {
			shown[spacesShown-1] = tiles[i]
		}
	}
	ui.Row().Key("filter-strip-"+keyPrefix).Style(
		s.Wrap(true), s.Gap(4), s.Padding(2, 2, 6, 2), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		for _, t := range shown {
			sb.filterPill(t, selected, onPick)
		}
		if len(tiles) > spacesShown {
			label := locales.ShowMore(len(tiles) - spacesShown)
			if open {
				label = locales.ShowLess()
			}
			ui.ButtonBase().Key("more-"+keyPrefix).Label(label).Style(
				s.Height(24), s.Padding(0, 7), s.Radius(6), s.Align(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.TextMuted)))
				}),
			).Children(func() {
				ui.Text(label).Style(theme.FontSize(11.5), s.SingleLine(true))
			}).OnClick(func() { openSig.Set(!openSig.Peek()) })
		}
	})

	if tab == tabWorkspaces && hasAg {
		b, _ := sb.rem.BotByID(agID)
		activeFilterChip("active-agent", icon.Runtime(b.Runtime), agName, func() { sb.setAgent("") })
	} else if tab == tabAgents && hasProj {
		activeFilterChip("active-space", icon.Folder, proj.Name, func() { sb.setSpace("") })
	}
}

func (sb *Sidebar) filterHeader(tab string, hasProj, hasAg bool) {
	ui.Row().Key("head-filters").Style(
		s.Height(26), s.Margin(4, 0, 2, 0), s.Padding(0, 2, 0, 2), s.Gap(2), s.Align(s.Center),
	).Children(func() {
		filterTabButton("tab-spaces", locales.SideWorkspaces(), locales.SideFilterWorkspaces(), tab == tabWorkspaces, hasProj, func() { sb.setTab(tabWorkspaces) })
		filterTabButton("tab-agents", locales.NavBots(), locales.SideFilterBots(), tab == tabAgents, hasAg, func() { sb.setTab(tabAgents) })
	})
}

func filterTabButton(key, text, tip string, active, filtered bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(tip).Tooltip(tip).Style(
		s.Height(22), s.Padding(0, 7), s.Radius(6), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.RowSelected), s.TextColor(pal.Text))
			}
			return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.TextMuted)))
		}),
	).OnClick(onClick).Children(func() {
		ui.Text(text).Style(theme.FontSize(12), s.FontWeight(500), s.SingleLine(true))
		if filtered {
			ui.Box().Key(key+"-dot").Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(theme.Accent), s.NoShrink(true))
		}
	})
}

func activeFilterChip(key string, svg *ui.SVG, label string, onClear func()) {
	ui.Row().Key(key).Style(s.Padding(6, 2, 0, 2)).Children(func() {
		ui.ButtonBase().Key(key+"-clear").Label(locales.ClearFilter()).Tooltip(locales.ClearFilter()).Style(
			s.Height(22), s.Padding(0, 7), s.Radius(6), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
			}),
		).OnClick(onClear).Children(func() {
			ui.Icon(svg).Style(s.Width(11), s.Height(11), s.NoShrink(true))
			ui.Text(label).Style(theme.FontSize(11.5), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(150))
			ui.Icon(icon.Close).Style(s.Width(10), s.Height(10), s.TextColor(theme.TextFaint), s.NoShrink(true))
		})
	})
}

func (sb *Sidebar) filterPill(t tile, selectedID string, onPick func(string)) {
	selected := t.id == selectedID
	prefix := "tile-"
	if t.isAgent {
		prefix = "agent-tile-"
	}
	b := ui.ButtonBase().Key(prefix+t.id).Label(t.name).Style(
		s.Height(24), s.Padding(0, 8), s.Gap(5), s.Radius(6), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if selected {
				return s.Of(s.Background(pal.RowSelected), s.TextColor(pal.Text))
			}
			return s.Of(s.Background(s.Transparent), s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	)
	tip := t.tip
	if tip != "" {
		tip += "\n" + locales.SideTasks(t.tasks)
	} else {
		tip = locales.SideTasks(t.tasks)
	}
	b.Tooltip(tip)
	b.Children(func() {
		if t.flag != widget.MarkQuiet {
			widget.Dot(t.flag).Style(s.Width(6), s.Height(6), s.Radius(3))
		}
		weight := s.FontWeight(400)
		if selected {
			weight = s.FontWeight(500)
		}
		ui.Text(t.name).Style(theme.FontSize(12), weight, s.SingleLine(true))
		if t.working > 0 && t.id != "" {
			ui.Textf("%d", t.working).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true))
		}
	})
	if !selected {
		id := t.id
		b.OnClick(func() { onPick(id) })
	}
}

func initial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
