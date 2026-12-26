package widget

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

type PickerNavSpec[T any] struct {
	Items      func() []T
	Index      *ui.Signal[int]
	Reveal     *ui.Signal[uint64]
	VimJK      bool
	OnEnter    func(T)
	OnShiftEnt func(T)
}

func BindPickerNav[T any](spec PickerNavSpec[T]) (chooseCurrent func(), resetIndex func()) {
	choose := func(fn func(T)) {
		if fn == nil {
			return
		}
		list := spec.Items()
		if len(list) == 0 {
			return
		}
		idx := min(max(spec.Index.Peek(), 0), len(list)-1)
		fn(list[idx])
	}
	move := func(delta int) {
		list := spec.Items()
		if len(list) == 0 {
			return
		}
		idx := min(max(spec.Index.Peek()+delta, 0), len(list)-1)
		spec.Index.Set(idx)
		spec.Reveal.Update(func(n uint64) uint64 { return n + 1 })
	}
	ui.Shortcut(0, ui.KeyDown, func() { move(1) })
	ui.Shortcut(ui.Ctrl, ui.KeyN, func() { move(1) })
	ui.Shortcut(0, ui.KeyUp, func() { move(-1) })
	ui.Shortcut(ui.Ctrl, ui.KeyP, func() { move(-1) })
	if spec.VimJK {
		ui.Shortcut(0, ui.KeyJ, func() { move(1) })
		ui.Shortcut(0, ui.KeyK, func() { move(-1) })
	}
	ui.Shortcut(0, ui.KeyEnter, func() { choose(spec.OnEnter) })
	if spec.OnShiftEnt != nil {
		ui.Shortcut(ui.Shift, ui.KeyEnter, func() { choose(spec.OnShiftEnt) })
	}
	return func() { choose(spec.OnEnter) }, func() {
		spec.Index.Set(0)
		spec.Reveal.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func PickerRow(key any, label string, idx int, active *ui.Signal[int], reveal *ui.Signal[uint64], onClick func(), attrs []s.Attr, children func()) {
	rowAttrs := make([]s.Attr, 0, len(attrs)+1)
	rowAttrs = append(rowAttrs, attrs...)
	rowAttrs = append(rowAttrs, s.Dynamic(func() s.Attr {
		pal := theme.For()
		if active.Get() == idx {
			return s.Background(pal.RowSelected)
		}
		return s.Hover(s.Background(pal.RowHover))
	}))
	row := ui.Row().Key(key).Label(label).Style(rowAttrs...)
	ui.Effect(func() {
		_ = reveal.Get()
		if active.Get() == idx {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	if onClick != nil {
		row.OnClick(onClick)
	}
	row.Children(children)
}

func PickerFooter(hints [][2]string) {
	ui.Row().Style(
		s.Height(34), s.NoShrink(true), s.Padding(0, 14), s.Gap(14), s.Align(s.Center),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Divider),
	).Children(func() {
		for _, k := range hints {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				Kbd(k[0])
				ui.Text(k[1]).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true))
			})
		}
	})
}
