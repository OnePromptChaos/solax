package workflows

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	railGut  = 40
	stationW = 112
)

type railItem struct {
	kind   railKind
	phase  tlPhase
	steps  []tlStep
	loop   tlBlock
	folded bool
	state  string
	in     string
	out    string
}

type railKind int

const (
	railPhase railKind = iota
	railStep
	railStage
	railLoop
)

func railItems(tl timeline, unfold func(string) bool) []railItem {
	var items []railItem
	for _, ph := range tl.phases {
		st := phaseState(tl, ph)
		folded := len(tl.phases) > 1 && st == "done" && (unfold == nil || !unfold(ph.title))
		if ph.title != "" {
			items = append(items, railItem{kind: railPhase, phase: ph, folded: folded, state: st})
		}
		if folded {
			continue
		}
		for _, b := range ph.blocks {
			if b.inLoop && !b.cont {
				items = append(items, railItem{kind: railLoop, loop: b, state: b.all().loopState()})
			}
			for _, stg := range stages(b.steps) {
				it := railItem{kind: railStep, steps: stg, state: stg[0].state}
				if len(stg) > 1 {
					it.kind, it.state = railStage, stageState(stg)
				}
				items = append(items, it)
			}
		}
	}
	for i := range items {
		it := &items[i]
		switch {
		case notRun(it.state):
			it.in = "future"
		case waits(it.state) && (it.kind == railStep || it.kind == railStage):
			it.in = it.state
		default:
			it.in = "done"
		}
		if i > 0 {
			prev := &items[i-1]
			prev.out = it.in
			if waits(it.in) {
				prev.out = "done"
			}
			if waits(prev.state) && it.in == "done" && (prev.kind == railStep || prev.kind == railStage) {
				prev.out = "future"
			}
		}
	}
	return items
}

func stageState(stage []tlStep) string {
	st := "done"
	for _, step := range stage {
		switch {
		case step.state == "failed":
			return "failed"
		case step.state == "ask":
			st = "ask"
		case step.state == "live" && st != "ask":
			st = "live"
		}
	}
	return st
}

func (p *Page) railView(tl timeline, rt *ui.Router) {
	ui.Column().Style(s.Padding(8, 14, 12, 6)).Children(func() {
		for i, it := range railItems(tl, p.unfold.Has) {
			p.railRow(tl, i, it, rt)
		}
	})
}

func phaseStrip(tl timeline) {
	states := make([]string, len(tl.phases))
	for i, ph := range tl.phases {
		states[i] = phaseState(tl, ph)
	}
	n := len(tl.phases)
	ui.Row().Key("strip").Style(s.Padding(16, 8, 14, 8), s.Justify(s.SpaceBetween)).Draw(func(p *ui.Painter, r ui.Rect) {
		pal := theme.Peek(p.Theme())
		step := (r.W - 16 - stationW) / float32(n-1)
		y := r.Y + 16 + 11
		for i := 1; i < n; i++ {
			x0 := r.X + 8 + stationW/2 + float32(i-1)*step + 15
			x1 := r.X + 8 + stationW/2 + float32(i)*step - 15
			railLine(p, pal, lineState(states[i]), x0, y, x1, y, true)
		}
	}).Children(func() {
		for i, ph := range tl.phases {
			st := states[i]
			meta := phaseMeta(tl, ph, st, true)
			ink := theme.Text
			if notRun(st) {
				ink = theme.TextFaint
			}
			metaInk := theme.TextFaint
			if waits(st) || st == "failed" {
				stCopy := st
				metaInk = func() s.Color { return stateColor(theme.For(), stCopy) }
			}
			ui.Column().Key(fmt.Sprintf("station-%d", i)).Style(s.Width(stationW), s.NoShrink(true), s.Align(s.Center), s.Gap(5)).Children(func() {
				stCopy := st
				ui.Box().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center)).Draw(func(p *ui.Painter, r ui.Rect) {
					pal := theme.Peek(p.Theme())
					if waits(stCopy) {
						halo(p, r.X+11, r.Y+11, 9, stateColor(pal, stCopy))
					}
					var bg ui.Path
					bg.Circle(r.X+11, r.Y+11, 11)
					p.FillPath(&bg, pal.Card)
				}).Children(func() {
					if notRun(stCopy) {
						ui.Box().Style(s.Width(18), s.Height(18)).Draw(func(p *ui.Painter, r ui.Rect) {
							pal := theme.Peek(p.Theme())
							var ring ui.Path
							ring.Circle(r.X+9, r.Y+9, 8)
							p.StrokePath(ring.Dash(0, 3, 3), 1.3, pal.TextFaint)
						})
						return
					}
					widget.StatusIcon(iconState(stCopy), stCopy == "done", 20)
				})
				ui.Text(ph.title).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(stationW))
				ui.Text(meta).Style(theme.FontSize(11.5), s.TextColor(metaInk), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(stationW))
			})
		}
	})
}

func phaseTime(tl timeline, ph tlPhase) time.Duration {
	if len(ph.steps) == 0 {
		return 0
	}
	from, to := ph.steps[0].from, ph.steps[0].from
	for _, step := range ph.steps {
		from, to = min(from, step.from), max(to, tl.to(step, time.Now()))
	}
	return to - from
}

func railLine(p *ui.Painter, pal *theme.Palette, state string, x0, y0, x1, y1 float32, withComet bool) {
	if x0 == x1 && y1 <= y0 || x0 != x1 && x1 <= x0 {
		return
	}
	switch state {
	case "", "none":
	case "live", "ask":
		col := stateColor(pal, state)
		p.Line(x0, y0, x1, y1, 2, col.Alpha(0.3))
		if withComet {
			comet(p, x0, y0, x1, y1, col)
		}
	case "future":
		path := (&ui.Path{}).MoveTo(x0, y0).LineTo(x1, y1)
		p.StrokePath(path.Dash(0, 3, 4), 1.5, pal.TextFaint.Alpha(0.7))
	default:
		p.Line(x0, y0, x1, y1, 2, pal.Text.Alpha(0.22))
	}
}

func (p *Page) railRow(tl timeline, i int, it railItem, rt *ui.Router) {
	ny := float32(17)
	switch {
	case it.kind == railStage:
		ny = 13
	case it.kind == railLoop:
		ny = 22
	case it.kind == railStep && it.state != "done" && it.state != "stopped":
		ny = 26
	}
	ui.Row().Key(fmt.Sprintf("rail-%d", i)).Children(func() {
		ui.Box().Style(s.Width(railGut), s.NoShrink(true), s.AlignSelf(s.Stretch)).Draw(func(pt *ui.Painter, r ui.Rect) {
			pal := theme.Peek(pt.Theme())
			x := r.X + railGut/2
			if i > 0 {
				railLine(pt, pal, it.in, x, r.Y, x, r.Y+ny-10, true)
			}
			railLine(pt, pal, it.out, x, r.Y+ny+10, x, r.Y+r.H, false)
			if waits(it.state) && it.kind != railLoop {
				halo(pt, x, r.Y+ny, 7, stateColor(pal, it.state))
			}
		}).Children(func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(ny-10), s.Left(railGut/2-10),
				s.Width(20), s.Height(20), s.Align(s.Center), s.Justify(s.Center), s.Radius(10), s.Background(theme.Card),
			).Children(func() {
				railNode(it)
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			switch it.kind {
			case railPhase:
				p.railPhaseRow(tl, it)
			case railLoop:
				label, m := loopChip(it.loop)
				ui.Row().Style(s.Height(44), s.Gap(8), s.Align(s.Center), s.Padding(0, 10)).Children(func() {
					ui.Text(loopName(it.loop)).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
					widget.Chip(label, m)
				})
			case railStage:
				p.railStageRow(tl, it.steps, rt)
			default:
				p.railStepRow(tl, it.steps[0], rt)
			}
		})
	})
}

func railNode(it railItem) {
	switch it.kind {
	case railPhase:
		diamondMark(it.state, notRun(it.state))
	case railLoop:
		ui.Icon(icon.Reload).Style(s.Width(13), s.Height(13), s.TextColor(func() s.Color { return markColor(theme.For(), it.loop) }))
	case railStage:
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Chip)).Children(func() {
			ui.Icon(icon.Workflow).Style(s.Width(10), s.Height(10), s.TextColor(theme.TextMuted))
		})
	default:
		size := float32(16)
		if it.state == "done" {
			size = 13
		}
		widget.StatusIcon(iconState(it.state), false, size)
	}
}

func markColor(pal *theme.Palette, b tlBlock) s.Color {
	_, m := loopChip(b)
	if m == widget.MarkQuiet {
		return pal.TextFaint
	}
	return m.Color(pal)
}

func (p *Page) railPhaseRow(tl timeline, it railItem) {
	ph := it.phase
	meta := phaseMeta(tl, ph, it.state, true)
	ink := theme.Text
	if notRun(it.state) {
		ink = theme.TextFaint
	}
	foldable := len(tl.phases) > 1 && it.state == "done"
	var r ui.Element
	if foldable {
		r = ui.ButtonBase().Key("phase-"+ph.title).Label(ph.title).Style(
			s.Justify(s.Start),
			s.Dynamic(func() s.Attr { return s.Hover(s.Background(theme.For().RowHover)) }),
		)
	} else {
		r = ui.Row().Key("phase-" + ph.title)
	}
	r.Style(s.Height(36), s.Gap(10), s.Align(s.Center), s.Padding(0, 10), s.Radius(8)).Children(func() {
		ui.Text(ph.title).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Text(meta).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
		if len(ph.steps) == 0 && ph.detail != "" {
			ui.Text(ph.detail).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		}
		if foldable {
			ui.Spacer()
			var kinds []string
			for _, step := range ph.steps {
				if !containsString(kinds, step.Kind) {
					kinds = append(kinds, step.Kind)
				}
			}
			if it.folded {
				for _, k := range kinds {
					widget.Chip(k, widget.MarkQuiet)
				}
			}
			ui.Icon(icon.Chevron).Style(s.Width(11), s.Height(11), s.TextColor(theme.TextFaint), s.Rotate(b2f(!it.folded)*90))
		}
	})
	if foldable {
		title := ph.title
		folded := it.folded
		r.OnClick(func() {
			if folded {
				p.unfold.Add(title)
			} else {
				p.unfold.Delete(title)
			}
		})
	}
}

func (p *Page) railStepRow(tl timeline, step tlStep, rt *ui.Router) {
	label, agent := p.stepText(step.WorkflowStep)
	isTask := (step.Kind == "task" || step.Kind == "reply") && step.Target != ""
	round := func() {
		if step.round > 0 {
			ui.Textf("R%d", step.round).Style(
				theme.FontSize(10.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			)
		}
	}
	if step.state == "done" || step.state == "stopped" {
		var r ui.Element
		if isTask {
			r = ui.ButtonBase().Key(step.Key).Label(label).Style(
				s.Radius(8),
				s.Dynamic(func() s.Attr { return s.Hover(s.Background(theme.For().RowHover)) }),
			)
		} else {
			r = ui.Row().Key(step.Key)
		}
		r.Style(s.Height(34), s.Gap(10), s.Align(s.Center), s.Padding(0, 10)).Children(func() {
			round()
			ui.Icon(kindIcon(step.Kind)).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint), s.NoShrink(true))
			ui.Text(label).Style(
				theme.FontSize(13), s.TextColor(func() s.Color { return theme.For().Text.Alpha(0.85) }),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
			if agent != "" {
				widget.Chip(agent, widget.MarkQuiet)
			}
			ui.Text(stepTime(tl, step)).Style(
				theme.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
				s.SingleLine(true), s.Width(60), s.TextAlign(s.End), s.NoShrink(true),
			)
		})
		if isTask {
			target := step.Target
			r.OnClick(func() {
				if rt != nil {
					rt.Push(route.Task(target))
				}
			})
		}
		return
	}
	stCopy := step.state
	ui.Column().Key(step.Key).Style(
		s.Margin(4, 0, 8, 0), s.Padding(11, 14, 12, 14), s.Gap(8), s.Radius(12), s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			col := stateColor(theme.For(), stCopy)
			return s.Of(
				s.BorderColor(col.Alpha(0.45)),
				s.Background(col.Alpha(0.06)),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 26, Spread: -10, Color: col.Alpha(0.5)}),
			)
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			round()
			ui.Icon(kindIcon(step.Kind)).Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(func() s.Color { return stateColor(theme.For(), stCopy) }),
			)
			title := label
			if step.state == "ask" {
				title = locales.WorkflowWaitsForAnswer()
			}
			ui.Text(title).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			if agent != "" {
				widget.Chip(agent, widget.MarkQuiet)
			}
			liveTime(tl, step, stCopy, true)
		})
		switch step.state {
		case "live":
			if act := p.activity(step.Target); act != "" {
				activityLine(act, stCopy)
			}
		case "ask":
			ui.Text(label).Selectable().Style(theme.FontSize(13), s.LineHeight(1.5), s.TextColor(theme.TextMuted))
		case "failed":
			if msg := stepError(step); msg != "" {
				ui.Text(msg).Selectable().Style(
					s.Font("monospace"), theme.FontSize(11.5), s.LineHeight(1.5), s.TextColor(theme.Danger),
					s.Padding(8, 10), s.Radius(8), s.Background(theme.DangerBg),
				)
			}
		}
		if isTask && step.state == "failed" {
			target := step.Target
			ui.Row().Children(func() {
				widget.Button(locales.WorkflowOpenTask(), widget.PlainButton, false, func() {
					if rt != nil {
						rt.Push(route.Task(target))
					}
				})
			})
		}
	})
}

func liveTime(tl timeline, step tlStep, state string, colored bool) {
	ui.Box().Style(s.Width(64), theme.TextHeight(16), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		pal := theme.Peek(p.Theme())
		if step.waiting() {
			p.AnimationFrameRate(2)
		}
		col := pal.TextFaint
		if colored {
			col = stateColor(pal, state)
		}
		l := p.ShapeText(span(tl.to(step, p.Now())-step.from), theme.PaintFontSize(12), 0)
		p.Text(l, r.X+r.W-l.Width, r.Y+(r.H-l.Height)/2, col)
	})
}

func activityLine(act, state string) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Text("› "+act).Selectable().Style(s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Box().Style(s.Width(6), s.Height(13), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			pal := theme.Peek(p.Theme())
			p.AnimationFrameRate(2)
			if p.Now().UnixMilli()%1000 < 500 {
				p.Fill(r, stateColor(pal, state), 1)
			}
		})
	})
}

func (p *Page) railStageRow(tl timeline, stage []tlStep, rt *ui.Router) {
	ui.Column().Style(s.Gap(4), s.Padding(0, 0, 8, 0)).Children(func() {
		ui.Row().Style(s.Height(26), s.Gap(6), s.Align(s.Center), s.Padding(0, 10)).Children(func() {
			ui.Text(locales.WorkflowParallel(len(stage))).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true))
		})
		ui.Row().Style(s.Gap(10), s.Align(s.Start), s.Padding(0, 0, 0, 10)).Children(func() {
			for _, step := range stage {
				p.miniCard(tl, step, rt)
			}
		})
	})
}

func (p *Page) miniCard(tl timeline, step tlStep, rt *ui.Router) {
	label, agent := p.stepText(step.WorkflowStep)
	stCopy := step.state
	hot := step.state != "done" && step.state != "stopped"
	b := ui.ButtonBase().Key(step.Key).Label(label).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(9, 11), s.Gap(6), s.Radius(10),
		s.BorderWidth(1), s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if hot {
				col := stateColor(pal, stCopy)
				return s.Of(s.BorderColor(col.Alpha(0.45)), s.Background(col.Alpha(0.06)))
			}
			return s.Of(s.BorderColor(pal.Divider), s.Background(pal.Panel))
		}),
	)
	b.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			widget.StatusIcon(iconState(step.state), false, 14)
			if step.round > 0 {
				ui.Textf("R%d", step.round).Style(theme.FontSize(10.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
			}
			ui.Text(label).Style(theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 0, 0, 22)).Children(func() {
			if agent != "" {
				widget.Chip(agent, widget.MarkQuiet)
			}
			ui.Spacer()
			liveTime(tl, step, stCopy, step.waiting())
		})
		if step.state == "live" {
			if act := p.activity(step.Target); act != "" {
				ui.Box().Style(s.Padding(0, 0, 0, 22)).Children(func() { activityLine(act, stCopy) })
			}
		}
	})
	if (step.Kind == "task" || step.Kind == "reply") && step.Target != "" {
		target := step.Target
		b.OnClick(func() {
			if rt != nil {
				rt.Push(route.Task(target))
			}
		})
	}
}

func containsString(ss []string, str string) bool {
	for _, x := range ss {
		if strings.EqualFold(x, str) {
			return true
		}
	}
	return false
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
