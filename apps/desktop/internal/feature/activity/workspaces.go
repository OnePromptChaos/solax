package activity

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/work"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const spacesShown = 4

type tile struct {
	id, name, tip  string
	tasks, working int
	at             time.Time
	flag           widget.Mark
}

func (s *Sidebar) tiles(l work.Lists) []tile {
	all := tile{name: locales.SideAll()}
	at := map[string]int{}
	var out []tile
	for _, p := range s.rem.Projects() {
		at[p.ID] = len(out)
		out = append(out, tile{id: p.ID, name: p.Name, tip: locales.DirOn(p.Path, p.Machine)})
	}
	for _, j := range s.rem.Tasks() {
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
	items := slices.Concat(l.Needs, l.Working, l.Ended)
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

func (s *Sidebar) workspaces(c *ui.Context, pal *theme.Palette, all work.Lists, space string) {
	if len(s.rem.Projects()) == 0 {
		return
	}
	heading(c, pal, "spaces", locales.SideWorkspaces(), 0)
	tiles := s.tiles(all)
	shown := tiles
	if !s.spaces && len(tiles) > spacesShown {
		shown = slices.Clone(tiles[:spacesShown])
		if i := slices.IndexFunc(tiles, func(t tile) bool { return t.id == space }); i >= spacesShown {
			shown[spacesShown-1] = tiles[i]
		}
	}
	ui.Column(c.Key("tiles")).Gap(6).Padding(2, 2, 0, 2).Children(func() {
		for i := 0; i < len(shown); i += 2 {
			ui.Row(c.Key(i)).Gap(6).AlignItems(ui.Stretch).Children(func() {
				s.tile(c, pal, shown[i], space)
				if i+1 < len(shown) {
					s.tile(c, pal, shown[i+1], space)
					return
				}
				ui.Box(c).Grow(1).Basis(0)
			})
		}
	})
	if len(tiles) > spacesShown && moreButton(c, pal, "spaces", len(tiles)-spacesShown, s.spaces) {
		s.spaces = !s.spaces
	}
}

func (s *Sidebar) tile(c *ui.Context, pal *theme.Palette, t tile, space string) {
	selected := t.id == space
	b := ui.ButtonBase(c.Key("tile-"+t.id)).Grow(1).Basis(0).MinWidth(0).Padding(7, 8).Gap(8).Radius(10).AlignItems(ui.Center).Label(t.name)
	if t.tip != "" {
		b.Tooltip(t.tip)
	}
	switch {
	case selected:
		b.Background(pal.RowSelected).Border(1, ui.Transparent)
	case b.Hovered():
		b.Background(pal.RowHover).Border(1, pal.Divider)
	default:
		b.Background(pal.Panel).Border(1, pal.Divider)
	}
	b.Children(func() {
		ui.Box(c).Size(24, 24).Radius(7).Center().Shrink(0).Background(pal.Chip).Children(func() {
			if t.id == "" {
				ui.Icon(c, icon.All).Size(12, 12).TextColor(pal.TextMuted)
				return
			}
			ui.Text(c, initial(t.name)).FontSize(12).FontWeight(600).TextColor(pal.TextMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, t.name).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				if t.working > 0 {
					ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Tooltip(locales.SideWorkingCount(t.working)).Children(func() {
						widget.StatusIcon(c, "running", false, 10)
						ui.Textf(c, "%d", t.working).FontSize(11.5).TextColor(pal.TextMuted).FontFeatures("tnum")
					})
				}
			})
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.SideTasks(t.tasks)).FontSize(11.5).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				if t.flag != widget.MarkQuiet {
					widget.Dot(c, t.flag).Size(6, 6).Radius(3)
				}
			})
		})
	})
	if b.Clicked() && !selected {
		s.setSpace(t.id)
	}
}

func initial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
