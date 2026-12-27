package workflows

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

func paintDotGrid(pt *ui.Painter, pal *theme.Palette, r ui.Rect, pitch int, crosshairs bool) {
	vis := pt.Visible()
	half := float32(pitch) / 2
	dotAlpha := float32(0.07)
	if crosshairs {
		dotAlpha = 0.065
	}
	for gy := 0; float32(gy*pitch)+half < r.H; gy++ {
		y := r.Y + float32(gy*pitch) + half
		if y < vis.Y-4 || y > vis.Y+vis.H+4 {
			continue
		}
		for gx := 0; float32(gx*pitch)+half < r.W; gx++ {
			x := r.X + float32(gx*pitch) + half
			if x < vis.X-4 || x > vis.X+vis.W+4 {
				continue
			}
			if crosshairs && gx%5 == 0 && gy%5 == 0 {
				c := pal.Text.Alpha(0.085)
				pt.Line(x-2.5, y, x+2.5, y, 1, c)
				pt.Line(x, y-2.5, x, y+2.5, 1, c)
			} else {
				pt.Fill(ui.Rect{X: x - 0.7, Y: y - 0.7, W: 1.4, H: 1.4}, pal.Text.Alpha(dotAlpha), 0.7)
			}
		}
	}
}

func paintPhaseSep(pt *ui.Painter, pal *theme.Palette, x, y1, y2 float32) {
	sep := (&ui.Path{}).MoveTo(x, y1).LineTo(x, y2)
	pt.StrokePath(sep.Dash(0, 3, 5), 1, pal.Divider)
}

func paintLoopFrame(pt *ui.Painter, fr ui.Rect, xl, xr, drop float32, col s.Color, animated, dashedStatic bool) {
	pt.Fill(fr, col.Alpha(0.035), 14)
	pt.Border(fr, col.Alpha(0.34), 1, 14)
	yb := fr.Y + fr.H
	back := (&ui.Path{}).MoveTo(xr, yb).CubeTo(xr, yb+drop, xl, yb+drop, xl, yb+3)
	if animated && !pt.ReduceMotion() {
		pt.StrokePath(back, 1.4, col.Alpha(0.28))
		pt.AnimationFrameRate(runFPS)
		off := -float32(pt.Now().UnixMilli()%1000) / 1000 * 12
		pt.StrokePath(back.Dash(off, 6, 6), 1.7, col.Alpha(0.9))
	} else if dashedStatic {
		pt.StrokePath(back, 1.4, col.Alpha(0.28))
		pt.StrokePath(back.Dash(0, 6, 6), 1.5, col.Alpha(0.65))
	} else {
		pt.StrokePath(back, 1.4, col.Alpha(0.6))
	}
	head := (&ui.Path{}).MoveTo(xl-4.5, yb+9.5).LineTo(xl, yb+3).LineTo(xl+4.5, yb+9.5)
	pt.StrokePath(head, 1.6, col)
}

func cubicEdge(x1, y1, x2, y2, minDX float32) *ui.Path {
	dx := max((x2-x1)*0.5, minDX)
	return (&ui.Path{}).MoveTo(x1, y1).CubeTo(x1+dx, y1, x2-dx, y2, x2, y2)
}

func plannedGhostNode(key, title, detail string, x, y, w, h, padX float32) {
	ui.Row().Key(key).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(w), s.Height(h),
		s.Padding(0, padX), s.Gap(10), s.Align(s.Center),
	).Draw(func(pt *ui.Painter, r ui.Rect) {
		pt.StrokeDashed(r, theme.Peek(pt.Theme()).TextFaint.Alpha(0.58), 12, 1.2)
	}).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(title).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(detail).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
}
