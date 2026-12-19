package workflows

import (
	"fmt"
	"maps"
	"slices"

	s "github.com/egoist/mygo/style"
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
					for _, step := range b.all().steps {
						if !slices.Contains(rounds, step.round) {
							rounds = append(rounds, step.round)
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

func (p *Page) graphView(tl timeline, rt *ui.Router, scroll *ui.ScrollState, lastFocus *string) {
	cols, loops := graphCols(tl)
	rounds := p.rounds.Get()
	shown := func(l gLoop) int {
		if n, ok := rounds[l.key]; ok && slices.Contains(l.rounds, n) {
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
		for _, step := range col.steps {
			if focus < 0 && (step.waiting() || step.state == "failed") {
				focus, key = i, step.Key
			}
		}
	}

	sc := ui.ScrollView().Key("graph").TrackScroll(scroll).Style(
		s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
	)
	if key != "" && key != *lastFocus {
		scSize := sc.Size()
		ui.Watch(scSize.Get, func(sz, _ ui.Size) {
			if sz.Width <= 0 || key == *lastFocus {
				return
			}
			tx := graphScrollX(placed, frames, focus, sz.Width)
			if *lastFocus == "" {
				scroll.ScrollTo(tx, 0)
			} else {
				scroll.ScrollTo(tx, 0, ui.Smooth)
			}
			*lastFocus = key
		})
	}
	sc.Children(func() {
		ui.Box().Style(s.Width(width), s.Height(height), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
			paintGraph(pt, theme.Peek(pt.Theme()), r, placed, frames, loops, nodeY, top+nodesH)
		}).Children(func() {
			last := -1
			for i, col := range placed {
				if col.phase != last {
					last = col.phase
					phaseLabel(tl, i, tl.phases[col.phase], col.x)
				}
			}
			for _, f := range frames {
				l := loops[f.loop]
				p.loopHead(l, shown(l), f.left, top-gLoopHead)
				label, m := loopChip(l.head)
				head := l.head
				ui.Row().Key("loop-chip-"+l.key).Style(
					s.Position(s.Absolute), s.Left(f.left), s.Width(f.right-f.left),
					s.Top(top+nodesH+gLoopPad+gReturnH-20), s.Justify(s.Center),
				).Children(func() {
					ui.Text("↻ "+label).Style(
						theme.FontSize(11.5), s.FontWeight(600),
						s.TextColor(func() s.Color { return markColor(theme.For(), head) }),
						s.SingleLine(true), s.Padding(2, 9), s.Radius(10),
						s.Background(theme.Card), s.BorderWidth(1),
						s.BorderColor(func() s.Color { return m.Color(theme.For()).Alpha(0.4) }),
					)
				})
			}
			for _, col := range placed {
				if col.plan {
					ghostNode(tl, tl.phases[col.phase], col.x, nodeY(col, 0))
					continue
				}
				for k, step := range col.steps {
					p.graphNode(tl, step, col.x, nodeY(col, k), rt)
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
		p.Border(fr, col.Alpha(0.35), 1, 14)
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
		for k, step := range col.steps {
			if step.waiting() {
				halo(p, r.X+col.x+gNodeW-2, r.Y+nodeY(col, k)+2, 8, stateColor(pal, step.state))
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

func (p *Page) graphNode(tl timeline, step tlStep, x, y float32, rt *ui.Router) ui.Element {
	label, agent := p.stepText(step.WorkflowStep)
	if step.Kind == "ask" && step.state != "done" {
		label = locales.WorkflowWaitsForAnswer()
	}
	stCopy := step.state
	hot := waits(step.state) || step.state == "failed"
	b := ui.ButtonBase().Key(step.Key).Label(label).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(gNodeW), s.Height(gNodeH),
		s.Radius(12), s.Padding(0, 12, 0, 10), s.Gap(10), s.Align(s.Center),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if hot {
				col := stateColor(pal, stCopy)
				return s.Of(
					s.Background(pal.Card),
					s.BorderColor(col.Alpha(0.6)),
					s.Shadow(s.BoxShadow{Blur: 22, Spread: -2, Color: col.Alpha(0.4)}),
				)
			}
			return s.Of(
				s.Background(pal.Card),
				s.BorderColor(pal.Divider),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Spread: -6, Color: pal.RowShadow}),
				s.Hover(s.BorderColor(pal.Text.Alpha(0.25))),
			)
		}),
	)
	b.Children(func() {
		ui.Box().Style(
			s.Width(30), s.Height(30), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if hot {
					col := stateColor(pal, stCopy)
					return s.Of(s.Background(col.Alpha(0.16)), s.TextColor(col))
				}
				return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
			}),
		).Children(func() {
			ui.Icon(kindIcon(step.Kind)).Style(s.Width(14), s.Height(14))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			title := label
			if step.round > 0 {
				title = fmt.Sprintf("R%d · %s", step.round, label)
			}
			ui.Text(title).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"))
			act := ""
			if step.state == "live" {
				act = p.activity(step.Target)
			}
			ui.Box().Style(theme.TextHeight(15)).Draw(func(pt *ui.Painter, r ui.Rect) {
				pal := theme.Peek(pt.Theme())
				if step.waiting() {
					pt.AnimationFrameRate(2)
				}
				var spans []ui.Span
				if agent != "" {
					spans = append(spans, ui.Span{Text: agent + " · ", Style: s.Of(theme.PaintFontSize(11.5), s.TextColor(pal.TextFaint))})
				}
				tcol := pal.TextFaint
				if hot {
					tcol = stateColor(pal, stCopy)
				}
				spans = append(spans, ui.Span{Text: span(tl.to(step, pt.Now()) - step.from), Style: s.Of(theme.PaintFontSize(11.5), s.TextColor(tcol))})
				if act != "" {
					spans = append(spans, ui.Span{Text: " · " + act, Style: s.Of(s.Font("monospace"), theme.PaintFontSize(11), s.TextColor(pal.TextMuted))})
				}
				pt.Clip(r, 0, func() { pt.RichText(r.X, r.Y, 0, spans...) })
			})
		})
		ui.Box().Style(
			s.Position(s.Absolute), s.Top(-7), s.Left(gNodeW-11),
			s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Card),
		).Children(func() {
			widget.StatusIcon(iconState(step.state), false, 15)
		})
	})
	if (step.Kind == "task" || step.Kind == "reply") && step.Target != "" {
		target := step.Target
		b.OnClick(func() {
			if rt != nil {
				rt.Push(route.Task(target))
			}
		})
	}
	return b
}

func ghostNode(tl timeline, ph tlPhase, x, y float32) {
	ui.Row().Key("ghost-"+ph.title).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(gNodeW), s.Height(gNodeH),
		s.Padding(0, 12), s.Gap(10), s.Align(s.Center),
	).Draw(func(pt *ui.Painter, r ui.Rect) {
		pt.StrokeDashed(r, theme.Peek(pt.Theme()).TextFaint.Alpha(0.6), 12, 1.2)
	}).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(ph.title).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
			detail := ph.detail
			if detail == "" {
				detail = phaseMeta(tl, ph, phaseState(tl, ph), false)
			}
			ui.Text(detail).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
}

func (p *Page) loopHead(l gLoop, shown int, x, y float32) {
	head := l.head
	ui.Row().Key("loop-"+l.key).Style(
		s.Position(s.Absolute), s.Left(x+12), s.Top(y+gHeadH/2+4), s.Gap(6), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icon.Reload).Style(
			s.Width(12), s.Height(12), s.NoShrink(true),
			s.TextColor(func() s.Color { return markColor(theme.For(), head) }),
		)
		ui.Text(loopName(head)).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
		if len(l.rounds) < 2 {
			return
		}
		ui.Row().Style(s.Gap(2), s.Padding(2), s.Radius(7), s.Background(theme.Chip)).Children(func() {
			for _, num := range l.rounds {
				n := num
				on := n == shown
				attrs := []s.Attr{s.Padding(1, 7), s.Radius(5)}
				ink := theme.TextMuted
				if on {
					attrs = append(attrs, s.Background(theme.Card))
					ink = func() s.Color { return markColor(theme.For(), head) }
				}
				key := l.key
				ui.ButtonBase().Key(n).Label(locales.WorkflowRoundN(n)).Style(attrs...).Children(func() {
					ui.Textf("R%d", n).Style(theme.FontSize(11), s.FontWeight(600), s.TextColor(ink), s.FontFeatures("tnum"))
				}).OnClick(func() {
					p.rounds.Update(func(m map[string]int) map[string]int {
						next := maps.Clone(m)
						if next == nil {
							next = map[string]int{}
						}
						next[key] = n
						return next
					})
				})
			}
		})
	})
}

func phaseLabel(tl timeline, i int, ph tlPhase, x float32) {
	if ph.title == "" {
		return
	}
	st := phaseState(tl, ph)
	ink := theme.TextMuted
	if notRun(st) {
		ink = theme.TextFaint
	}
	meta := phaseMeta(tl, ph, st, false)
	ui.Row().Key(fmt.Sprintf("phase-%d", i)).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(gPad-2), s.Gap(8), s.Align(s.Center),
	).Children(func() {
		ui.Text(ph.title).Style(theme.FontSize(12), s.FontWeight(600), s.TextColor(ink), s.SingleLine(true))
		ui.Text(meta).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true))
	})
}
