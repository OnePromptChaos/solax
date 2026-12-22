package workflows

import (
	"fmt"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/workflowplan"
)

const (
	bpNodeW      = 218
	bpNodeH      = 72
	bpGapX       = 40
	bpGapY       = 14
	bpPhaseGap   = 12
	bpPadX       = 18
	bpPadY       = 18
	bpPhaseHeadH = 26
	bpLoopHeadH  = 32
	bpLoopPad    = 14
	bpReturnH    = 40
	bpBeaconW    = 60
	bpBeaconH    = 30
	bpBeaconGap  = 28
)

type bpCol struct {
	steps      []workflowplan.Step
	phaseTitle string
	phaseDet   string
	phaseIdx   int
	loopID     string
	planned    bool
	pipeID     string
	pipeOver   string
}

type bpPlaced struct {
	bpCol
	x float32
}

type bpLoopFrame struct {
	loop       workflowplan.LoopGroup
	left       float32
	right      float32
	reentryX   float32
	lastX      float32
	hasReentry bool
}

type bpPipeBand struct {
	id    string
	over  string
	left  float32
	right float32
}

type bpLayout struct {
	ribbonPhases []workflowplan.Phase
	cols         []bpPlaced
	loops        []bpLoopFrame
	pipes        []bpPipeBand
	pos          map[string]ui.Point
	phaseX       map[string]float32
	startPos     ui.Point
	endPos       ui.Point
	hasBeacons   bool
	width        float32
	height       float32
	top          float32
	nodesH       float32
}

func layoutBlueprint(plan workflowplan.Plan) bpLayout {
	var lay bpLayout
	for _, ph := range plan.Phases {
		if ph.Title != "" {
			lay.ribbonPhases = append(lay.ribbonPhases, ph)
		}
	}

	hasExplicitPhases := slices.ContainsFunc(plan.Steps, func(st workflowplan.Step) bool {
		return st.Phase != "" && st.Kind != workflowplan.KindPhase
	})

	stepMap := make(map[string]workflowplan.Step, len(plan.Steps))
	for _, st := range plan.Steps {
		stepMap[st.ID] = st
	}

	var cols []bpCol
	appendStepGroup := func(steps []workflowplan.Step, phaseIdx int, phaseTitle, phaseDet string) {
		i := 0
		for i < len(steps) {
			st := steps[i]
			if st.ParallelID != "" && st.ParallelKind == "parallel" {
				j := i + 1
				for j < len(steps) && steps[j].ParallelID == st.ParallelID && steps[j].ParallelKind == "parallel" {
					j++
				}
				cols = append(cols, bpCol{
					steps:      steps[i:j],
					phaseTitle: phaseTitle,
					phaseDet:   phaseDet,
					phaseIdx:   phaseIdx,
					loopID:     st.LoopID,
				})
				i = j
				continue
			}
			col := bpCol{
				steps:      []workflowplan.Step{st},
				phaseTitle: phaseTitle,
				phaseDet:   phaseDet,
				phaseIdx:   phaseIdx,
				loopID:     st.LoopID,
			}
			if st.ParallelKind == "pipeline" {
				col.pipeID = st.ParallelID
				col.pipeOver = st.FanOutOver
			}
			cols = append(cols, col)
			i++
		}
	}

	if hasExplicitPhases || len(plan.Steps) == 0 {
		for pi, ph := range plan.Phases {
			if ph.Planned && len(ph.StepIDs) == 0 {
				cols = append(cols, bpCol{
					phaseTitle: ph.Title,
					phaseDet:   ph.Detail,
					phaseIdx:   pi,
					planned:    true,
				})
				continue
			}
			var phSteps []workflowplan.Step
			for _, id := range ph.StepIDs {
				if st, ok := stepMap[id]; ok {
					phSteps = append(phSteps, st)
				}
			}
			if len(phSteps) > 0 {
				appendStepGroup(phSteps, pi, ph.Title, ph.Detail)
			}
		}
	} else {
		appendStepGroup(plan.Steps, 0, "", "")
	}

	if len(cols) == 0 {
		return lay
	}

	lay.hasBeacons = slices.ContainsFunc(plan.Steps, func(st workflowplan.Step) bool {
		return st.Kind != workflowplan.KindPhase
	})

	x := float32(bpPadX)
	if lay.hasBeacons {
		lay.startPos = ui.Point{X: x, Y: 0}
		x += bpBeaconW + bpBeaconGap
	}

	loopMap := make(map[string]workflowplan.LoopGroup, len(plan.Loops))
	for _, l := range plan.Loops {
		loopMap[l.ID] = l
	}
	loopIdx := map[string]int{}
	pipeIdx := map[string]int{}
	lay.phaseX = map[string]float32{}

	rows := 1
	prevLoop := ""
	prevPhase := -1
	hasPhaseHeaders := false

	for _, col := range cols {
		if col.phaseTitle != "" {
			hasPhaseHeaders = true
		}
		if prevPhase >= 0 && col.phaseIdx != prevPhase {
			x += bpPhaseGap
		}
		if col.loopID != prevLoop {
			if prevLoop != "" {
				x += bpLoopPad
			}
			if col.loopID != "" {
				if _, ok := loopIdx[col.loopID]; !ok {
					loopIdx[col.loopID] = len(lay.loops)
					lay.loops = append(lay.loops, bpLoopFrame{
						loop: loopMap[col.loopID],
						left: x,
					})
				}
				x += bpLoopPad
			}
		}

		placed := bpPlaced{bpCol: col, x: x}
		lay.cols = append(lay.cols, placed)
		if col.phaseTitle != "" {
			if _, ok := lay.phaseX[col.phaseTitle]; !ok {
				lay.phaseX[col.phaseTitle] = x
			}
		}

		if col.loopID != "" {
			li := loopIdx[col.loopID]
			fr := &lay.loops[li]
			fr.right = x + bpNodeW + bpLoopPad
			fr.lastX = x + bpNodeW/2
			for _, st := range col.steps {
				if st.ID == fr.loop.ReentryID {
					fr.reentryX = x + bpNodeW/2
					fr.hasReentry = true
				}
			}
			if !fr.hasReentry && fr.reentryX == 0 {
				fr.reentryX = x + bpNodeW/2
			}
		}

		if col.pipeID != "" {
			if idx, ok := pipeIdx[col.pipeID]; ok {
				lay.pipes[idx].right = x + bpNodeW + 12
			} else {
				pipeIdx[col.pipeID] = len(lay.pipes)
				lay.pipes = append(lay.pipes, bpPipeBand{
					id:    col.pipeID,
					over:  col.pipeOver,
					left:  x - 12,
					right: x + bpNodeW + 12,
				})
			}
		}

		x += bpNodeW + bpGapX
		rows = max(rows, max(len(col.steps), 1))
		prevLoop = col.loopID
		prevPhase = col.phaseIdx
	}
	if prevLoop != "" {
		x += bpLoopPad
	}
	x -= bpGapX
	if lay.hasBeacons {
		x += bpBeaconGap
		lay.endPos = ui.Point{X: x, Y: 0}
		x += bpBeaconW
	}

	lay.width = x + bpPadX
	lay.top = bpPadY
	if hasPhaseHeaders || len(lay.pipes) > 0 {
		lay.top += bpPhaseHeadH
	}
	if len(lay.loops) > 0 {
		lay.top += bpLoopHeadH
	}
	lay.nodesH = float32(rows)*(bpNodeH+bpGapY) - bpGapY
	lay.height = lay.top + lay.nodesH + bpPadY
	if len(lay.loops) > 0 {
		lay.height += bpLoopPad + bpReturnH
	}

	midY := lay.top + lay.nodesH/2 - bpBeaconH/2
	lay.startPos.Y = midY
	lay.endPos.Y = midY

	lay.pos = make(map[string]ui.Point, len(plan.Steps))
	for _, col := range lay.cols {
		n := max(len(col.steps), 1)
		h := float32(n)*(bpNodeH+bpGapY) - bpGapY
		for k, st := range col.steps {
			y := lay.top + (lay.nodesH-h)/2 + float32(k)*(bpNodeH+bpGapY)
			lay.pos[st.ID] = ui.Point{X: col.x, Y: y}
		}
	}
	return lay
}

func (lay bpLayout) colY(col bpPlaced, k int) float32 {
	n := max(len(col.steps), 1)
	h := float32(n)*(bpNodeH+bpGapY) - bpGapY
	return lay.top + (lay.nodesH-h)/2 + float32(k)*(bpNodeH+bpGapY)
}

func (p *Page) blueprintPhaseRibbon(plan workflowplan.Plan, lay bpLayout, scroll *ui.ScrollState) {
	phases := lay.ribbonPhases
	n := len(phases)
	if n < 2 {
		return
	}
	focusPhase := func() string {
		if id := p.focusStep.Get(); id != "" {
			if st, ok := plan.StepByID(id); ok {
				return st.Phase
			}
		}
		return ""
	}
	ui.Row().Key("bp-ribbon").Style(s.Padding(14, 10, 12, 10), s.Justify(s.SpaceBetween)).Draw(func(pt *ui.Painter, r ui.Rect) {
		pal := theme.Peek(pt.Theme())
		step := (r.W - 20 - stationW) / float32(n-1)
		y := r.Y + 14 + 11
		for i := 1; i < n; i++ {
			x0 := r.X + 10 + stationW/2 + float32(i-1)*step + 15
			x1 := r.X + 10 + stationW/2 + float32(i)*step - 15
			if x1 <= x0 {
				continue
			}
			if phases[i].Planned {
				path := (&ui.Path{}).MoveTo(x0, y).LineTo(x1, y)
				pt.StrokePath(path.Dash(0, 3, 4), 1.4, pal.TextFaint.Alpha(0.55))
			} else {
				pt.Line(x0, y, x1, y, 1.8, pal.Accent.Alpha(0.28))
				if !pt.ReduceMotion() {
					comet(pt, x0, y, x1, y, pal.Accent.Alpha(0.75))
				}
			}
		}
	}).Children(func() {
		for i, phase := range phases {
			ph := phase
			idx := i + 1
			active := func() bool { return focusPhase() == ph.Title && ph.Title != "" }
			meta := ph.Detail
			if meta == "" {
				if ph.Planned {
					meta = locales.WorkflowPlanned()
				} else if len(ph.StepIDs) > 0 {
					meta = locales.WorkflowStepCount(len(ph.StepIDs))
				}
			}
			b := ui.ButtonBase().Key(fmt.Sprintf("bp-station-%d", i)).Label(ph.Title).Style(
				s.Width(stationW), s.NoShrink(true), s.Direction(s.Vertical), s.Align(s.Center), s.Gap(4), s.Radius(8), s.Padding(2, 4),
				s.Dynamic(func() s.Attr {
					return s.Hover(s.Background(theme.For().RowHover))
				}),
			).Children(func() {
				ui.Box().Style(
					s.Width(22), s.Height(22), s.Radius(11), s.Align(s.Center), s.Justify(s.Center),
					s.BorderWidth(1.5),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						if active() {
							return s.Of(s.Background(pal.Accent), s.BorderColor(pal.Accent), s.TextColor(pal.OnSolid))
						}
						if ph.Planned {
							return s.Of(s.Background(pal.Card), s.BorderColor(pal.TextFaint.Alpha(0.5)), s.TextColor(pal.TextFaint))
						}
						return s.Of(s.Background(pal.Card), s.BorderColor(pal.Accent.Alpha(0.55)), s.TextColor(pal.Accent))
					}),
				).Children(func() {
					ui.Textf("%d", idx).Style(theme.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"))
				})
				ui.Text(ph.Title).Style(
					theme.FontSize(12), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(stationW-6),
					s.TextColor(func() s.Color {
						pal := theme.For()
						if active() {
							return pal.Accent
						}
						if ph.Planned {
							return pal.TextFaint
						}
						return pal.Text
					}),
				)
				if meta != "" {
					ui.Text(meta).Style(
						theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
						s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(stationW-6),
					)
				}
			})
			b.OnClick(func() {
				if len(ph.StepIDs) > 0 {
					p.focusStep.Set(ph.StepIDs[0])
				}
				if x, ok := lay.phaseX[ph.Title]; ok && scroll != nil {
					scroll.ScrollTo(max(x-bpPadX-24, 0), 0, ui.Smooth)
				}
			})
		}
	})
}

func (p *Page) blueprintGraphView(plan workflowplan.Plan, lay bpLayout, scroll *ui.ScrollState) {
	if len(lay.cols) == 0 {
		widget.Note(locales.WorkflowRunsEmpty())
		return
	}
	sc := ui.ScrollView().Key("bp-graph").TrackScroll(scroll).Style(
		s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
	)
	sc.Children(func() {
		ui.Dynamic(func() {
			focusID := p.focusStep.Get()
			activeSteps, activeEdges := plan.ConnectedPath(focusID)
			hasFocus := focusID != ""

			ui.Box().Style(s.Width(lay.width), s.Height(lay.height), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
				paintBlueprint(pt, theme.Peek(pt.Theme()), r, plan, lay, focusID, activeSteps, activeEdges)
			}).Children(func() {
				// Phase zone headers.
				lastPhase := -1
				for i, col := range lay.cols {
					if col.phaseIdx == lastPhase || col.phaseTitle == "" {
						continue
					}
					lastPhase = col.phaseIdx
					bpPhaseHeader(i, col.phaseTitle, col.phaseDet, col.planned, col.x)
				}

				// Pipeline band header pills.
				for _, band := range lay.pipes {
					label := locales.WorkflowPipeline()
					if band.over != "" {
						label += " · " + band.over
					}
					ui.Row().Key("pipe-head-"+band.id).Style(
						s.Position(s.Absolute), s.Left(band.left+12), s.Top(bpPadY-2), s.Gap(6), s.Align(s.Center),
					).Children(func() {
						ui.Icon(icon.All).Style(s.Width(11), s.Height(11), s.TextColor(theme.Accent))
						ui.Text(label).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.Accent), s.SingleLine(true))
					})
				}

				// Loop frame headers & bottom return chips.
				for _, lf := range lay.loops {
					bpLoopHeader(lf, lay.top-bpLoopHeadH)
					bpLoopReturnChip(lf, lay.top+lay.nodesH+bpLoopPad+bpReturnH-18)
				}

				// Start & Result end-cap beacons.
				if lay.hasBeacons {
					bpBeacon("bp-start", locales.WorkflowStartBeacon(), true, lay.startPos.X, lay.startPos.Y)
					bpBeacon("bp-end", locales.WorkflowOutputBeacon(), false, lay.endPos.X, lay.endPos.Y)
				}

				// Conditional edge labels positioned cleanly near curve midpoints.
				for ei, e := range plan.Edges {
					if e.Kind != workflowplan.EdgeConditional || e.Label == "" {
						continue
					}
					from, ok1 := lay.pos[e.From]
					to, ok2 := lay.pos[e.To]
					if !ok1 || !ok2 {
						continue
					}
					mx := (from.X + bpNodeW + to.X) / 2
					my := (from.Y+bpNodeH/2+to.Y+bpNodeH/2)/2 - 22
					dim := hasFocus && !activeEdges[ei]
					bpCondTag(ei, e.Label, mx, my, dim)
				}

				// Step cards and planned phase ghosts.
				for _, col := range lay.cols {
					if col.planned {
						bpGhostNode(col.phaseTitle, col.phaseDet, col.x, lay.colY(col, 0))
						continue
					}
					for k, st := range col.steps {
						selected := st.ID == focusID
						highlighted := !hasFocus || activeSteps[st.ID]
						p.blueprintNode(st, col.x, lay.colY(col, k), selected, highlighted)
					}
				}
			})
		})
	})
}

func paintBlueprint(pt *ui.Painter, pal *theme.Palette, r ui.Rect, plan workflowplan.Plan, lay bpLayout,
	focusID string, activeSteps map[string]bool, activeEdges map[int]bool) {
	vis := pt.Visible()
	hasFocus := focusID != ""

	// 1. Precision dot grid + 5x5 architectural crosshairs.
	const pitch = 16
	for gy := 0; float32(gy*pitch+8) < r.H; gy++ {
		y := r.Y + float32(gy*pitch+8)
		if y < vis.Y-4 || y > vis.Y+vis.H+4 {
			continue
		}
		for gx := 0; float32(gx*pitch+8) < r.W; gx++ {
			x := r.X + float32(gx*pitch+8)
			if x < vis.X-4 || x > vis.X+vis.W+4 {
				continue
			}
			if gx%5 == 0 && gy%5 == 0 {
				c := pal.Text.Alpha(0.085)
				pt.Line(x-2.5, y, x+2.5, y, 1, c)
				pt.Line(x, y-2.5, x, y+2.5, 1, c)
			} else {
				pt.Fill(ui.Rect{X: x - 0.7, Y: y - 0.7, W: 1.4, H: 1.4}, pal.Text.Alpha(0.065), 0.7)
			}
		}
	}

	// 2. Phase vertical dividers.
	lastPhase := -1
	for i, col := range lay.cols {
		if col.phaseIdx == lastPhase {
			continue
		}
		lastPhase = col.phaseIdx
		if i > 0 {
			sepX := r.X + col.x - (bpGapX+bpPhaseGap)/2
			sep := (&ui.Path{}).MoveTo(sepX, r.Y+bpPadY).LineTo(sepX, r.Y+r.H-bpPadY)
			pt.StrokePath(sep.Dash(0, 3, 5), 1, pal.Divider)
		}
	}

	// 3. Pipeline bands.
	for _, band := range lay.pipes {
		br := ui.Rect{
			X: r.X + band.left,
			Y: r.Y + lay.top - 10,
			W: band.right - band.left,
			H: lay.nodesH + 20,
		}
		pt.Fill(br, pal.Accent.Alpha(0.03), 14)
		pt.StrokeDashed(br, pal.Accent.Alpha(0.26), 14, 1)
	}

	// 4. Loop enclosure frames & sweeping return arcs.
	for _, lf := range lay.loops {
		fr := ui.Rect{
			X: r.X + lf.left,
			Y: r.Y + lay.top - 10,
			W: lf.right - lf.left,
			H: lay.nodesH + 10 + bpLoopPad,
		}
		col := pal.Accent
		pt.Fill(fr, col.Alpha(0.035), 16)
		pt.Border(fr, col.Alpha(0.32), 1, 16)

		xr := r.X + lf.lastX
		xl := r.X + lf.reentryX
		if xr-xl < 48 {
			xr = fr.X + fr.W - 36
			xl = fr.X + 36
		}
		yb := fr.Y + fr.H
		drop := float32(bpReturnH - 6)
		back := (&ui.Path{}).MoveTo(xr, yb).CubeTo(xr, yb+drop, xl, yb+drop, xl, yb+3)
		pt.StrokePath(back, 1.4, col.Alpha(0.28))
		if !pt.ReduceMotion() {
			pt.AnimationFrameRate(runFPS)
			off := -float32(pt.Now().UnixMilli()%1200) / 1200 * 14
			pt.StrokePath(back.Dash(off, 6, 8), 1.7, col.Alpha(0.85))
		} else {
			pt.StrokePath(back.Dash(0, 6, 6), 1.5, col.Alpha(0.65))
		}
		head := (&ui.Path{}).MoveTo(xl-4.5, yb+9.5).LineTo(xl, yb+3).LineTo(xl+4.5, yb+9.5)
		pt.StrokePath(head, 1.7, col)
	}

	// 5. Beacon wires (Start -> first col, last col -> Result).
	if lay.hasBeacons && len(lay.cols) > 0 {
		sx := r.X + lay.startPos.X + bpBeaconW
		sy := r.Y + lay.startPos.Y + bpBeaconH/2
		first := lay.cols[0]
		for k, st := range first.steps {
			tx := r.X + first.x
			ty := r.Y + lay.colY(first, k) + bpNodeH/2
			hi := !hasFocus || activeSteps[st.ID]
			paintBlueprintWire(pt, pal, sx, sy, tx, ty, false, hi, hasFocus && hi, 0)
		}

		last := lay.cols[len(lay.cols)-1]
		if !last.planned {
			ex := r.X + lay.endPos.X
			ey := r.Y + lay.endPos.Y + bpBeaconH/2
			for k, st := range last.steps {
				fx := r.X + last.x + bpNodeW
				fy := r.Y + lay.colY(last, k) + bpNodeH/2
				hi := !hasFocus || activeSteps[st.ID]
				paintBlueprintWire(pt, pal, fx, fy, ex, ey, false, hi, hasFocus && hi, len(plan.Edges)+1)
			}
		}
	}

	// 6. Step-to-step signal wires.
	for i, e := range plan.Edges {
		if e.Kind == workflowplan.EdgeLoopBack {
			continue
		}
		from, ok1 := lay.pos[e.From]
		to, ok2 := lay.pos[e.To]
		if !ok1 || !ok2 {
			continue
		}
		x1, y1 := r.X+from.X+bpNodeW, r.Y+from.Y+bpNodeH/2
		x2, y2 := r.X+to.X, r.Y+to.Y+bpNodeH/2
		cond := e.Kind == workflowplan.EdgeConditional
		highlighted := !hasFocus || activeEdges[i]
		focused := hasFocus && activeEdges[i]
		paintBlueprintWire(pt, pal, x1, y1, x2, y2, cond, highlighted, focused, i+1)
	}

	// 7. Dashed connectors into planned phase ghost nodes (uncalled meta.phases).
	for i := 1; i < len(lay.cols); i++ {
		if !lay.cols[i].planned {
			continue
		}
		prev, cur := lay.cols[i-1], lay.cols[i]
		tx, ty := r.X+cur.x, r.Y+lay.colY(cur, 0)+bpNodeH/2
		for k := range max(len(prev.steps), 1) {
			fx := r.X + prev.x + bpNodeW
			fy := r.Y + lay.colY(prev, k) + bpNodeH/2
			dx := (tx - fx) / 2
			path := (&ui.Path{}).MoveTo(fx, fy).CubeTo(fx+dx, fy, tx-dx, ty, tx, ty)
			pt.StrokePath(path.Dash(0, 4, 5), 1.3, pal.TextFaint.Alpha(0.5))
		}
	}
}

func paintBlueprintWire(pt *ui.Painter, pal *theme.Palette, x1, y1, x2, y2 float32, cond, highlighted, focused bool, seq int) {
	dx := max((x2-x1)*0.5, 24)
	curve := func() *ui.Path {
		return (&ui.Path{}).MoveTo(x1, y1).CubeTo(x1+dx, y1, x2-dx, y2, x2, y2)
	}

	accent := pal.Accent
	if cond {
		accent = pal.Attention
	}

	switch {
	case !highlighted:
		pt.StrokePath(curve(), 1.2, pal.Text.Alpha(0.11))
	case focused:
		pt.StrokePath(curve(), 5.5, accent.Alpha(0.14))
		pt.StrokePath(curve(), 1.8, accent.Alpha(0.55))
		if !pt.ReduceMotion() {
			pt.AnimationFrameRate(runFPS)
			paintCurvePulse(pt, curve(), accent, seq, 1400)
		}
	case cond:
		pt.StrokePath(curve().Dash(0, 5, 4), 1.5, pal.Attention.Alpha(0.7))
		if !pt.ReduceMotion() {
			pt.AnimationFrameRate(runFPS)
			paintCurvePulse(pt, curve(), pal.Attention, seq, 2200)
		}
	default:
		pt.StrokePath(curve(), 1.5, pal.Text.Alpha(0.22))
		if !pt.ReduceMotion() {
			pt.AnimationFrameRate(runFPS)
			paintCurvePulse(pt, curve(), pal.Accent.Alpha(0.65), seq, 2400)
		}
	}

	// Source port dot and target arrowhead.
	portCol := pal.Text.Alpha(0.24)
	if focused {
		portCol = accent
	} else if !highlighted {
		portCol = pal.Text.Alpha(0.1)
	} else if cond {
		portCol = pal.Attention.Alpha(0.75)
	}

	var pOut ui.Path
	pOut.Circle(x1, y1, 2.5)
	pt.FillPath(&pOut, portCol)

	arrow := (&ui.Path{}).MoveTo(x2-6, y2-3.5).LineTo(x2-0.5, y2).LineTo(x2-6, y2+3.5).Close()
	pt.FillPath(arrow, portCol)
}

func paintCurvePulse(pt *ui.Painter, path *ui.Path, col s.Color, seq int, periodMs int64) {
	phase := (pt.Now().UnixMilli() + int64(seq)*210) % periodMs
	t := float32(phase) / float32(periodMs)
	// Ease-in-out glide.
	t = t * t * (3 - 2*t)
	const seg = 0.24
	a := max(t-seg, 0)
	b := min(t, 1)
	if b-a < 0.02 {
		return
	}
	pt.StrokePath(path.Trim(a, b), 2.2, col.Alpha(0.45))
	head := max(b-0.06, a)
	pt.StrokePath(path.Trim(head, b), 2.6, col)
}

func (p *Page) blueprintNode(st workflowplan.Step, x, y float32, selected, highlighted bool) {
	step := st
	mark := p.stepAccentMark(step)
	as := p.resolveTarget(step.Bot, step.Runtime, step.Machine, step.DynamicBot || step.DynamicRuntime)
	svg := p.stepIcon(step)

	sub := bpStepSubtitle(step, as)
	opacity := float32(1)
	if !highlighted {
		opacity = 0.42
	}

	b := ui.ButtonBase().Key("bp-"+step.ID).Label(step.Label).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(bpNodeW), s.Height(bpNodeH),
		s.Radius(12), s.Padding(9, 10, 9, 12), s.Direction(s.Vertical), s.Justify(s.SpaceBetween), s.Align(s.Stretch),
		s.BorderWidth(1), s.Opacity(opacity),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if selected {
				col := pal.Accent
				if step.Kind == workflowplan.KindAsk {
					col = pal.Attention
				}
				return s.Of(
					s.Background(pal.Card),
					s.BorderColor(col.Alpha(0.8)),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 20, Spread: -3, Color: col.Alpha(0.32)}),
				)
			}
			border := pal.Divider
			if step.Kind == workflowplan.KindAsk {
				border = pal.Attention.Alpha(0.42)
			}
			return s.Of(
				s.Background(pal.Card),
				s.BorderColor(border),
				s.Shadow(s.BoxShadow{Y: 3, Blur: 12, Spread: -5, Color: pal.RowShadow}),
				s.Hover(s.BorderColor(pal.Accent.Alpha(0.55))),
			)
		}),
	).Draw(func(pt *ui.Painter, r ui.Rect) {
		pal := theme.Peek(pt.Theme())
		// Crisp vertical semantic accent rail inset on the left edge of the card.
		barCol := mark.Color(pal)
		if mark == widget.MarkQuiet {
			barCol = pal.TextFaint.Alpha(0.45)
		}
		barH := float32(38)
		bar := ui.Rect{X: r.X + 4, Y: r.Y + (r.H-barH)/2, W: 3, H: barH}
		pt.Fill(bar, barCol.Alpha(0.85), 1.5)
	})

	b.Children(func() {
		// Top row: icon well + title/sub + live status LED or fan-out pill.
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(
				s.Width(28), s.Height(28), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if mark == widget.MarkQuiet {
						return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
					}
					col := mark.Color(pal)
					return s.Of(s.Background(col.Alpha(0.14)), s.TextColor(col))
				}),
			).Children(func() {
				ui.Icon(svg).Style(s.Width(14), s.Height(14))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(step.Label).Style(
					theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"),
				)
				ui.Text(sub).Style(
					theme.FontSize(11), s.TextColor(theme.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			})
			bpNodeCornerBadge(step, as)
		})

		// Bottom micro-telemetry strip inside the card.
		ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
			shown := 0
			if step.Kind == workflowplan.KindReply {
				bpMicroChip("↻ "+locales.WorkflowKindReply(), widget.MarkAccent)
				shown++
			}
			if step.SchemaName != "" {
				bpMicroChip("{"+step.SchemaName+"}", widget.MarkAccent)
				shown++
			}
			if step.Kind == workflowplan.KindAsk && len(step.Options) > 0 {
				limit := min(len(step.Options), 2)
				for _, opt := range step.Options[:limit] {
					bpMicroChip(opt, widget.MarkWarn)
					shown++
				}
				if len(step.Options) > limit {
					bpMicroChip(fmt.Sprintf("+%d", len(step.Options)-limit), widget.MarkQuiet)
				}
			}
			if step.FanOut && shown < 2 {
				lbl := "×N"
				if step.FanOutOver != "" {
					lbl += " " + step.FanOutOver
				}
				bpMicroChip(lbl, widget.MarkAccent)
				shown++
			}
			if step.Conditional && shown < 2 {
				bpMicroChip("if", widget.MarkWarn)
				shown++
			}
			if shown == 0 {
				if step.Project != "" {
					bpMicroChip(step.Project, widget.MarkQuiet)
				} else if step.Prompt != "" && step.Prompt != step.Label {
					ui.Text(step.Prompt).Style(
						theme.FontSize(10.5), s.TextColor(theme.TextFaint),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
				} else {
					bpMicroChip(stepKindLabel(step.Kind), widget.MarkQuiet)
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

func bpStepSubtitle(st workflowplan.Step, as botStatus) string {
	switch st.Kind {
	case workflowplan.KindTask, workflowplan.KindReply:
		target := stepTargetLabel(st)
		if target == "" {
			return stepKindLabel(st.Kind)
		}
		if as.Dynamic {
			return target + " · " + locales.WorkflowDynamicBot()
		}
		if as.Direct {
			status := locales.Offline()
			if as.Online {
				status = locales.Online()
			}
			return fmt.Sprintf("%s · %s · %s", as.Runtime, locales.SessionDirectTag(), status)
		}
		if as.Found {
			status := locales.Offline()
			if as.Online {
				status = locales.Online()
			}
			return fmt.Sprintf("%s · %s · %s", as.Bot.Name, as.Bot.Runtime, status)
		}
		return target + " · " + locales.WorkflowBotMissing()
	case workflowplan.KindAsk:
		if len(st.Options) > 0 {
			return locales.WorkflowHumanGate() + " · " + locales.WorkflowOptionCount(len(st.Options))
		}
		return locales.WorkflowHumanGate()
	case workflowplan.KindSleep:
		if st.Duration != "" {
			return locales.WorkflowKindSleep() + " · " + st.Duration
		}
		return locales.WorkflowKindSleep()
	default:
		return stepKindLabel(st.Kind)
	}
}

func bpNodeCornerBadge(st workflowplan.Step, as botStatus) {
	switch {
	case st.FanOut:
		ui.Text("×N").Style(
			s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(600), s.NoShrink(true),
			s.Padding(1, 5), s.Radius(5),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.Background(pal.Accent.Alpha(0.14)), s.TextColor(pal.Accent))
			}),
		)
	case st.Kind == workflowplan.KindTask || st.Kind == workflowplan.KindReply:
		if stepTargetLabel(st) == "" || as.Dynamic {
			return
		}
		online := as.Found && as.Online
		ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
			pal := theme.Peek(pt.Theme())
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			if online {
				var ring ui.Path
				ring.Circle(cx, cy, 5.5)
				pt.FillPath(&ring, pal.Success.Alpha(0.2))
				var dot ui.Path
				dot.Circle(cx, cy, 3)
				pt.FillPath(&dot, pal.Success)
				return
			}
			var ring ui.Path
			ring.Circle(cx, cy, 3.8)
			pt.StrokePath(&ring, 1.5, pal.Attention)
		})
	case st.Kind == workflowplan.KindAsk:
		ui.Box().Style(
			s.Width(16), s.Height(16), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.Background(pal.Attention.Alpha(0.18)), s.TextColor(pal.Attention))
			}),
		).Children(func() {
			ui.Text("?").Style(theme.FontSize(10.5), s.FontWeight(700))
		})
	}
}

func bpMicroChip(label string, m widget.Mark) {
	ui.Text(label).Style(
		s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(118),
		s.Padding(1, 6), s.Radius(5),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if m == widget.MarkQuiet {
				return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
			}
			col := m.Color(pal)
			return s.Of(s.Background(col.Alpha(0.12)), s.TextColor(col))
		}),
	)
}

func bpBeacon(key, label string, start bool, x, y float32) {
	ui.Row().Key(key).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(bpBeaconW), s.Height(bpBeaconH),
		s.Radius(16), s.Gap(6), s.Align(s.Center), s.Justify(s.Center),
		s.Background(theme.Card), s.BorderWidth(1), s.BorderColor(theme.Divider),
	).Children(func() {
		if start {
			widget.Dot(widget.MarkGood)
		} else {
			widget.Dot(widget.MarkAccent)
		}
		ui.Text(label).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextMuted), s.SingleLine(true))
	})
}

func bpPhaseHeader(i int, title, detail string, planned bool, x float32) {
	ink := theme.TextMuted
	if planned {
		ink = theme.TextFaint
	}
	ui.Row().Key(fmt.Sprintf("bp-phase-%d", i)).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(bpPadY-2), s.Gap(7), s.Align(s.Center),
	).Children(func() {
		ui.Text(title).Style(theme.FontSize(12), s.FontWeight(600), s.TextColor(ink), s.SingleLine(true))
		if detail != "" {
			ui.Text(detail).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true))
		} else if planned {
			ui.Text(locales.WorkflowPlanned()).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true))
		}
	})
}

func bpLoopHeader(lf bpLoopFrame, y float32) {
	ui.Row().Key("bp-loop-head-"+lf.loop.ID).Style(
		s.Position(s.Absolute), s.Left(lf.left+12), s.Top(y+8), s.Gap(6), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icon.Reload).Style(s.Width(12), s.Height(12), s.TextColor(theme.Accent), s.NoShrink(true))
		ui.Text(lf.loop.Name).Style(theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
		if lf.loop.MaxRounds > 0 {
			widget.Chip(locales.WorkflowLoopUpTo(lf.loop.MaxRounds), widget.MarkAccent)
		} else if lf.loop.MaxExpr != "" {
			widget.Chip(lf.loop.MaxExpr, widget.MarkAccent)
		}
	})
}

func shortLoopCond(l workflowplan.LoopGroup) string {
	c := strings.TrimSpace(l.Condition)
	if c == "" {
		return ""
	}
	if l.MaxRounds > 0 {
		// Strip redundant round-bound clauses when MaxRounds is already displayed.
		var kept []string
		for _, part := range strings.Split(c, "&&") {
			p := strings.TrimSpace(part)
			if strings.Contains(p, "<=") || strings.Contains(p, "< ") {
				continue
			}
			if p != "" {
				kept = append(kept, p)
			}
		}
		if len(kept) > 0 {
			return strings.Join(kept, " && ")
		}
		return ""
	}
	return c
}

func bpLoopReturnChip(lf bpLoopFrame, y float32) {
	label := shortLoopCond(lf.loop)
	if label == "" {
		if lf.loop.MaxRounds > 0 {
			label = locales.WorkflowLoopUpTo(lf.loop.MaxRounds)
		} else {
			label = lf.loop.Name
		}
	}
	ui.Row().Key("bp-loop-ret-"+lf.loop.ID).Style(
		s.Position(s.Absolute), s.Left(lf.left), s.Width(lf.right-lf.left),
		s.Top(y), s.Justify(s.Center),
	).Children(func() {
		ui.Text("↻ "+label).Style(
			s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(600), s.TextColor(theme.Accent),
			s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(max(lf.right-lf.left-24, 80)),
			s.Padding(2, 9), s.Radius(10),
			s.Background(theme.Card), s.BorderWidth(1),
			s.BorderColor(func() s.Color { return theme.For().Accent.Alpha(0.38) }),
		)
	})
}

func bpCondTag(i int, label string, cx, cy float32, dimmed bool) {
	const w = float32(116)
	op := float32(1)
	if dimmed {
		op = 0.28
	}
	ui.Row().Key(fmt.Sprintf("bp-cond-%d", i)).Style(
		s.Position(s.Absolute), s.Left(cx-w/2), s.Top(cy), s.Width(w),
		s.Justify(s.Center), s.Opacity(op),
	).Children(func() {
		ui.Text(label).Style(
			s.Font("monospace"), theme.FontSize(10), s.FontWeight(600), s.TextColor(theme.Attention),
			s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(w),
			s.Padding(1, 6), s.Radius(7), s.Background(theme.Card),
			s.BorderWidth(1), s.BorderColor(func() s.Color { return theme.For().Attention.Alpha(0.4) }),
		)
	})
}

func bpGhostNode(title, detail string, x, y float32) {
	ui.Row().Key("bp-ghost-"+title).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(bpNodeW), s.Height(bpNodeH),
		s.Padding(0, 14), s.Gap(10), s.Align(s.Center),
	).Draw(func(pt *ui.Painter, r ui.Rect) {
		pal := theme.Peek(pt.Theme())
		pt.StrokeDashed(r, pal.TextFaint.Alpha(0.55), 12, 1.2)
	}).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(title).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
			sub := detail
			if sub == "" {
				sub = locales.WorkflowPlanned()
			}
			ui.Text(sub).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
}

var _ = math.Abs
