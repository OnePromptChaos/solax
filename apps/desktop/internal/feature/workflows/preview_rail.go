package workflows

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/feature/workflows/workflowplan"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type bpRailKind int

const (
	bpRailPhase bpRailKind = iota
	bpRailLoop
	bpRailStep
	bpRailParallel
)

type bpRailItem struct {
	kind   bpRailKind
	phase  workflowplan.Phase
	loop   workflowplan.LoopGroup
	steps  []workflowplan.Step
	future bool
}

func buildBlueprintRail(plan workflowplan.Plan) []bpRailItem {
	stepMap := make(map[string]workflowplan.Step, len(plan.Steps))
	for _, st := range plan.Steps {
		stepMap[st.ID] = st
	}
	loopMap := make(map[string]workflowplan.LoopGroup, len(plan.Loops))
	for _, l := range plan.Loops {
		loopMap[l.ID] = l
	}

	hasExplicitPhases := slices.ContainsFunc(plan.Steps, func(st workflowplan.Step) bool {
		return st.Phase != "" && st.Kind != workflowplan.KindPhase
	})

	var items []bpRailItem
	seenLoop := map[string]bool{}
	appendSteps := func(steps []workflowplan.Step) {
		i := 0
		for i < len(steps) {
			st := steps[i]
			if st.LoopID != "" && !seenLoop[st.LoopID] {
				seenLoop[st.LoopID] = true
				if l, ok := loopMap[st.LoopID]; ok {
					items = append(items, bpRailItem{kind: bpRailLoop, loop: l})
				}
			}
			if st.ParallelID != "" && st.ParallelKind == "parallel" {
				j := i + 1
				for j < len(steps) && steps[j].ParallelID == st.ParallelID && steps[j].ParallelKind == "parallel" {
					j++
				}
				if j-i > 1 {
					items = append(items, bpRailItem{kind: bpRailParallel, steps: steps[i:j]})
					i = j
					continue
				}
			}
			items = append(items, bpRailItem{kind: bpRailStep, steps: []workflowplan.Step{st}})
			i++
		}
	}

	if hasExplicitPhases || len(plan.Steps) == 0 {
		for _, ph := range plan.Phases {
			if ph.Title != "" {
				items = append(items, bpRailItem{kind: bpRailPhase, phase: ph, future: ph.Planned})
			}
			var phSteps []workflowplan.Step
			for _, id := range ph.StepIDs {
				if st, ok := stepMap[id]; ok {
					phSteps = append(phSteps, st)
				}
			}
			appendSteps(phSteps)
		}
	} else {
		appendSteps(plan.Steps)
	}
	return items
}

func (p *Page) blueprintRailView(plan workflowplan.Plan) {
	items := buildBlueprintRail(plan)
	if len(items) == 0 {
		return
	}
	ui.Dynamic(func() {
		focusID := p.focusStep.Get()
		ui.Column().Key("bp-rail").Style(s.Padding(10, 14, 14, 6)).Children(func() {
			for i, it := range items {
				p.bpRailRow(i, len(items), it, focusID)
			}
		})
	})
}

func (p *Page) bpRailRow(i, total int, it bpRailItem, focusID string) {
	ny := float32(18)
	if it.kind == bpRailStep {
		ny = 24
	}
	ui.Row().Key(fmt.Sprintf("bp-rail-%d", i)).Children(func() {
		ui.Box().Style(s.Width(railGut), s.NoShrink(true), s.AlignSelf(s.Stretch)).Draw(func(pt *ui.Painter, r ui.Rect) {
			pal := theme.Peek(pt.Theme())
			x := r.X + railGut/2
			inState, outState := "done", "done"
			if it.future {
				inState, outState = "future", "future"
			}
			if i > 0 {
				railLine(pt, pal, inState, x, r.Y, x, r.Y+ny-9, false)
			}
			if i+1 < total {
				railLine(pt, pal, outState, x, r.Y+ny+9, x, r.Y+r.H, false)
			}
		}).Children(func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(ny-10), s.Left(railGut/2-10),
				s.Width(20), s.Height(20), s.Align(s.Center), s.Justify(s.Center), s.Radius(10), s.Background(theme.Card),
			).Children(func() {
				p.bpRailMarker(it)
			})
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			switch it.kind {
			case bpRailPhase:
				ui.Row().Style(s.Height(36), s.Gap(8), s.Align(s.Center), s.Padding(0, 10)).Children(func() {
					ink := theme.Text
					if it.future {
						ink = theme.TextFaint
					}
					ui.Text(it.phase.Title).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(ink), s.SingleLine(true))
					if it.phase.Detail != "" {
						ui.Text(it.phase.Detail).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					} else if it.future {
						widget.Chip(locales.WorkflowPlanned(), widget.MarkQuiet)
					}
				})
			case bpRailLoop:
				ui.Row().Style(s.Height(36), s.Gap(8), s.Align(s.Center), s.Padding(0, 10)).Children(func() {
					ui.Text(it.loop.Name).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Accent), s.SingleLine(true), s.NoShrink(true))
					if it.loop.MaxRounds > 0 {
						widget.Chip(locales.WorkflowLoopUpTo(it.loop.MaxRounds), widget.MarkAccent)
					}
					if cond := shortLoopCond(it.loop); cond != "" {
						ui.Text(cond).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					}
				})
			case bpRailParallel:
				ui.Column().Style(s.Gap(6), s.Padding(2, 0, 8, 10)).Children(func() {
					ui.Text(locales.WorkflowParallel(len(it.steps))).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint))
					ui.Row().Style(s.Gap(8), s.Align(s.Stretch)).Children(func() {
						for _, st := range it.steps {
							p.bpRailStepCard(st, st.ID == focusID, true)
						}
					})
				})
			default:
				p.bpRailStepCard(it.steps[0], it.steps[0].ID == focusID, false)
			}
		})
	})
}

func (p *Page) bpRailMarker(it bpRailItem) {
	switch it.kind {
	case bpRailPhase:
		st := "live"
		if it.future {
			st = "planned"
		}
		diamondMark(st, it.future)
	case bpRailLoop:
		ui.Icon(icon.Reload).Style(s.Width(12), s.Height(12), s.TextColor(theme.Accent))
	case bpRailParallel:
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Chip)).Children(func() {
			ui.Icon(icon.All).Style(s.Width(10), s.Height(10), s.TextColor(theme.Accent))
		})
	default:
		st := it.steps[0]
		mark := p.stepAccentMark(st)
		ui.Box().Style(
			s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if mark == widget.MarkQuiet {
					return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
				}
				col := mark.Color(pal)
				return s.Of(s.Background(col.Alpha(0.16)), s.TextColor(col))
			}),
		).Children(func() {
			ui.Icon(p.stepIcon(st)).Style(s.Width(10), s.Height(10))
		})
	}
}

func (p *Page) bpRailStepCard(st workflowplan.Step, selected, compact bool) {
	step := st
	as := p.resolveTarget(step.Bot, step.Runtime, step.Machine, step.DynamicBot || step.DynamicRuntime)
	sub := bpStepSubtitle(step, as)
	attrs := []s.Attr{
		s.Margin(3, 0, 5, 0), s.Padding(9, 12), s.Gap(4), s.Radius(10), s.BorderWidth(1),
		s.Direction(s.Vertical), s.Align(s.Stretch),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if selected {
				return s.Of(s.Background(pal.Card), s.BorderColor(pal.Accent.Alpha(0.75)))
			}
			return s.Of(s.Background(pal.Card), s.BorderColor(pal.Divider), s.Hover(s.BorderColor(pal.Text.Alpha(0.24))))
		}),
	}
	if compact {
		attrs = append(attrs, s.Grow(1), s.Basis(0), s.MinWidth(0))
	}
	b := ui.ButtonBase().Key("bp-rail-step-" + step.ID).Label(step.Label).Style(attrs...).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(step.Label).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			if step.SchemaName != "" {
				bpMicroChip("{"+step.SchemaName+"}", widget.MarkAccent)
			}
			bpNodeCornerBadge(step, as)
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(sub).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
			if step.FanOut && step.FanOutOver != "" {
				bpMicroChip("×N "+step.FanOutOver, widget.MarkAccent)
			}
			if step.Kind == workflowplan.KindAsk {
				for _, opt := range step.Options {
					bpMicroChip(opt, widget.MarkWarn)
				}
			}
		})
	})
	b.OnClick(func() {
		if p.focusStep.Peek() == step.ID {
			p.focusStep.Set("")
		} else {
			p.focusStep.Set(step.ID)
		}
	})
}
