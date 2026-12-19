package activity

import (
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

type filterAgent struct {
	id, name, machine string
	runtime           protocol.Kind
}

func (sb *Sidebar) filterAgents() []filterAgent {
	var out []filterAgent
	byName := map[string]int{}
	byID := map[string]int{}
	for _, a := range sb.rem.Agents() {
		if a.Role == "super" {
			continue
		}
		if _, exists := byName[a.Name]; exists {
			continue
		}
		idx := len(out)
		byName[a.Name] = idx
		if a.ID != "" {
			byID[a.ID] = idx
		}
		out = append(out, filterAgent{id: a.ID, name: a.Name, machine: a.Machine, runtime: a.Runtime})
	}
	for _, j := range sb.rem.Tasks() {
		if j.Agent == "" {
			continue
		}
		if j.AgentID != "" {
			if _, ok := byID[j.AgentID]; ok {
				continue
			}
		}
		if _, ok := byName[j.Agent]; ok {
			continue
		}
		idx := len(out)
		byName[j.Agent] = idx
		if j.AgentID != "" {
			byID[j.AgentID] = idx
		}
		out = append(out, filterAgent{id: j.AgentID, name: j.Agent})
	}
	return out
}

func (sb *Sidebar) resolveAgent(key string) (id, name string) {
	if key == "" {
		return "", ""
	}
	for _, a := range sb.filterAgents() {
		if a.name == key || (a.id != "" && a.id == key) {
			return a.id, a.name
		}
	}
	return "", ""
}

func (sb *Sidebar) agentRuntime(name string) protocol.Kind {
	for _, a := range sb.filterAgents() {
		if a.name == name {
			return a.runtime
		}
	}
	return ""
}

func (sb *Sidebar) tiles(l work.Lists) []tile {
	return sb.workspaceTiles(l, "", "")
}

func (sb *Sidebar) workspaceTiles(l work.Lists, agentID, agentName string) []tile {
	all := tile{name: locales.SideAll()}
	at := map[string]int{}
	var out []tile
	for _, p := range sb.rem.Projects() {
		at[p.ID] = len(out)
		out = append(out, tile{id: p.ID, name: p.Name, tip: locales.DirOn(p.Path, p.Machine)})
	}
	for _, j := range sb.rem.Tasks() {
		if !taskMatchesAgent(j, agentID, agentName) {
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
	scoped := l.ByAgent(agentID, agentName)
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

func (sb *Sidebar) agentTiles(l work.Lists, projectID string) []tile {
	all := tile{name: locales.SideAll(), isAgent: true}
	agents := sb.filterAgents()
	atName := make(map[string]int, len(agents))
	atID := make(map[string]int, len(agents))
	out := make([]tile, 0, len(agents))
	for _, a := range agents {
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
			id: a.name, agentID: a.id, name: a.name, tip: tip,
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
		if j.AgentID != "" {
			idx, ok = atID[j.AgentID]
		}
		if !ok {
			idx, ok = atName[j.Agent]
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
			if !it.ByAgent(t.agentID, t.id) {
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

func taskMatchesAgent(j protocol.Task, agentID, agentName string) bool {
	if agentID == "" && agentName == "" {
		return true
	}
	return (agentID != "" && j.AgentID == agentID) || (agentName != "" && j.Agent == agentName)
}

func (sb *Sidebar) filters(all work.Lists, proj protocol.Project, hasProj bool, agID, agName string) {
	hasProjects := len(sb.rem.Projects()) > 0
	hasAgents := len(sb.filterAgents()) > 0
	if !hasProjects && !hasAgents {
		return
	}
	tab := sb.tab.Get()
	if tab == tabAgents && !hasAgents {
		tab = tabWorkspaces
	} else if tab != tabAgents && !hasProjects {
		tab = tabAgents
	}
	hasAg := agName != ""

	if hasProjects && hasAgents {
		sb.filterHeader(tab, hasProj, hasAg)
	} else if tab == tabAgents {
		heading("agents-filter", locales.NavAgents(), 0)
	} else {
		heading("spaces", locales.SideWorkspaces(), 0)
	}

	var tiles []tile
	var selected string
	var openSig *ui.Signal[bool]
	var keyPrefix string
	var onPick func(string)
	if tab == tabAgents {
		tiles = sb.agentTiles(all, proj.ID)
		selected = agName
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
		activeFilterChip("active-agent", icon.Runtime(sb.agentRuntime(agName)), agName, func() { sb.setAgent("") })
	} else if tab == tabAgents && hasProj {
		activeFilterChip("active-space", icon.Folder, proj.Name, func() { sb.setSpace("") })
	}
}

func (sb *Sidebar) filterHeader(tab string, hasProj, hasAg bool) {
	ui.Row().Key("head-filters").Style(
		s.Height(26), s.Margin(4, 0, 2, 0), s.Padding(0, 2, 0, 2), s.Gap(2), s.Align(s.Center),
	).Children(func() {
		filterTabButton("tab-spaces", locales.SideWorkspaces(), locales.SideFilterWorkspaces(), tab == tabWorkspaces, hasProj, func() { sb.setTab(tabWorkspaces) })
		filterTabButton("tab-agents", locales.NavAgents(), locales.SideFilterAgents(), tab == tabAgents, hasAg, func() { sb.setTab(tabAgents) })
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
