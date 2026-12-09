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
)

const spacesShown = 4

type tile struct {
	id, name, tip  string
	tasks, working int
	at             time.Time
	flag           widget.Mark
}

func (sb *Sidebar) tiles(l work.Lists) []tile {
	all := tile{name: locales.SideAll()}
	at := map[string]int{}
	var out []tile
	for _, p := range sb.rem.Projects() {
		at[p.ID] = len(out)
		out = append(out, tile{id: p.ID, name: p.Name, tip: locales.DirOn(p.Path, p.Machine)})
	}
	for _, j := range sb.rem.Tasks() {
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

func (sb *Sidebar) workspaces(all work.Lists, space string) {
	if len(sb.rem.Projects()) == 0 {
		return
	}
	heading("spaces", locales.SideWorkspaces(), 0)
	tiles := sb.tiles(all)
	open := sb.spaces.Get()
	shown := tiles
	if !open && len(tiles) > spacesShown {
		shown = slices.Clone(tiles[:spacesShown])
		if i := slices.IndexFunc(tiles, func(t tile) bool { return t.id == space }); i >= spacesShown {
			shown[spacesShown-1] = tiles[i]
		}
	}
	ui.Column().Key("tiles").Style(s.Gap(6), s.Padding(2, 2, 0, 2)).Children(func() {
		for i := 0; i < len(shown); i += 2 {
			ui.Row().Key(i).Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
				sb.tileView(shown[i], space)
				if i+1 < len(shown) {
					sb.tileView(shown[i+1], space)
					return
				}
				ui.Box().Style(s.Grow(1), s.Basis(0))
			})
		}
	})
	if len(tiles) > spacesShown {
		moreButton("spaces", len(tiles)-spacesShown, open, func() { sb.spaces.Set(!sb.spaces.Peek()) })
	}
}

func (sb *Sidebar) tileView(t tile, space string) {
	selected := t.id == space
	b := ui.ButtonBase().Key("tile-" + t.id).Label(t.name).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(7, 8), s.Gap(8), s.Radius(10), s.Align(s.Center),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if selected {
				return s.Of(s.Background(pal.RowSelected), s.BorderColor(s.Transparent))
			}
			return s.Of(s.Background(pal.Panel), s.BorderColor(pal.Divider), s.Hover(s.Background(pal.RowHover)))
		}),
	)
	if t.tip != "" {
		b.Tooltip(t.tip)
	}
	b.Children(func() {
		ui.Box().Style(
			s.Width(24), s.Height(24), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
			s.NoShrink(true), s.Background(theme.Chip),
		).Children(func() {
			if t.id == "" {
				ui.Icon(icon.All).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextMuted))
				return
			}
			ui.Text(initial(t.name)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(theme.TextMuted))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text(t.name).Style(
					s.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				if t.working > 0 {
					ui.Row().Tooltip(locales.SideWorkingCount(t.working)).Style(
						s.Gap(3), s.Align(s.Center), s.NoShrink(true),
					).Children(func() {
						widget.StatusIcon("running", false, 10)
						ui.Textf("%d", t.working).Style(s.FontSize(11.5), s.TextColor(theme.TextMuted), s.FontFeatures("tnum"))
					})
				}
			})
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text(locales.SideTasks(t.tasks)).Style(
					s.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				if t.flag != widget.MarkQuiet {
					widget.Dot(t.flag).Style(s.Width(6), s.Height(6), s.Radius(3))
				}
			})
		})
	})
	if !selected {
		id := t.id
		b.OnClick(func() { sb.setSpace(id) })
	}
}

func initial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
