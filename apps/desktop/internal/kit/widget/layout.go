package widget

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	Gutter     = 20
	SectionPad = 16
	FieldW     = 260
	ReadW      = 720
	HeaderH    = 52

	pageW = 760
	wideW = 1040
	itemH = 44
	rowH  = 30
)

type PageSpec struct {
	Icon    *ui.SVG
	Title   string
	Sub     string
	Actions func()
	Wide    bool
}

func ShowPage(c *ui.Context, p PageSpec, body func()) {
	Header(c, p)
	ui.Scroll(c.Key("page")).Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).Justify(ui.Center).Padding(8, Gutter, 32, Gutter).Children(func() {
			w := float32(pageW)
			if p.Wide {
				w = wideW
			}
			ui.Column(c).Grow(1).MinWidth(0).MaxWidth(w).Gap(28).Children(body)
		})
	})
}

func Header(c *ui.Context, p PageSpec) {
	pal := theme.For(c)
	ch := currentChrome()
	bar := c.TitleBar()
	ui.Row(c.Key("header")).Height(HeaderH).Shrink(0).Gap(8).AlignItems(ui.Center).Padding(0, 12, 0, Gutter).
		DragWindow().Children(func() {
		if ch.SidebarShown < 0.5 {
			if bar.Left > 0 {
				ui.Box(c).Width(max(bar.Left-Gutter, 0)).Shrink(0)
			}
			if ch.ToggleSidebar != nil {
				IconButton(c, "show-sidebar", icon.Sidebar, text.Tip(locales.ShowSidebar(), "sidebar.toggle"), ch.ToggleSidebar)
			}
		}
		if p.Icon != nil {
			ui.Icon(c, p.Icon).Size(14, 14).TextColor(pal.TextMuted).Shrink(0)
		}
		ui.Text(c, p.Title).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		ui.Text(c, p.Sub).FontSize(13).TextColor(pal.TextFaint).SingleLine().Ellipsis("…").Grow(1).Shrink(2).MinWidth(0)
		if p.Actions != nil {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(p.Actions)
		}
	})
}

type SectionSpec struct {
	Title   string
	Count   string
	Desc    string
	Lead    func()
	Actions func()
	Footer  func()
}

func Section(c *ui.Context, key string, s SectionSpec, body func()) {
	pal := theme.For(c)
	ui.Column(c.Key(key)).Gap(10).Children(func() {
		if s.Title != "" || s.Actions != nil || s.Desc != "" {
			ui.Column(c).Gap(2).Padding(0, 2).Children(func() {
				if s.Title != "" || s.Actions != nil {
					ui.Row(c).Gap(8).AlignItems(ui.Center).MinHeight(28).Children(func() {
						if s.Lead != nil {
							s.Lead()
						}
						ui.Text(c, s.Title).FontSize(14).FontWeight(600).TextColor(pal.Text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
						if s.Count != "" {
							ui.Text(c, s.Count).FontSize(13).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
						}
						ui.Spacer(c)
						if s.Actions != nil {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(s.Actions)
						}
					})
				}
				if s.Desc != "" {
					ui.Text(c, s.Desc).FontSize(12.5).LineHeight(1.45).TextColor(pal.TextMuted)
				}
			})
		}
		ui.Column(c).Radius(12).Border(1, pal.Divider).Background(pal.Panel).Clip().Dividers(1, pal.Divider).Children(body)
		if s.Footer != nil {
			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(s.Footer)
		}
	})
}

func Row(c *ui.Context, key, label, help string, control func()) {
	pal := theme.For(c)
	ui.Row(c.Key(key)).Gap(20).AlignItems(ui.Center).MinHeight(52).Padding(10, SectionPad).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(13).TextColor(pal.Text)
			if help != "" {
				ui.Text(c, help).FontSize(12).LineHeight(1.4).TextColor(pal.TextMuted)
			}
		})
		if control != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(control)
		}
	})
}

func StackRow(c *ui.Context, key, label, help string, control func()) {
	pal := theme.For(c)
	ui.Column(c.Key(key)).Gap(8).Padding(12, SectionPad).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(13).TextColor(pal.Text)
			if help != "" {
				ui.Text(c, help).FontSize(12).LineHeight(1.4).TextColor(pal.TextMuted)
			}
		})
		control()
	})
}

func ValueText(c *ui.Context, text string, mono bool) ui.Element {
	pal := theme.For(c)
	t := ui.Text(c, text).FontSize(13).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MaxWidth(380).Selectable()
	if mono {
		t.Font("monospace").FontSize(12)
	}
	return t
}

func ListItem(c *ui.Context, key string, selected bool, label string, fn func()) ui.Element {
	pal := theme.For(c)
	r := ui.ButtonBase(c.Key(key)).MinHeight(itemH).Padding(0, SectionPad).Gap(10).AlignItems(ui.Center).Label(label)
	bg := ui.Transparent
	switch {
	case selected:
		bg = pal.RowSelected
	case r.Hovered():
		bg = pal.RowHover
	}
	r.Background(r.AnimateColor("bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
	r.Children(fn)
	return r
}

func SideRow(c *ui.Context, key string, selected bool) ui.Element {
	pal := theme.For(c)
	row := ui.ButtonBase(c.Key(key)).Height(rowH).Padding(0, 8).Gap(8).AlignItems(ui.Center).Radius(7).Shrink(0)
	bg := ui.Transparent
	switch {
	case selected:
		bg = pal.RowSelected
	case row.Hovered():
		bg = pal.RowHover
	}
	return row.Background(row.AnimateColor("bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
}

func Note(c *ui.Context, text string) {
	pal := theme.For(c)
	ui.Text(c, text).FontSize(13).LineHeight(1.45).TextColor(pal.TextMuted).Padding(14, SectionPad)
}

type Mark int

const (
	MarkQuiet Mark = iota
	MarkAccent
	MarkGood
	MarkWarn
	MarkBad
)

func (m Mark) Color(pal *theme.Palette) ui.Color {
	switch m {
	case MarkAccent:
		return pal.Accent
	case MarkGood:
		return pal.Success
	case MarkWarn:
		return pal.Attention
	case MarkBad:
		return pal.Danger
	}
	return pal.TextMuted
}

func Chip(c *ui.Context, text string, m Mark) ui.Element {
	pal := theme.For(c)
	col := m.Color(pal)
	bg := col.Alpha(0.14)
	if m == MarkQuiet {
		bg = pal.Chip
	}
	return ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(col).SingleLine().Shrink(0).
		Padding(2, 7).Radius(6).Background(bg)
}

func Dot(c *ui.Context, m Mark) ui.Element {
	pal := theme.For(c)
	col := m.Color(pal)
	if m == MarkQuiet {
		col = pal.TextFaint
	}
	return ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(col)
}

func Avatar(c *ui.Context, svg *ui.SVG, m Mark) {
	pal := theme.For(c)
	col := m.Color(pal)
	ui.Box(c).Size(24, 24).Radius(7).Center().Shrink(0).Background(col.Alpha(0.14)).TextColor(col).Children(func() {
		ui.Icon(c, svg).Size(13, 13)
	})
}

func OnOff(online bool) (Mark, string) {
	if online {
		return MarkGood, locales.Online()
	}
	return MarkQuiet, locales.Offline()
}

type EmptySpec struct {
	Icon          *ui.SVG
	Title, Detail string
	Command       string
	Action        string
	Run           func()
}

func EmptyState(c *ui.Context, e EmptySpec) {
	pal := theme.For(c)
	ui.Column(c.Key("empty")).Fill().Center().Padding(24).Gap(8).Children(func() {
		ui.Icon(c, e.Icon).Size(28, 28).TextColor(pal.TextFaint).Margin(0, 0, 8, 0)
		ui.Text(c, e.Title).FontSize(17).FontWeight(600).TextColor(pal.Text).TextAlign(ui.Center)
		ui.Text(c, e.Detail).FontSize(13).TextColor(pal.TextMuted).MaxWidth(400).TextAlign(ui.Center).LineHeight(1.45)
		if e.Command != "" {
			ui.Text(c, e.Command).Font("monospace").FontSize(12).TextColor(pal.Text).Selectable().
				Padding(8, 12).Radius(8).Background(pal.Panel).Border(1, pal.Divider).Margin(10, 0, 0, 0)
		}
		if e.Action != "" {
			ui.Row(c).Margin(10, 0, 0, 0).Children(func() {
				if Button(c, "empty-action", e.Action, PrimaryButton, false) {
					e.Run()
				}
			})
		}
	})
}
