package widget

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type EmblemSize int

const (
	EmblemRow EmblemSize = iota
	EmblemPage
	EmblemSmall
)

// Emblem is the icon of an agent, a machine or a project on a tile. A dot on
// its corner shows whether it is online. EmblemSmall has no dot.
func Emblem(svg *ui.SVG, online bool, size EmblemSize) {
	box, radius, glyph, dot := float32(32), float32(9), float32(16), float32(10)
	switch size {
	case EmblemPage:
		box, radius, glyph, dot = 44, 12, 22, 13
	case EmblemSmall:
		box, radius, glyph, dot = 26, 7, 13, 0
	}
	ui.Box().Style(
		s.Width(box), s.Height(box), s.Radius(radius), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(theme.Chip), s.TextColor(theme.TextMuted),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(glyph), s.Height(glyph))
		if dot == 0 {
			return
		}
		ui.Box().Style(
			s.Position(s.Absolute), s.Right(-dot/4), s.Bottom(-dot/4), s.Width(dot), s.Height(dot), s.Radius(dot/2),
			s.BorderWidth(dot/5), s.BorderColor(theme.Card),
			s.Background(func() s.Color {
				if online {
					return theme.For().Success
				}
				return theme.For().TextFaint
			}),
		)
	})
}

const maxSlots = 8

// Slots shows the Max concurrent of an agent: a cell for each task that it can
// run at the same time, filled for each task that runs now.
func Slots(limit, running int, large bool) {
	w, h, r, gap := float32(5), float32(12), float32(1.5), float32(2)
	if large {
		w, h, r, gap = 8, 20, 2, 3
	}
	ui.Row().Label(locales.RunningOf(running, limit)).Style(s.Gap(gap), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		for i := range min(limit, maxSlots) {
			on := i < running
			ui.Box().Style(s.Width(w), s.Height(h), s.Radius(r), s.Background(func() s.Color {
				pal := theme.For()
				if on {
					return pal.Text
				}
				return pal.Text.Alpha(0.13)
			}))
		}
	})
}

const (
	itemPad  = 14
	itemGap  = 12
	chevronW = 12
)

// Item is a row in a list of agents, machines or projects: fn draws an Emblem,
// the Lines and the Cells, and Item adds a chevron to show that it opens a
// page.
func Item(key, label string, onClick func(), fn func()) ui.Element {
	r := ui.ButtonBase().Key(key).Label(label).Style(
		s.MinHeight(58), s.Padding(0, itemPad), s.Gap(itemGap), s.Align(s.Center),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			return s.Of(s.Background(s.Transparent), s.Hover(s.Background(theme.For().RowHover)))
		}),
	).Children(func() {
		fn()
		ui.Icon(icon.Chevron).Style(s.Width(chevronW), s.Height(chevronW), s.TextColor(theme.TextFaint), s.NoShrink(true))
	})
	if onClick != nil {
		r.OnClick(onClick)
	}
	return r
}

// Lines is the text of an Item: the name with its tags, over a description.
// With no description, it shows empty in a fainter color.
func Lines(name string, tags func(), desc, empty string) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(
				theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			if tags != nil {
				tags()
			}
		})
		col := theme.TextMuted
		if desc == "" {
			desc, col = empty, theme.TextFaint
		}
		if desc != "" {
			ui.Text(desc).Style(theme.FontSize(12.5), s.TextColor(col), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		}
	})
}

// Cell is a column of an Item, W wide. The Caption of the column has the same
// W, so that they line up.
func Cell(w float32, end bool, fn func()) {
	justify := s.Start
	if end {
		justify = s.End
	}
	ui.Row().Style(s.Width(w), s.NoShrink(true), s.MinWidth(0), s.Gap(5), s.Align(s.Center), s.Justify(justify)).Children(fn)
}

// CellText is the text of a Cell, in one line.
func CellText[V ui.StringValue](value V, faint bool) ui.Element {
	col := theme.TextMuted
	if faint {
		col = theme.TextFaint
	}
	return ui.Text(value).Style(theme.FontSize(12.5), s.TextColor(col), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
}

type Caption struct {
	Text string
	W    float32
	End  bool
}

// GroupSpec is the line above the card of a Group: the name of the group with
// its icon and count, and the captions of the columns of its Items.
type GroupSpec struct {
	Icon  *ui.SVG
	Title string
	Count string
	Cols  []Caption
}

// Group is a list of Items in a Card, under a line that names the group and
// its columns.
func Group(key string, g GroupSpec, body func()) {
	ui.Column().Key(key).Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(itemGap), s.Align(s.End), s.Padding(0, itemPad), s.MinHeight(18)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
				if g.Icon != nil {
					ui.Icon(g.Icon).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextFaint), s.NoShrink(true))
				}
				ui.Text(g.Title).Style(theme.FontSize(12), s.FontWeight(500), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				if g.Count != "" {
					ui.Text(g.Count).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
				}
			})
			for _, c := range g.Cols {
				Cell(c.W, c.End, func() {
					ui.Text(c.Text).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true))
				})
			}
			if len(g.Cols) > 0 {
				ui.Box().Style(s.Width(chevronW), s.NoShrink(true))
			}
		})
		Card(body)
	})
}

// Fact is one fact on the line under the name of an item page, with an
// optional icon. Facts shows them with a dot between them.
func Fact(svg *ui.SVG, value string, mono bool) {
	ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if svg != nil {
			ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextMuted), s.NoShrink(true))
		}
		attrs := []s.Attr{theme.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true)}
		if mono {
			attrs = append(attrs, s.Font("monospace"), theme.FontSize(12))
		}
		ui.Text(value).Selectable().Style(attrs...)
	})
}

// FactLink is a Fact that opens a page, such as the machine of an agent.
func FactLink(svg *ui.SVG, value string, onClick func()) {
	ui.ButtonBase().Label(value).Style(
		s.Gap(4), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(12), s.Height(12), s.NoShrink(true))
		ui.Text(value).Style(theme.FontSize(13), s.SingleLine(true))
	}).OnClick(onClick)
}

// Facts is the line under the name of an item page: whether it is online, then
// the other facts, with a dot between them.
func Facts(online bool, facts ...func()) {
	m, word := OnOff(online)
	Dot(m)
	ui.Text(word).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true), s.NoShrink(true))
	for _, f := range facts {
		ui.Text("·").Style(theme.FontSize(13), s.TextColor(theme.TextFaint), s.NoShrink(true))
		f()
	}
}

// TaskLine is a task in the list of an agent or of a project.
type TaskLine struct {
	ID      string
	State   string
	Code    string
	Title   string
	Tag     string
	TagIcon *ui.SVG
	When    func() string
	Open    func()
}

// TaskRow shows a TaskLine: its state, number, title, a tag for its agent or
// project, and its time. A click opens the task.
func TaskRow(t TaskLine) {
	r := ui.ButtonBase().Key(t.ID).Label(t.Title).Style(
		s.MinHeight(40), s.Padding(0, itemPad), s.Gap(10), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			return s.Of(s.Background(s.Transparent), s.Hover(s.Background(theme.For().RowHover)))
		}),
	).Children(func() {
		StatusIcon(t.State, false, 12)
		if t.Code != "" {
			ui.Text(t.Code).Style(s.Width(44), s.NoShrink(true), s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true))
		}
		titleCol := theme.Text
		if t.State == "queued" {
			titleCol = theme.TextMuted
		}
		ui.Text(t.Title).Style(theme.FontSize(13), s.TextColor(titleCol), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		if t.Tag != "" {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Padding(2, 7, 2, 6), s.Radius(6), s.Background(theme.Chip)).Children(func() {
				if t.TagIcon != nil {
					ui.Icon(t.TagIcon).Style(s.Width(11), s.Height(11), s.TextColor(theme.TextMuted), s.NoShrink(true))
				}
				ui.Text(t.Tag).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted), s.SingleLine(true))
			})
		}
		if t.When != nil {
			ui.Text(t.When).Style(s.Width(56), s.NoShrink(true), theme.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.TextAlign(s.End), s.SingleLine(true))
		}
	})
	if t.Open != nil {
		r.OnClick(t.Open)
	}
}

// SaveBar floats at the bottom of a page while a draft has changes. Cancel
// drops the changes, and Save sends them.
func SaveBar(busy func() bool, cancel, save func()) {
	ui.Row().Key("save-bar").Style(
		s.Gap(8), s.Align(s.Center), s.Padding(6, 6, 6, 14), s.Radius(12), s.Background(theme.Popover),
		theme.Floating(),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(theme.Accent), s.NoShrink(true))
		ui.Text(locales.UnsavedChanges()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Margin(0, 8, 0, 0))
		Button(locales.Cancel(), PlainButton, busy, cancel)
		Button(locales.Save(), PrimaryButton, busy, save)
	})
}
