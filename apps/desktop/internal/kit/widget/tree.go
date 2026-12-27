package widget

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

func snapPixel(v float32) float32 {
	return float32(math.Floor(float64(v))) + 0.5
}

func TreeTrunk(key string, draw bool, width, trunkX float32, color func(*theme.Palette) s.Color) {
	box := ui.Box().PassThrough(true).Style(s.Width(width), s.NoShrink(true))
	if key != "" {
		box.Key(key)
	}
	if !draw {
		return
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := color(theme.Peek(p.Theme()))
		x := snapPixel(r.X + trunkX)
		p.Line(x, r.Y, x, r.Y+r.H, 1, col)
	})
}

func TreeBranch(key string, isLast bool, width, trunkX float32, color func(*theme.Palette) s.Color) {
	box := ui.Box().PassThrough(true).Style(s.Width(width), s.NoShrink(true))
	if key != "" {
		box.Key(key)
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := color(theme.Peek(p.Theme()))
		x := snapPixel(r.X + trunkX)
		cy := snapPixel(r.Y + r.H/2)
		if isLast {
			p.Line(x, r.Y, x, cy+0.5, 1, col)
		} else {
			p.Line(x, r.Y, x, r.Y+r.H, 1, col)
		}
		p.Line(x+0.5, cy, r.X+r.W-2, cy, 1, col)
	})
}
