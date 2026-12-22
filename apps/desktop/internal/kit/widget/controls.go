package widget

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const controlH = 28

func faceAttr(pal *theme.Palette, bg s.Color) s.Attr {
	return s.Of(
		s.Background(bg),
		s.Shadow(s.BoxShadow{Spread: 1, Color: pal.Text.Alpha(0.1), Inset: true}),
	)
}

type ButtonKind int

const (
	PlainButton ButtonKind = iota
	PrimaryButton
	DangerButton
	RemoveButton
)

func Button[L ui.StringValue, D ui.BoolValue](label L, kind ButtonKind, disabled D, onClick func()) ui.Element {
	b := ui.ButtonBase().Label(label).Disabled(disabled).Style(
		s.Height(controlH), s.Padding(0, 12), s.Radius(8), s.Align(s.Center), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
		s.Disabled(s.Opacity(0.4)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			bg, fg := pal.Control, pal.Text
			switch kind {
			case PrimaryButton:
				bg, fg = pal.Primary, pal.OnPrimary
			case DangerButton:
				bg, fg = pal.Danger, pal.OnSolid
			case RemoveButton:
				fg = pal.Danger
			}
			filled := kind == PrimaryButton || kind == DangerButton
			hoverBg := pal.ControlHover
			if filled {
				hoverBg = bg.Mix(pal.Card, 0.12)
			}
			pressBg := bg.Mix(pal.Card, 0.2)
			if filled {
				return s.Of(
					s.Background(bg), s.TextColor(fg),
					s.Hover(s.Background(hoverBg)),
					s.Pressed(s.Background(pressBg)),
				)
			}
			return s.Of(
				faceAttr(pal, bg), s.TextColor(fg),
				s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Background(pressBg)),
			)
		}),
	).Children(func() {
		ui.Text(label).Style(theme.FontSize(13), s.FontWeight(500), s.SingleLine(true))
	})
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b
}

func IconButton[L ui.StringValue](svg *ui.SVG, label L, fn func()) ui.Element {
	return IconButtonDynamic(svg, label, fn)
}

func IconButtonDynamic[I ui.SVGValue, L ui.StringValue](svg I, label L, fn func()) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(28), s.Height(26), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
				s.Pressed(s.Background(pal.RowHover.Alpha(0.12))),
			)
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(16), s.Height(16))
	})
	if fn != nil {
		b.OnClick(fn)
	}
	return b
}

func TextField(value *ui.Signal[string], placeholder string) *ui.TextInputElement {
	var in *ui.TextInputElement
	frame := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(controlH+2), s.Align(s.Center))
	frame.Children(func() {
		in = ui.TextInputBase(value).Placeholder(placeholder)
		in.Label(placeholder).Style(
			s.Grow(1), s.MinWidth(0), s.AlignSelf(s.Stretch), s.Padding(0, 10), theme.FontSize(13),
		)
	})
	styleFieldFrame(frame)
	return in
}

func AutocompleteField(value *ui.Signal[string], placeholder string, suggestions *ui.Signal[[]string]) *ui.TextInputElement {
	var in *ui.TextInputElement
	frame := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(controlH+2), s.Align(s.Center))
	frame.Children(func() {
		combo := ui.ComboboxBase(value)
		in = combo.Input.Placeholder(placeholder)
		in.Label(placeholder).Style(
			s.Grow(1), s.MinWidth(0), s.AlignSelf(s.Stretch), s.Padding(0, 10), theme.FontSize(13),
		)
		combo.Popup(func(panel ui.Element) {
			panel.Style(
				s.Margin(4, 0, 0, 0), s.Padding(4), s.Radius(10), s.Background(theme.Popover),
				theme.Floating(),
			)
			ui.For(suggestions, func(v string) string { return v }, func(v string) {
				item := combo.Item(v).Style(
					s.Height(28), s.Padding(0, 10), s.Radius(6), s.Align(s.Center), s.TextColor(theme.Text),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Hover(s.Background(pal.RowSelected))
					}),
				)
				item.Children(func() {
					ui.Text(v).Style(theme.FontSize(13), s.Font("monospace"), s.SingleLine(true))
				})
			})
		})
	})
	styleFieldFrame(frame)
	return in
}

func TextArea(value *ui.Signal[string], placeholder string, h float32) *ui.TextAreaElement {
	var in *ui.TextAreaElement
	frame := ui.Column().Style(s.Grow(1), s.MinWidth(0))
	frame.Children(func() {
		in = ui.TextAreaBase(value).Placeholder(placeholder)
		in.Label(placeholder).Style(
			s.Height(h), s.Padding(8, 10), theme.FontSize(13), s.LineHeight(1.45),
		)
	})
	styleFieldFrame(frame)
	return in
}

func styleFieldFrame(frame ui.Element) {
	frame.Style(
		s.Radius(8), s.Cursor(s.CursorText),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Shadow: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.Background(pal.Composer),
				s.Shadow(s.BoxShadow{Spread: 1, Color: pal.Text.Alpha(0.12), Inset: true}),
				s.FocusWithin(s.Shadow(s.BoxShadow{Spread: 1, Color: pal.Text.Alpha(0.32), Inset: true})),
			)
		}),
	)
}

func Select(value *ui.Signal[string], options []string, onChange ...func(string)) ui.Element {
	return Choose(value, options, func(v string) string { return v }, onChange...)
}

func Choose(value *ui.Signal[string], values []string, label func(string) string, onChange ...func(string)) ui.Element {
	sel := ui.SelectBase(value)
	tr := sel.Trigger.Label(func() string { return label(value.Get()) }).Style(
		s.Grow(1), s.MinWidth(0), s.Height(controlH), s.Padding(0, 10, 0, 12), s.Gap(8), s.Radius(8), s.Align(s.Center),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				faceAttr(pal, pal.Control),
				s.TextColor(pal.Text),
				s.Hover(s.Background(pal.ControlHover)),
			)
		}),
	)
	tr.Children(func() {
		ui.Text(func() string { return label(value.Get()) }).Style(
			theme.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		ui.Icon(icon.Chevron).Style(s.Width(9), s.Height(9), s.Rotate(90), s.TextColor(theme.TextMuted), s.NoShrink(true))
	})
	if len(onChange) > 0 {
		tr.OnChange(func() {
			v := value.Peek()
			for _, fn := range onChange {
				if fn != nil {
					fn(v)
				}
			}
		})
	}
	sel.Popup(func(panel ui.Element) {
		panel.Style(
			s.Margin(4, 0, 0, 0), s.Padding(4), s.Radius(10), s.Background(theme.Popover),
			theme.Floating(),
		)
		for _, opt := range values {
			v := opt
			item := sel.Item(v).Style(
				s.Height(28), s.Padding(0, 10), s.Radius(6), s.Align(s.Center), s.TextColor(theme.Text),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if value.Get() == v {
						return s.Of(s.Background(pal.RowHover), s.Hover(s.Background(pal.RowSelected)))
					}
					return s.Hover(s.Background(pal.RowSelected))
				}),
			)
			item.Children(func() {
				ui.Text(label(v)).Style(theme.FontSize(13), s.SingleLine(true))
			})
		}
	})
	return tr
}

func StatusIcon(state string, unread bool, size float32) ui.Element {
	return StatusIconDynamic(func() string { return state }, func() bool { return unread }, size)
}

func StatusIconDynamic(state func() string, unread func() bool, size float32) ui.Element {
	curState, curUnread := "", false
	box := ui.Box().Label(func() string { return text.StateWord(state()) }).Style(
		s.Width(size), s.Height(size), s.NoShrink(true),
	)
	c := ui.Current()
	ui.Effect(func() {
		curState = state()
		curUnread = unread()
		_ = theme.Name()
		_ = c.Theme()
		box.Repaint()
	})
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		pal := theme.Peek(p.Theme())
		st, un := curState, curUnread
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := min(r.W, r.H)/2 - 1
		ring := func(w float32, col s.Color) {
			var path ui.Path
			path.Circle(cx, cy, rad)
			p.StrokePath(&path, w, col)
		}
		disc := func(col s.Color) {
			var path ui.Path
			path.Circle(cx, cy, rad+0.5)
			p.FillPath(&path, col)
		}
		switch st {
		case "queued":
			ring(1.5, pal.TextFaint)
		case "waiting", "pending":
			ring(1.5, pal.Attention)
			var dot ui.Path
			dot.Circle(cx, cy, rad*0.32)
			p.FillPath(&dot, pal.Attention)
		case "running":
			ring(1.7, pal.Text.Alpha(0.13))
			p.RepaintNext()
			deg := float32(p.Now().UnixMilli()%1000) / 1000 * 360
			p.Transform(ui.Rotation(deg).Around(cx, cy), func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, 0.3), 1.7, pal.Text)
			})
		case "failed":
			col := pal.Danger
			if !un {
				col = col.Alpha(0.75)
			}
			disc(col)
			p.Line(cx, cy-rad*0.45, cx, cy+rad*0.08, 1.7, pal.OnSolid)
			var dot ui.Path
			dot.Circle(cx, cy+rad*0.42, 1)
			p.FillPath(&dot, pal.OnSolid)
		case "cancelled":
			ring(1.5, pal.TextFaint)
			k := rad * 0.38
			p.Line(cx-k, cy-k, cx+k, cy+k, 1.5, pal.TextFaint)
			p.Line(cx+k, cy-k, cx-k, cy+k, 1.5, pal.TextFaint)
		default:
			if un {
				disc(pal.Done)
				check := (&ui.Path{}).MoveTo(cx-rad*0.42, cy+0.2).LineTo(cx-rad*0.08, cy+rad*0.36).LineTo(cx+rad*0.46, cy-rad*0.34)
				p.StrokePath(check, 1.6, pal.OnSolid)
				return
			}
			check := (&ui.Path{}).MoveTo(cx-rad*0.62, cy+0.4).LineTo(cx-rad*0.12, cy+rad*0.5).LineTo(cx+rad*0.66, cy-rad*0.46)
			p.StrokePath(check, 1.5, pal.TextFaint)
		}
	})
	return box
}

type Segment struct{ Value, Label string }

func Segmented(value *ui.Signal[string], segs []Segment, onChange ...func(string)) {
	ui.Row().Role(ui.RoleTabList).Style(
		s.Padding(3), s.Gap(2), s.Radius(9), s.Background(theme.Chip), s.NoShrink(true),
	).Children(func() {
		for _, seg := range segs {
			v, lbl := seg.Value, seg.Label
			b := ui.ButtonBase().Key(v).Label(lbl).Role(ui.RoleTab).Selected(func() bool { return value.Get() == v }).Style(
				s.Padding(4, 12), s.Radius(7),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if value.Get() == v {
						return s.Of(
							s.Background(pal.Card),
							s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: pal.RowShadow}),
							s.TextColor(pal.Text),
						)
					}
					return s.Of(
						s.TextColor(pal.TextMuted),
						s.Hover(s.TextColor(pal.Text)),
					)
				}),
			).Children(func() {
				ui.Text(lbl).Style(theme.FontSize(12.5), s.FontWeight(500), s.SingleLine(true))
			})
			b.OnClick(func() {
				if value.Peek() == v {
					return
				}
				value.Set(v)
				for _, fn := range onChange {
					if fn != nil {
						fn(v)
					}
				}
			})
		}
	})
}

func Kbd(keys string) {
	ui.Text(keys).Style(
		theme.FontSize(11), s.TextColor(theme.TextMuted), s.Padding(1, 5), s.Radius(4),
		s.Background(theme.Kbd), s.SingleLine(true), s.NoShrink(true),
	)
}

// Stepper picks a number from lo to hi with a minus and a plus button. While
// busy, both buttons are off.
func Stepper(value *ui.Signal[int], lo, hi int, busy func() bool, onChange func(int)) ui.Element {
	step := func(svg *ui.SVG, label string, by int) {
		off := func() bool {
			n := value.Get() + by
			return n < lo || n > hi || (busy != nil && busy())
		}
		ui.ButtonBase().Label(label).Tooltip(label).Disabled(off).Style(
			s.Width(28), s.Height(controlH), s.Align(s.Center), s.Justify(s.Center),
			s.Disabled(s.Opacity(0.35)),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.TextColor(pal.Text)))
			}),
		).Children(func() {
			ui.Icon(svg).Style(s.Width(13), s.Height(13))
		}).OnClick(func() {
			if ui.Untrack(off) {
				return
			}
			n := value.Peek() + by
			value.Set(n)
			if onChange != nil {
				onChange(n)
			}
		})
	}
	return ui.Row().Style(
		s.Height(controlH), s.Radius(8), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return faceAttr(pal, pal.Control)
		}),
	).Children(func() {
		step(icon.Minus, locales.StepLess(), -1)
		ui.Text(func() string { return strconv.Itoa(value.Get()) }).Style(
			s.MinWidth(26), theme.FontSize(13), s.FontWeight(500), s.TextAlign(s.Center), s.FontFeatures("tnum"), s.TextColor(theme.Text),
		)
		step(icon.Plus, locales.StepMore(), 1)
	})
}
