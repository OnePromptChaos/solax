package workflows

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	gNodeW    = 196
	gNodeH    = 60
	gGapX     = 60
	gGapY     = 14
	gPad      = 22
	gHeadH    = 26
	gLoopHead = 38
	gLoopPad  = 14
	gReturnH  = 40
)

type gCol struct {
	steps []tlStep
	phase int
	loop  int
	round int
	plan  bool
}

type gLoop struct {
	key    string
	head   tlBlock
	rounds []int
}

func graphCols(tl timeline) ([]gCol, []gLoop) {
	var cols []gCol
	var loops []gLoop
	for pi, ph := range tl.phases {
		if ph.planned {
			cols = append(cols, gCol{phase: pi, loop: -1, plan: true})
			continue
		}
		for _, b := range ph.blocks {
			li := -1
			if b.inLoop {
				if !b.cont || len(loops) == 0 {
					var rounds []int
					for _, s := range b.all().steps {
						if !slices.Contains(rounds, s.round) {
							rounds = append(rounds, s.round)
						}
					}
					slices.Sort(rounds)
					loops = append(loops, gLoop{key: fmt.Sprintf("%d:%s", pi, b.loop), head: b, rounds: rounds})
				}
				li = len(loops) - 1
			}
			for _, stg := range stages(b.steps) {
				cols = append(cols, gCol{steps: stg, phase: pi, loop: li, round: stg[0].round})
			}
		}
	}
	return cols, loops
}

type gPlaced struct {
	gCol
	x float32
}

type gFrame struct {
	loop        int
	left, right float32
}

func (p *Page) graphView(c *ui.Context, pal *theme.Palette, tl timeline) {
	cols, loops := graphCols(tl)
	shown := func(l gLoop) int {
		if n, ok := p.rounds[l.key]; ok && slices.Contains(l.rounds, n) {
			return n
		}
		return l.rounds[len(l.rounds)-1]
	}

	var placed []gPlaced
	var frames []gFrame
	x, rows, prev := float32(gPad), 1, -1
	for _, col := range cols {
		if col.loop >= 0 && col.round != shown(loops[col.loop]) {
			continue
		}
		if col.loop != prev {
			if prev >= 0 {
				x += gLoopPad
			}
			if col.loop >= 0 {
				frames = append(frames, gFrame{loop: col.loop, left: x})
				x += gLoopPad
			}
		}
		placed = append(placed, gPlaced{gCol: col, x: x})
		if col.loop >= 0 {
			frames[len(frames)-1].right = x + gNodeW + gLoopPad
		}
		x += gNodeW + gGapX
		rows, prev = max(rows, len(col.steps)), col.loop
	}
	if prev >= 0 {
		x += gLoopPad
	}
	width := x - gGapX + gPad
	top := float32(gPad + gHeadH)
	if len(frames) > 0 {
		top += gLoopHead
	}
	nodesH := float32(rows)*(gNodeH+gGapY) - gGapY
	height := top + nodesH + gPad
	if len(frames) > 0 {
		height += gLoopPad + gReturnH
	}
	nodeY := func(col gPlaced, k int) float32 {
		n := max(len(col.steps), 1)
		h := float32(n)*(gNodeH+gGapY) - gGapY
		return top + (nodesH-h)/2 + float32(k)*(gNodeH+gGapY)
	}

	focus, key := -1, ""
	for i, col := range placed {
		for _, s := range col.steps {
			if focus < 0 && (s.waiting() || s.state == "failed") {
				focus, key = i, s.Key
			}
		}
	}
	sc := ui.ScrollHorizontal(c.Key("graph")).TrackScroll(&p.scroll)
	if key != "" && key != p.focus {
		if view := sc.LayoutBounds().W; view > 0 {
			x := graphScrollX(placed, frames, focus, view)
			if p.focus == "" {
				p.scroll.X = x
			} else {
				p.scroll.ScrollTo(x, 0, ui.Smooth)
			}
			p.focus = key
		}
	}
	sc.Children(func() {
		ui.Box(c).Size(width, height).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
			paintGraph(pt, pal, r, placed, frames, loops, nodeY, top+nodesH)
		}).Children(func() {
			last := -1
			for i, col := range placed {
				if col.phase != last {
					last = col.phase
					phaseLabel(c, pal, tl, i, tl.phases[col.phase], col.x)
				}
			}
			for _, f := range frames {
				l := loops[f.loop]
				p.loopHead(c, pal, l, shown(l), f.left, top-gLoopHead)
				label, m := loopChip(l.head)
				ui.Row(c.Key("loop-chip-" + l.key)).Absolute().Left(f.left).Width(f.right - f.left).
					Top(top + nodesH + gLoopPad + gReturnH - 20).Justify(ui.Center).Children(func() {
					ui.Text(c, "↻ "+label).FontSize(11.5).FontWeight(600).TextColor(markColor(pal, l.head)).SingleLine().
						Padding(2, 9).Radius(10).Background(pal.Card).Border(1, m.Color(pal).Alpha(0.4))
				})
			}
			for _, col := range placed {
				if col.plan {
					ghostNode(c, pal, tl, tl.phases[col.phase], col.x, nodeY(col, 0))
					continue
				}
				for k, s := range col.steps {
					p.graphNode(c, pal, tl, s, col.x, nodeY(col, k))
				}
			}
		})
	})
}

func graphScrollX(placed []gPlaced, frames []gFrame, focus int, view float32) float32 {
	if focus < 0 || focus >= len(placed) {
		return 0
	}
	edge := func(i int) float32 {
		if i == 0 {
			return 0
		}
		left := placed[i].x
		for _, f := range frames {
			if f.left+gLoopPad == left {
				left = f.left
			}
		}
		return left - gPad
	}
	anchor := focus
	for anchor > 0 && placed[focus].loop >= 0 && placed[anchor-1].loop == placed[focus].loop {
		anchor--
	}
	ends := []float32{placed[focus].x + gNodeW + gPad}
	if focus+1 < len(placed) {
		ends = []float32{placed[focus+1].x + gNodeW + gPad, ends[0]}
	}
	for _, last := range []int{anchor, focus} {
		for _, end := range ends {
			for i := 0; i <= last; i++ {
				if end-edge(i) <= view {
					return edge(i)
				}
			}
		}
	}
	return edge(focus)
}

func paintGraph(p *ui.Painter, pal *theme.Palette, r ui.Rect, placed []gPlaced, frames []gFrame, loops []gLoop,
	nodeY func(gPlaced, int) float32, bottom float32) {
	vis := p.Visible()
	for y := r.Y + 9; y < r.Y+r.H; y += 18 {
		if y < vis.Y || y > vis.Y+vis.H {
			continue
		}
		for x := r.X + 9; x < r.X+r.W; x += 18 {
			if x >= vis.X && x <= vis.X+vis.W {
				p.Fill(ui.Rect{X: x, Y: y, W: 1.4, H: 1.4}, pal.Text.Alpha(0.07), 0.7)
			}
		}
	}

	last := -1
	for i, col := range placed {
		if col.phase == last {
			continue
		}
		last = col.phase
		x := r.X + col.x
		if i > 0 {
			sep := (&ui.Path{}).MoveTo(x-gGapX/2, r.Y+gPad).LineTo(x-gGapX/2, r.Y+r.H-gPad)
			p.StrokePath(sep.Dash(0, 3, 5), 1, pal.Divider)
		}
	}

	for _, f := range frames {
		col := markColor(pal, loops[f.loop].head)
		fr := ui.Rect{X: r.X + f.left, Y: r.Y + gPad + gHeadH, W: f.right - f.left, H: bottom - (gPad + gHeadH) + gLoopPad}
		p.Fill(fr, col.Alpha(0.035), 14)
		p.Stroke(fr, col.Alpha(0.35), 14, 1)
		xr, xl, yb := fr.X+fr.W-40, fr.X+40, fr.Y+fr.H
		back := (&ui.Path{}).MoveTo(xr, yb).CubeTo(xr, yb+gReturnH-6, xl, yb+gReturnH-6, xl, yb+3)
		if waits(loops[f.loop].head.all().loopState()) {
			p.AnimationFrameRate(runFPS)
			off := -float32(p.Now().UnixMilli()%900) / 900 * 12
			p.StrokePath(back.Dash(off, 6, 6), 1.6, col)
		} else {
			p.StrokePath(back, 1.4, col.Alpha(0.6))
		}
		head := (&ui.Path{}).MoveTo(xl-5, yb+10).LineTo(xl, yb+3).LineTo(xl+5, yb+10)
		p.StrokePath(head, 1.6, col)
	}

	for i := 1; i < len(placed); i++ {
		a, b := placed[i-1], placed[i]
		for ka := range max(len(a.steps), 1) {
			for kb := range max(len(b.steps), 1) {
				st := "planned"
				if !b.plan {
					st = b.steps[kb].state
				}
				if !a.plan && len(a.steps) > 0 && waits(a.steps[ka].state) && !waits(st) {
					st = "planned"
				}
				x1, y1 := r.X+a.x+gNodeW, r.Y+nodeY(a, ka)+gNodeH/2
				x2, y2 := r.X+b.x, r.Y+nodeY(b, kb)+gNodeH/2
				graphEdge(p, pal, st, x1, y1, x2, y2)
			}
		}
	}

	for _, col := range placed {
		for k, s := range col.steps {
			if s.waiting() {
				halo(p, r.X+col.x+gNodeW-2, r.Y+nodeY(col, k)+2, 8, stateColor(pal, s.state))
			}
		}
	}
}

func graphEdge(p *ui.Painter, pal *theme.Palette, state string, x1, y1, x2, y2 float32) {
	dx := (x2 - x1) / 2
	edge := func() *ui.Path { return (&ui.Path{}).MoveTo(x1, y1).CubeTo(x1+dx, y1, x2-dx, y2, x2, y2) }
	switch state {
	case "live", "ask":
		col := stateColor(pal, state)
		p.StrokePath(edge(), 6, col.Alpha(0.14))
		p.AnimationFrameRate(runFPS)
		off := -float32(p.Now().UnixMilli()%900) / 900 * 12
		p.StrokePath(edge().Dash(off, 6, 6), 2, col)
	case "failed":
		p.StrokePath(edge(), 1.6, pal.Danger.Alpha(0.75))
	case "planned", "skipped", "stopped":
		p.StrokePath(edge().Dash(0, 4, 5), 1.4, pal.TextFaint.Alpha(0.6))
	default:
		p.StrokePath(edge(), 1.5, pal.Text.Alpha(0.24))
	}
	var in ui.Path
	in.Circle(x2, y2, 2.5)
	p.FillPath(&in, pal.Text.Alpha(0.3))
}

func (p *Page) graphNode(c *ui.Context, pal *theme.Palette, tl timeline, s tlStep, x, y float32) ui.Element {
	label, agent := p.stepText(s.WorkflowStep)
	if s.Kind == "ask" && s.state != "done" {
		label = locales.WorkflowWaitsForAnswer()
	}
	col := stateColor(pal, s.state)
	hot := waits(s.state) || s.state == "failed"
	b := ui.ButtonBase(c.Key(s.Key)).Absolute().Left(x).Top(y).Size(gNodeW, gNodeH).Radius(12).Label(label).
		Padding(0, 12, 0, 10).Gap(10).AlignItems(ui.Center).Background(pal.Card).Border(1, pal.Divider).
		Shadow(0, 4, 14, -6, pal.RowShadow)
	switch {
	case hot:
		b.Border(1, col.Alpha(0.6)).Shadow(0, 0, 22, -2, col.Alpha(0.4))
	case b.Hovered():
		b.Border(1, pal.Text.Alpha(0.25))
	}
	b.Children(func() {
		tile, ink := pal.Chip, pal.TextMuted
		if hot {
			tile, ink = col.Alpha(0.16), col
		}
		ui.Box(c).Size(30, 30).Radius(8).Center().Background(tile).Shrink(0).Children(func() {
			ui.Icon(c, kindIcon(s.Kind)).Size(14, 14).TextColor(ink)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			title := label
			if s.round > 0 {
				title = fmt.Sprintf("R%d · %s", s.round, label)
			}
			ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(pal.Text).SingleLine().Ellipsis("…")
			act := ""
			if s.state == "live" {
				act = p.activity(s.Target)
			}
			ui.Box(c).Height(15).Draw(func(pt *ui.Painter, r ui.Rect) {
				if s.waiting() {
					pt.AnimationFrameRate(2)
				}
				spans := []ui.Span{}
				if agent != "" {
					spans = append(spans, ui.Span{Text: agent + " · ", Size: 11.5, Color: pal.TextFaint})
				}
				tcol := pal.TextFaint
				if hot {
					tcol = col
				}
				spans = append(spans, ui.Span{Text: span(tl.to(s, pt.Now()) - s.from), Size: 11.5, Color: tcol})
				if act != "" {
					spans = append(spans, ui.Span{Text: " · " + act, Font: "monospace", Size: 11, Color: pal.TextMuted})
				}
				pt.Clip(r, 0, func() { pt.RichText(r.X, r.Y, 0, spans...) })
			})
		})
		ui.Box(c).Absolute().Top(-7).Left(gNodeW-11).Size(18, 18).Radius(9).Center().Background(pal.Card).Children(func() {
			widget.StatusIcon(c, iconState(s.state), false, 15)
		})
	})
	if (s.Kind == "task" || s.Kind == "reply") && s.Target != "" && b.Clicked() {
		c.Router().Push(route.Task(s.Target))
	}
	return b
}

func ghostNode(c *ui.Context, pal *theme.Palette, tl timeline, ph tlPhase, x, y float32) {
	ui.Row(c.Key("ghost-"+ph.title)).Absolute().Left(x).Top(y).Size(gNodeW, gNodeH).Padding(0, 12).Gap(10).AlignItems(ui.Center).
		Draw(func(pt *ui.Painter, r ui.Rect) { pt.StrokeDashed(r, pal.TextFaint.Alpha(0.6), 12, 1.2) }).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, ph.title).FontSize(12.5).FontWeight(600).TextColor(pal.TextFaint).SingleLine().Ellipsis("…")
			detail := ph.detail
			if detail == "" {
				detail = phaseMeta(tl, ph, phaseState(tl, ph), false)
			}
			ui.Text(c, detail).FontSize(11.5).TextColor(pal.TextFaint).SingleLine().Ellipsis("…")
		})
	})
}

func (p *Page) loopHead(c *ui.Context, pal *theme.Palette, l gLoop, shown int, x, y float32) {
	col := markColor(pal, l.head)
	ui.Row(c.Key("loop-" + l.key)).Absolute().Left(x + 12).Top(y + gHeadH/2 + 4).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon.Reload).Size(12, 12).TextColor(col).Shrink(0)
		ui.Text(c, loopName(l.head)).FontSize(12.5).FontWeight(600).TextColor(pal.Text).SingleLine()
		if len(l.rounds) < 2 {
			return
		}
		ui.Row(c).Gap(2).Padding(2).Radius(7).Background(pal.Chip).Children(func() {
			for _, n := range l.rounds {
				on := n == shown
				b := ui.ButtonBase(c.Key(n)).Padding(1, 7).Radius(5).Label(locales.WorkflowRoundN(n))
				ink := pal.TextMuted
				if on {
					b.Background(pal.Card)
					ink = col
				}
				b.Children(func() { ui.Textf(c, "R%d", n).FontSize(11).FontWeight(600).TextColor(ink).FontFeatures("tnum") })
				if b.Clicked() {
					if p.rounds == nil {
						p.rounds = map[string]int{}
					}
					p.rounds[l.key] = n
				}
			}
		})
	})
}

func phaseLabel(c *ui.Context, pal *theme.Palette, tl timeline, i int, ph tlPhase, x float32) {
	if ph.title == "" {
		return
	}
	st := phaseState(tl, ph)
	ink := pal.TextMuted
	if notRun(st) {
		ink = pal.TextFaint
	}
	meta := phaseMeta(tl, ph, st, false)
	ui.Row(c.Key(fmt.Sprintf("phase-%d", i))).Absolute().Left(x).Top(gPad - 2).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, ph.title).FontSize(12).FontWeight(600).TextColor(ink).SingleLine()
		ui.Text(c, meta).FontSize(11.5).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine()
	})
}
