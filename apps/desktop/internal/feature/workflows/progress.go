package workflows

import (
	"encoding/json"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	viewGraph = "graph"
	viewRail  = "rail"
	runFPS    = 30
)

func (p *Page) progress(tl timeline, rt *ui.Router, scroll *ui.ScrollState, lastFocus *string) {
	widget.Section("progress", widget.SectionSpec{
		Title: locales.WorkflowProgress(),
		Actions: func() {
			segs := []widget.Segment{{Value: viewGraph, Label: locales.WorkflowGraph()}, {Value: viewRail, Label: locales.WorkflowRail()}}
			widget.Segmented(p.view, segs, p.setView)
		},
	}, func() {
		ui.Column().Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(func() {
			if len(tl.phases) > 1 {
				phaseStrip(tl)
			}
			ui.Dynamic(func() {
				if p.view.Get() == viewRail {
					p.railView(tl, rt)
					return
				}
				p.graphView(tl, rt, scroll, lastFocus)
			})
		})
	})
}

func phaseState(tl timeline, ph tlPhase) string {
	if ph.planned {
		switch {
		case ph.passed:
			return "skipped"
		case tl.live:
			return "planned"
		}
		return "unreached"
	}
	st := "done"
	for _, step := range ph.steps {
		switch step.state {
		case "failed":
			return "failed"
		case "ask":
			st = "ask"
		case "live":
			if st != "ask" {
				st = "live"
			}
		case "stopped":
			if st == "done" {
				st = "stopped"
			}
		}
	}
	return st
}

func stateColor(pal *theme.Palette, state string) s.Color {
	switch state {
	case "live":
		return pal.Accent
	case "ask":
		return pal.Attention
	case "failed":
		return pal.Danger
	}
	return pal.TextFaint
}

func waits(state string) bool { return state == "live" || state == "ask" }

func notRun(state string) bool {
	return state == "planned" || state == "skipped" || state == "unreached"
}

func lineState(state string) string {
	if notRun(state) {
		return "future"
	}
	return state
}

func phaseMeta(tl timeline, ph tlPhase, state string, count bool) string {
	switch {
	case state == "planned":
		return locales.WorkflowPlanned()
	case state == "skipped":
		return locales.WorkflowSkipped()
	case state == "unreached":
		return locales.WorkflowNotReached()
	case count:
		return locales.WorkflowStepCount(len(ph.steps)) + " · " + span(phaseTime(tl, ph))
	}
	return span(phaseTime(tl, ph))
}

func iconState(state string) string {
	switch state {
	case "live":
		return "running"
	case "ask":
		return "waiting"
	case "stopped", "skipped", "unreached":
		return "cancelled"
	case "planned":
		return "queued"
	}
	return state
}

func kindIcon(kind string) *ui.SVG {
	switch kind {
	case "task":
		return icon.Agent
	case "reply":
		return icon.Reply
	case "ask":
		return icon.Question
	case "sleep":
		return icon.Clock
	case "agents":
		return icon.People
	case "recall":
		return icon.Book
	}
	return icon.Tool
}

func stepTime(tl timeline, st tlStep) string { return span(tl.to(st, time.Now()) - st.from) }

func stepError(st tlStep) string {
	var msg string
	_ = json.Unmarshal(st.Output, &msg)
	return msg
}

func halo(p *ui.Painter, cx, cy, r float32, col s.Color) {
	p.AnimationFrameRate(runFPS)
	t := float32(p.Now().UnixMilli()%2400) / 2400
	var ring ui.Path
	ring.Circle(cx, cy, r*(1+t*1.4))
	p.FillPath(&ring, col.Alpha(0.4*(1-t)))
}

func comet(p *ui.Painter, x0, y0, x1, y1 float32, col s.Color) {
	p.AnimationFrameRate(runFPS)
	t := float32(p.Now().UnixMilli()%1600) / 1600
	t = 1 - float32(math.Pow(float64(1-t), 2))
	const tail = 0.35
	a, b := max(t-tail, 0), t
	p.Line(x0+(x1-x0)*a, y0+(y1-y0)*a, x0+(x1-x0)*b, y0+(y1-y0)*b, 2, col.Alpha(0.5))
	p.Line(x0+(x1-x0)*(b-tail/4), y0+(y1-y0)*(b-tail/4), x0+(x1-x0)*b, y0+(y1-y0)*b, 2.5, col)
}

func diamondMark(state string, planned bool) ui.Element {
	return ui.Box().Style(s.Width(12), s.Height(12), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		col := stateColor(theme.Peek(p.Theme()), state)
		cx, cy, k := r.X+r.W/2, r.Y+r.H/2, float32(5)
		shape := (&ui.Path{}).MoveTo(cx, cy-k).LineTo(cx+k, cy).LineTo(cx, cy+k).LineTo(cx-k, cy).Close()
		if planned {
			p.StrokePath(shape.Dash(0, 2, 2), 1.2, col)
			return
		}
		p.FillPath(shape, col)
	})
}

func loopChip(b tlBlock) (string, widget.Mark) {
	whole := b.all()
	n, most := whole.lastRound()
	switch st := whole.loopState(); {
	case st == "failed":
		return locales.WorkflowStoppedIn(n), widget.MarkBad
	case st == "live" && most > 0:
		return locales.WorkflowRoundOf(n, most), widget.MarkAccent
	case st == "live":
		return locales.WorkflowRoundN(n), widget.MarkAccent
	case most > 0 && n >= most:
		return locales.WorkflowRoundsOf(n, most), widget.MarkWarn
	case most > 0:
		return locales.WorkflowRoundsOf(n, most), widget.MarkQuiet
	}
	return locales.WorkflowRoundsDone(n), widget.MarkQuiet
}

func loopName(b tlBlock) string {
	if b.loop == "" {
		return locales.WorkflowRounds()
	}
	return b.loop
}

func (tl timeline) liveRound() string {
	for _, ph := range tl.phases {
		for _, b := range ph.blocks {
			if !b.inLoop || b.cont || b.all().loopState() != "live" {
				continue
			}
			n, most := b.all().lastRound()
			if most > 0 {
				return locales.WorkflowRoundOf(n, most)
			}
			return locales.WorkflowRoundN(n)
		}
	}
	return ""
}
