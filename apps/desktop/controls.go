package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const controlH = 28

func face(e ui.Element, pal *palette, bg ui.Color) ui.Element {
	return e.Background(bg).InsetShadow(0, 0, 0, 1, pal.text.Alpha(0.1))
}

type buttonKind int

const (
	plainButton buttonKind = iota
	primaryButton
	dangerButton
	removeButton
)

func button(c *ui.Context, key, label string, kind buttonKind, disabled bool) bool {
	return buttonBase(c, key, label, kind, disabled).Clicked() && !disabled
}

func buttonBase(c *ui.Context, key, label string, kind buttonKind, disabled bool) ui.Element {
	pal := paletteFor(c)
	b := ui.ButtonBase(c.Key(key)).Height(controlH).Padding(0, 12).Radius(8).AlignItems(ui.Center).Shrink(0).
		Label(label).Disabled(disabled)
	bg, fg := pal.control, pal.text
	switch kind {
	case primaryButton:
		bg, fg = pal.text, pal.card
	case dangerButton:
		bg, fg = pal.danger, ui.Hex("#ffffff")
	case removeButton:
		fg = pal.danger
	}
	filled := kind == primaryButton || kind == dangerButton
	switch {
	case disabled:
		b.Opacity(0.4)
	case b.Pressed():
		bg = bg.Mix(pal.card, 0.2)
	case b.Hovered() && filled:
		bg = bg.Mix(pal.card, 0.12)
	case b.Hovered():
		bg = pal.controlHover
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

func textField(c *ui.Context, key string, value *string, placeholder string) ui.Element {
	var in ui.Element
	frame := ui.Row(c.Key(key)).Grow(1).MinWidth(0).Height(controlH + 2).AlignItems(ui.Center)
	frame.Children(func() {
		in = ui.TextInputBase(c.Key("in"), value).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).Padding(0, 10).FontSize(13).
			Placeholder(placeholder).Label(placeholder)
	})
	return fieldFace(c, frame, in)
}

func textArea(c *ui.Context, key string, value *string, placeholder string, h float32) ui.Element {
	var in ui.Element
	frame := ui.Column(c.Key(key)).Grow(1).MinWidth(0)
	frame.Children(func() {
		in = ui.TextAreaBase(c.Key("in"), value).Height(h).Padding(8, 10).FontSize(13).LineHeight(1.45).
			Placeholder(placeholder).Label(placeholder)
	})
	return fieldFace(c, frame, in)
}

func fieldFace(c *ui.Context, frame, in ui.Element) ui.Element {
	pal := paletteFor(c)
	focus := frame.Animate("focus", b2f(in.Focused()), 120*time.Millisecond)
	frame.Radius(8).Cursor(ui.CursorText).Background(pal.composer).InsetShadow(0, 0, 0, 1, pal.text.Alpha(0.12+0.2*focus))
	return in
}

func selectField(c *ui.Context, key string, value *string, options []string) ui.Element {
	pal := paletteFor(c)
	sel := ui.SelectBase(c.Key(key), value)
	tr := sel.Trigger.Grow(1).MinWidth(0).Height(controlH).Padding(0, 10, 0, 12).Gap(8).Radius(8).AlignItems(ui.Center).Label(*value)
	bg := pal.control
	if tr.Hovered() {
		bg = pal.controlHover
	}
	face(tr, pal, tr.AnimateColor("bg", bg, ui.Animation{Duration: 90 * time.Millisecond})).TextColor(pal.text)
	tr.Children(func() {
		ui.Text(c, *value).FontSize(13).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		ui.Icon(c, chevronIcon).Size(9, 9).Rotate(90).TextColor(pal.textMuted).Shrink(0)
	})
	sel.Popup(func(panel ui.Element) {
		floating(panel.Margin(4, 0, 0, 0).Padding(4).Radius(10).Background(pal.popover), pal)
		for _, opt := range options {
			item := sel.Item(opt).Height(28).Padding(0, 10).Radius(6).AlignItems(ui.Center).TextColor(pal.text)
			switch {
			case item.Highlighted():
				item.Background(pal.rowSelected)
			case opt == *value:
				item.Background(pal.rowHover)
			}
			item.Children(func() { ui.Text(c, opt).FontSize(13).SingleLine() })
		}
	})
	return tr
}

func taskLive(state string) bool { return state == "queued" || state == "running" }

func statusIcon(c *ui.Context, pal *palette, state string, unread bool, size float32) ui.Element {
	box := ui.Box(c).Size(size, size).Shrink(0).Label(stateWord(state))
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
			ring(1.5, pal.textFaint)
		case "waiting":
			ring(1.5, pal.attention)
			var dot ui.Path
			dot.Circle(cx, cy, rad*0.32)
			p.FillPath(&dot, pal.attention)
		case "running":
			ring(1.7, pal.text.Alpha(0.13))
			p.AnimationFrame()
			deg := float32(p.Now().UnixMilli()%1000) / 1000 * 360
			p.Transform(ui.Rotation(deg), cx, cy, func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, 0.3), 1.7, pal.text)
			})
		case "failed":
			col := pal.danger
			if !unread {
				col = col.Alpha(0.75)
			}
			disc(col)
			p.Line(cx, cy-rad*0.45, cx, cy+rad*0.08, 1.7, pal.onDone)
			var dot ui.Path
			dot.Circle(cx, cy+rad*0.42, 1)
			p.FillPath(&dot, pal.onDone)
		case "cancelled":
			ring(1.5, pal.textFaint)
			k := rad * 0.38
			p.Line(cx-k, cy-k, cx+k, cy+k, 1.5, pal.textFaint)
			p.Line(cx+k, cy-k, cx-k, cy+k, 1.5, pal.textFaint)
		default:
			if unread {
				disc(pal.done)
				check := (&ui.Path{}).MoveTo(cx-rad*0.42, cy+0.2).LineTo(cx-rad*0.08, cy+rad*0.36).LineTo(cx+rad*0.46, cy-rad*0.34)
				p.StrokePath(check, 1.6, pal.onDone)
				return
			}
			check := (&ui.Path{}).MoveTo(cx-rad*0.62, cy+0.4).LineTo(cx-rad*0.12, cy+rad*0.5).LineTo(cx+rad*0.66, cy-rad*0.46)
			p.StrokePath(check, 1.5, pal.textFaint)
		}
	})
	return box
}

type segment struct{ value, label string }

func segmented(c *ui.Context, key, value string, segs []segment) (string, bool) {
	pal := paletteFor(c)
	chosen, changed := value, false
	ui.Row(c.Key(key)).Padding(3).Gap(2).Radius(9).Background(pal.chip).Shrink(0).Role(ui.RoleTabList).Children(func() {
		for _, s := range segs {
			on := s.value == value
			b := ui.ButtonBase(c.Key(s.value)).Padding(4, 12).Radius(7).Label(s.label).Role(ui.RoleTab).Selected(on)
			ink := pal.textMuted
			switch {
			case on:
				b.Background(pal.card).Shadow(0, 1, 2, 0, pal.rowShadow)
				ink = pal.text
			case b.Hovered():
				ink = pal.text
			}
			b.Children(func() { ui.Text(c, s.label).FontSize(12.5).FontWeight(500).TextColor(ink).SingleLine() })
			if b.Clicked() && !on {
				chosen, changed = s.value, true
			}
		}
	})
	return chosen, changed
}
