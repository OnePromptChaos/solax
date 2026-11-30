package widget

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

const controlH = 28

func face(e ui.Element, pal *theme.Palette, bg ui.Color) ui.Element {
	return e.Background(bg).InsetShadow(0, 0, 0, 1, pal.Text.Alpha(0.1))
}

type ButtonKind int

const (
	PlainButton ButtonKind = iota
	PrimaryButton
	DangerButton
	RemoveButton
)

func Button(c *ui.Context, key, label string, kind ButtonKind, disabled bool) bool {
	return buttonBase(c, key, label, kind, disabled).Clicked() && !disabled
}

func buttonBase(c *ui.Context, key, label string, kind ButtonKind, disabled bool) ui.Element {
	pal := theme.For(c)
	b := ui.ButtonBase(c.Key(key)).Height(controlH).Padding(0, 12).Radius(8).AlignItems(ui.Center).Shrink(0).
		Label(label).Disabled(disabled)
	bg, fg := pal.Control, pal.Text
	switch kind {
	case PrimaryButton:
		bg, fg = pal.Text, pal.Card
	case DangerButton:
		bg, fg = pal.Danger, ui.Hex("#ffffff")
	case RemoveButton:
		fg = pal.Danger
	}
	filled := kind == PrimaryButton || kind == DangerButton
	switch {
	case disabled:
		b.Opacity(0.4)
	case b.Pressed():
		bg = bg.Mix(pal.Card, 0.2)
	case b.Hovered() && filled:
		bg = bg.Mix(pal.Card, 0.12)
	case b.Hovered():
		bg = pal.ControlHover
	}
	bg = b.AnimateColor("bg", bg, ui.Animation{Duration: 90 * time.Millisecond})
	if filled {
		b.Background(bg)
	} else {
		face(b, pal, bg)
	}
	b.TextColor(fg).Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(500).SingleLine()
	})
	return b
}

func IconButton(c *ui.Context, key string, svg *ui.SVG, label string, fn func()) ui.Element {
	pal := theme.For(c)
	b := ui.ButtonBase(c.Key(key)).Size(28, 26).Radius(6).Center().TextColor(pal.TextMuted).Label(label).Tooltip(label)
	if b.Pressed() {
		b.Background(pal.RowHover.Alpha(0.12))
	} else if b.Hovered() {
		b.Background(pal.RowHover).TextColor(pal.Text)
	}
	b.Children(func() { ui.Icon(c, svg).Size(16, 16) })
	if b.Clicked() {
		fn()
	}
	return b
}

func TextField(c *ui.Context, key string, value *string, placeholder string) ui.Element {
	var in ui.Element
	frame := ui.Row(c.Key(key)).Grow(1).MinWidth(0).Height(controlH + 2).AlignItems(ui.Center)
	frame.Children(func() {
		in = ui.TextInputBase(c.Key("in"), value).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).Padding(0, 10).FontSize(13).
			Placeholder(placeholder).Label(placeholder)
	})
	return fieldFace(c, frame, in)
}

func TextArea(c *ui.Context, key string, value *string, placeholder string, h float32) ui.Element {
	var in ui.Element
	frame := ui.Column(c.Key(key)).Grow(1).MinWidth(0)
	frame.Children(func() {
		in = ui.TextAreaBase(c.Key("in"), value).Height(h).Padding(8, 10).FontSize(13).LineHeight(1.45).
			Placeholder(placeholder).Label(placeholder)
	})
	return fieldFace(c, frame, in)
}

func fieldFace(c *ui.Context, frame, in ui.Element) ui.Element {
	pal := theme.For(c)
	focus := frame.Animate("focus", b2f(in.Focused()), 120*time.Millisecond)
	frame.Radius(8).Cursor(ui.CursorText).Background(pal.Composer).InsetShadow(0, 0, 0, 1, pal.Text.Alpha(0.12+0.2*focus))
	return in
}

func Select(c *ui.Context, key string, value *string, options []string) ui.Element {
	pal := theme.For(c)
	sel := ui.SelectBase(c.Key(key), value)
	tr := sel.Trigger.Grow(1).MinWidth(0).Height(controlH).Padding(0, 10, 0, 12).Gap(8).Radius(8).AlignItems(ui.Center).Label(*value)
	bg := pal.Control
	if tr.Hovered() {
		bg = pal.ControlHover
	}
	face(tr, pal, tr.AnimateColor("bg", bg, ui.Animation{Duration: 90 * time.Millisecond})).TextColor(pal.Text)
	tr.Children(func() {
		ui.Text(c, *value).FontSize(13).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		ui.Icon(c, icon.Chevron).Size(9, 9).Rotate(90).TextColor(pal.TextMuted).Shrink(0)
	})
	sel.Popup(func(panel ui.Element) {
		theme.Floating(panel.Margin(4, 0, 0, 0).Padding(4).Radius(10).Background(pal.Popover), pal)
		for _, opt := range options {
			item := sel.Item(opt).Height(28).Padding(0, 10).Radius(6).AlignItems(ui.Center).TextColor(pal.Text)
			switch {
			case item.Highlighted():
				item.Background(pal.RowSelected)
			case opt == *value:
				item.Background(pal.RowHover)
			}
			item.Children(func() { ui.Text(c, opt).FontSize(13).SingleLine() })
		}
	})
	return tr
}

func Choose(c *ui.Context, key, value string, values []string, label func(string) string) (string, bool) {
	labels := make([]string, len(values))
	shown := ""
	for i, v := range values {
		labels[i] = label(v)
		if v == value {
			shown = labels[i]
		}
	}
	if !Select(c, key, &shown, labels).Changed() {
		return value, false
	}
	for i, l := range labels {
		if l == shown {
			return values[i], values[i] != value
		}
	}
	return value, false
}

func StatusIcon(c *ui.Context, state string, unread bool, size float32) ui.Element {
	pal := theme.For(c)
	box := ui.Box(c).Size(size, size).Shrink(0).Label(text.StateWord(state))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := min(r.W, r.H)/2 - 1
		ring := func(w float32, col ui.Color) {
			var path ui.Path
			path.Circle(cx, cy, rad)
			p.StrokePath(&path, w, col)
		}
		disc := func(col ui.Color) {
			var path ui.Path
			path.Circle(cx, cy, rad+0.5)
			p.FillPath(&path, col)
		}
		switch state {
		case "queued":
			ring(1.5, pal.TextFaint)
		case "waiting":
			ring(1.5, pal.Attention)
			var dot ui.Path
			dot.Circle(cx, cy, rad*0.32)
			p.FillPath(&dot, pal.Attention)
		case "running":
			ring(1.7, pal.Text.Alpha(0.13))
			p.AnimationFrame()
			deg := float32(p.Now().UnixMilli()%1000) / 1000 * 360
			p.Transform(ui.Rotation(deg), cx, cy, func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, 0.3), 1.7, pal.Text)
			})
		case "failed":
			col := pal.Danger
			if !unread {
				col = col.Alpha(0.75)
			}
			disc(col)
			p.Line(cx, cy-rad*0.45, cx, cy+rad*0.08, 1.7, pal.OnDone)
			var dot ui.Path
			dot.Circle(cx, cy+rad*0.42, 1)
			p.FillPath(&dot, pal.OnDone)
		case "cancelled":
			ring(1.5, pal.TextFaint)
			k := rad * 0.38
			p.Line(cx-k, cy-k, cx+k, cy+k, 1.5, pal.TextFaint)
			p.Line(cx+k, cy-k, cx-k, cy+k, 1.5, pal.TextFaint)
		default:
			if unread {
				disc(pal.Done)
				check := (&ui.Path{}).MoveTo(cx-rad*0.42, cy+0.2).LineTo(cx-rad*0.08, cy+rad*0.36).LineTo(cx+rad*0.46, cy-rad*0.34)
				p.StrokePath(check, 1.6, pal.OnDone)
				return
			}
			check := (&ui.Path{}).MoveTo(cx-rad*0.62, cy+0.4).LineTo(cx-rad*0.12, cy+rad*0.5).LineTo(cx+rad*0.66, cy-rad*0.46)
			p.StrokePath(check, 1.5, pal.TextFaint)
		}
	})
	return box
}

type Segment struct{ Value, Label string }

func Segmented(c *ui.Context, key, value string, segs []Segment) (string, bool) {
	pal := theme.For(c)
	chosen, changed := value, false
	ui.Row(c.Key(key)).Padding(3).Gap(2).Radius(9).Background(pal.Chip).Shrink(0).Role(ui.RoleTabList).Children(func() {
		for _, s := range segs {
			on := s.Value == value
			b := ui.ButtonBase(c.Key(s.Value)).Padding(4, 12).Radius(7).Label(s.Label).Role(ui.RoleTab).Selected(on)
			ink := pal.TextMuted
			switch {
			case on:
				b.Background(pal.Card).Shadow(0, 1, 2, 0, pal.RowShadow)
				ink = pal.Text
			case b.Hovered():
				ink = pal.Text
			}
			b.Children(func() { ui.Text(c, s.Label).FontSize(12.5).FontWeight(500).TextColor(ink).SingleLine() })
			if b.Clicked() && !on {
				chosen, changed = s.Value, true
			}
		}
	})
	return chosen, changed
}

func Kbd(c *ui.Context, keys string) {
	pal := theme.For(c)
	ui.Text(c, keys).FontSize(11).TextColor(pal.TextMuted).Padding(1, 5).Radius(4).Background(pal.Kbd).SingleLine().Shrink(0)
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
