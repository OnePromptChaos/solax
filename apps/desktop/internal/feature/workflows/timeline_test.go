package workflows

import (
	"slices"
	"testing"
	"time"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestBuildTimelinePhases(t *testing.T) {
	w := sampleRun(time.Now(), "wfl_1")
	tl := buildTimeline(w)
	var titles []string
	for _, p := range tl.phases {
		titles = append(titles, p.title)
	}
	if !slices.Equal(titles, []string{"Code", "Review", "Ship"}) || !tl.phases[2].planned || tl.phases[1].detail != "Up to 5 rounds" {
		t.Fatalf("phases = %+v", tl.phases)
	}
	ask := tl.phases[1].steps[3]
	if ask.Kind != "ask" || ask.state != "ask" || !ask.waiting() {
		t.Fatalf("ask = %+v", ask)
	}

	w.Steps[4].Phase = ""
	if tl := buildTimeline(w); len(tl.phases[1].steps) != 4 {
		t.Fatalf("a step with no phase left Review: %+v", tl.phases)
	}

	w.State = "done"
	if tl := buildTimeline(w); len(tl.phases) != 3 || phaseState(tl, tl.phases[2]) != "unreached" {
		t.Fatalf("a done run hides the phase it did not reach: %+v", tl.phases)
	}
}

func TestWithPlan(t *testing.T) {
	step := func(phase string) protocol.WorkflowStep {
		return protocol.WorkflowStep{Kind: "task", Phase: phase, State: "done"}
	}
	plan := []protocol.WorkflowPhase{{Title: "Plan"}, {Title: "Build"}, {Title: "Test", Detail: "go test"}, {Title: "Build"}, {Title: "Ship"}}
	w := protocol.Workflow{State: "running", Meta: protocol.WorkflowMeta{Phases: plan},
		Steps: []protocol.WorkflowStep{step("Plan"), step("Extra"), step("Test")}}
	tl := buildTimeline(w)
	var got []string
	for _, ph := range tl.phases {
		got = append(got, ph.title+":"+phaseState(tl, ph))
	}
	want := []string{"Plan:done", "Extra:done", "Build:skipped", "Test:done", "Ship:planned"}
	if !slices.Equal(got, want) || tl.phases[3].detail != "go test" {
		t.Fatalf("phases = %v, want %v", got, want)
	}

	w.State = "failed"
	if tl := buildTimeline(w); phaseState(tl, tl.phases[4]) != "unreached" || phaseState(tl, tl.phases[2]) != "skipped" {
		t.Fatalf("failed run phases = %+v", tl.phases)
	}
}

func TestBuildTimelineStopped(t *testing.T) {
	w := sampleRun(time.Now(), "wfl_3")
	w.State, w.UpdatedAt = "cancelled", w.CreatedAt.Add(5*time.Minute)
	tl := buildTimeline(w)
	s := tl.phases[1].steps[0]
	if s.state != "stopped" || s.waiting() || s.to != 5*time.Minute {
		t.Fatalf("step = %+v", s)
	}
	if got := tl.elapsed(time.Now().Add(time.Hour)); got != 5*time.Minute {
		t.Fatalf("elapsed = %v, want the length of the run", got)
	}
}

func TestRepliesAsRounds(t *testing.T) {
	st := func(kind, target string) tlStep {
		return tlStep{WorkflowStep: protocol.WorkflowStep{Kind: kind, Target: target}}
	}
	steps := []tlStep{
		st("agents", ""), st("task", "a"), st("task", "b"), st("reply", "a"), st("recall", "x"),
		st("reply", "b"), st("reply", "a"), st("task", "c"),
	}
	repliesAsRounds(steps)
	var got []int
	for _, s := range steps {
		got = append(got, s.round)
	}
	if want := []int{0, 1, 1, 2, 2, 2, 3, 0}; !slices.Equal(got, want) {
		t.Fatalf("rounds = %v, want %v", got, want)
	}

	if tl := buildTimeline(sampleRun(time.Now(), "wfl_4")); tl.phases[1].steps[2].round != 2 {
		t.Fatalf("failed run rounds = %+v", tl.phases[1].steps)
	}
}

func TestLoopBlocks(t *testing.T) {
	now := time.Now()
	tl := buildTimeline(sampleRun(now, "wfl_1"))
	bs := blocks(tl.phases[1].steps)
	if len(bs) != 2 || !bs[0].inLoop || bs[0].loop != "fix" || len(bs[0].steps) != 3 || bs[1].inLoop {
		t.Fatalf("blocks = %+v", bs)
	}
	rs := bs[0].rounds(tl, now)
	if len(rs) != 2 || rs[1].n != 2 || rs[1].from != 4*time.Minute+15*time.Second || rs[1].to != 7*time.Minute+46*time.Second {
		t.Fatalf("rounds = %+v", rs)
	}
	if n, most := bs[0].lastRound(); n != 2 || most != 3 || bs[0].loopState() != "done" {
		t.Fatalf("last round = %d of %d, state %s", n, most, bs[0].loopState())
	}

	live := buildTimeline(sampleRun(now, "wfl_3"))
	lb := blocks(live.phases[1].steps)[0]
	if lb.loopState() != "live" || !lb.rounds(live, now)[0].waiting || live.liveRound() != locales.WorkflowRoundOf(1, 3) {
		t.Fatalf("live loop = %+v, round %q", lb, live.liveRound())
	}
}

func TestStages(t *testing.T) {
	sec := func(n int) time.Duration { return time.Duration(n) * time.Second }
	st := func(from, to int, state string) tlStep {
		return tlStep{state: state, from: sec(from), to: sec(to)}
	}
	got := stages([]tlStep{st(0, 5, "done"), st(5, 20, "done"), st(6, 9, "done"), st(20, 20, "live"), st(21, 21, "live")})
	var sizes []int
	for _, g := range got {
		sizes = append(sizes, len(g))
	}
	if !slices.Equal(sizes, []int{1, 2, 2}) {
		t.Fatalf("stages = %v", sizes)
	}
	if got := span(2*time.Minute + 14*time.Second); got != locales.DurationMinutesSeconds(2, 14) {
		t.Fatalf("span = %q", got)
	}
}

func TestGraphCols(t *testing.T) {
	cols, loops := graphCols(buildTimeline(sampleRun(time.Now(), "wfl_3")))
	if len(cols) != 4 || len(cols[2].steps) != 2 || cols[2].loop != 0 || !cols[3].plan {
		t.Fatalf("cols = %+v", cols)
	}
	if len(loops) != 1 || !slices.Equal(loops[0].rounds, []int{1}) {
		t.Fatalf("loops = %+v", loops)
	}
	_, loops = graphCols(buildTimeline(sampleRun(time.Now(), "wfl_1")))
	if len(loops) != 1 || !slices.Equal(loops[0].rounds, []int{1, 2}) {
		t.Fatalf("loops = %+v", loops)
	}
}

func TestRailItems(t *testing.T) {
	tl := buildTimeline(sampleRun(time.Now(), "wfl_3"))
	items := railItems(tl, nil)
	var kinds []railKind
	for _, it := range items {
		kinds = append(kinds, it.kind)
	}
	if want := []railKind{railPhase, railPhase, railLoop, railStage, railPhase}; !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if !items[0].folded || items[3].in != "live" || items[2].out != "done" || items[3].out != "future" || items[4].in != "future" {
		t.Fatalf("items = %+v", items)
	}
	if items := railItems(tl, func(name string) bool { return name == "Code" }); items[0].folded || len(items) != 7 {
		t.Fatalf("open Code: items = %+v", items)
	}
}

func TestLinkLoops(t *testing.T) {
	st := func(phase string, round int, state protocol.StepState) protocol.WorkflowStep {
		s := protocol.WorkflowStep{Kind: "task", Phase: phase, State: state, Round: round}
		if round > 0 {
			s.Loop, s.MaxRounds = "fix", 3
		}
		return s
	}
	w := protocol.Workflow{State: "running", Steps: []protocol.WorkflowStep{
		st("Code", 0, "done"), st("Code", 1, "done"),
		st("Review", 1, "done"), st("Review", 2, "done"),
		st("Ship", 3, "pending"),
	}}
	tl := buildTimeline(w)
	code, review, ship := tl.phases[0].blocks, tl.phases[1].blocks, tl.phases[2].blocks
	if len(code) != 2 || code[1].cont || !review[0].cont || !ship[0].cont {
		t.Fatalf("blocks = %+v / %+v / %+v", code, review, ship)
	}
	whole := code[1].all()
	if n, most := whole.lastRound(); len(whole.steps) != 4 || n != 3 || most != 3 || whole.loopState() != "live" {
		t.Fatalf("whole loop = %+v", whole)
	}
	if got := tl.liveRound(); got != locales.WorkflowRoundOf(3, 3) {
		t.Fatalf("liveRound = %q", got)
	}
}

func TestGraphScrollX(t *testing.T) {
	step := float32(gNodeW + gGapX)
	placed := make([]gPlaced, 4)
	for i := range placed {
		placed[i] = gPlaced{gCol: gCol{loop: -1}, x: gPad + float32(i)*step}
	}
	end := func(i int) float32 { return placed[i].x + gNodeW + gPad }
	cases := []struct {
		name   string
		frames []gFrame
		focus  int
		view   float32
		want   float32
	}{
		{"no focus starts at 0", nil, -1, 600, 0},
		{"all fits", nil, 2, end(3), 0},
		{"live and next fit with one column of history", nil, 2, end(3) - placed[1].x + gPad, placed[1].x - gPad},
		{"narrow view drops the next column", nil, 2, end(2) - placed[2].x + gPad, placed[2].x - gPad},
		{"a loop frame snaps to its left edge", []gFrame{{loop: 0, left: placed[1].x - gLoopPad}}, 2, end(3) - placed[1].x + gLoopPad + gPad, placed[1].x - gLoopPad - gPad},
		{"too narrow shows the focus from its start", nil, 3, 100, placed[3].x - gPad},
	}
	for _, tc := range cases {
		if got := graphScrollX(placed, tc.frames, tc.focus, tc.view); got != tc.want {
			t.Errorf("%s: x = %v, want %v", tc.name, got, tc.want)
		}
	}

	looped := slices.Clone(placed)
	looped[1].loop, looped[2].loop = 0, 0
	frames := []gFrame{{loop: 0, left: looped[1].x - gLoopPad}}
	cases = []struct {
		name   string
		frames []gFrame
		focus  int
		view   float32
		want   float32
	}{
		{"keeps the whole loop before the next column", frames, 2, end(2) - frames[0].left + gPad, frames[0].left - gPad},
		{"adds the next column when the loop and it fit", frames, 2, end(3) - frames[0].left + gPad, frames[0].left - gPad},
	}
	for _, tc := range cases {
		if got := graphScrollX(looped, tc.frames, tc.focus, tc.view); got != tc.want {
			t.Errorf("%s: x = %v, want %v", tc.name, got, tc.want)
		}
	}
}
