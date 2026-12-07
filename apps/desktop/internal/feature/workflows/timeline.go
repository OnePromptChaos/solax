package workflows

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

type tlStep struct {
	protocol.WorkflowStep
	state    string
	from, to time.Duration
	round    int
}

func (s tlStep) waiting() bool { return s.state == "live" || s.state == "ask" }

type tlPhase struct {
	title, detail string
	steps         []tlStep
	blocks        []tlBlock
	planned       bool
	passed        bool
}

type timeline struct {
	start, end time.Time
	state      string
	live       bool
	phases     []tlPhase
}

func (tl timeline) elapsed(now time.Time) time.Duration {
	if !tl.live {
		now = tl.end
	}
	return max(now.Sub(tl.start), 0)
}

func (tl timeline) to(s tlStep, now time.Time) time.Duration {
	if s.waiting() {
		return max(tl.elapsed(now), s.from)
	}
	return s.to
}

func buildTimeline(w protocol.Workflow) timeline {
	tl := timeline{start: w.CreatedAt, end: w.UpdatedAt, state: string(w.State), live: w.State.Active()}
	steps := make([]tlStep, 0, len(w.Steps))
	for _, st := range w.Steps {
		s := tlStep{WorkflowStep: st, state: string(st.State), round: st.Round}
		if st.State == protocol.StepPending {
			switch {
			case !tl.live:
				s.state = "stopped"
			case st.Kind == "ask":
				s.state = "ask"
			default:
				s.state = "live"
			}
		}
		s.from = offset(tl.start, st.CreatedAt)
		s.to = max(offset(tl.start, st.UpdatedAt), s.from)
		if s.state == "stopped" {
			s.to = max(offset(tl.start, tl.end), s.from)
		}
		if st.Loop == "" {
			s.round = 0
		}
		steps = append(steps, s)
	}
	if !slices.ContainsFunc(steps, func(s tlStep) bool { return s.Loop != "" }) {
		repliesAsRounds(steps)
	}

	phase, at := "", map[string]int{}
	for _, s := range steps {
		if s.Phase != "" {
			phase = s.Phase
		}
		i, ok := at[phase]
		if !ok {
			i = len(tl.phases)
			at[phase] = i
			tl.phases = append(tl.phases, tlPhase{title: phase})
		}
		tl.phases[i].steps = append(tl.phases[i].steps, s)
	}
	for i := range tl.phases {
		tl.phases[i].blocks = blocks(tl.phases[i].steps)
	}
	linkLoops(tl.phases)
	tl.phases = withPlan(tl.phases, w.Meta.Phases)
	return tl
}

func withPlan(seen []tlPhase, plan []protocol.WorkflowPhase) []tlPhase {
	if len(plan) == 0 {
		return seen
	}
	at := make(map[string]int, len(seen))
	for i, ph := range seen {
		at[ph.title] = i
	}
	before := map[int][]tlPhase{}
	used := map[string]bool{}
	var wait []tlPhase
	for _, p := range plan {
		if used[p.Title] {
			continue
		}
		used[p.Title] = true
		i, ok := at[p.Title]
		if !ok {
			wait = append(wait, tlPhase{title: p.Title, detail: p.Detail, planned: true})
			continue
		}
		seen[i].detail = p.Detail
		for k := range wait {
			wait[k].passed = true
		}
		before[i] = append(before[i], wait...)
		wait = nil
	}
	out := make([]tlPhase, 0, len(seen)+len(plan))
	for i, ph := range seen {
		out = append(out, before[i]...)
		out = append(out, ph)
	}
	return append(out, wait...)
}

func offset(start, t time.Time) time.Duration {
	if t.IsZero() {
		return 0
	}
	return max(t.Sub(start), 0)
}

func repliesAsRounds(steps []tlStep) {
	replied := map[string]bool{}
	for _, s := range steps {
		if s.Kind == "reply" {
			replied[s.Target] = true
		}
	}
	if len(replied) == 0 {
		return
	}
	n := map[string]int{}
	first, last := -1, -1
	for i := range steps {
		s := &steps[i]
		switch {
		case s.Kind == "task" && replied[s.Target]:
			s.round = 1
		case s.Kind == "reply":
			n[s.Target]++
			s.round = n[s.Target] + 1
		default:
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	for i := first + 1; i <= last; i++ {
		if steps[i].round == 0 {
			steps[i].round = steps[i-1].round
		}
	}
}

type tlBlock struct {
	loop   string
	inLoop bool
	steps  []tlStep
	cont   bool
	whole  []tlStep
}

func (b tlBlock) all() tlBlock {
	if b.whole != nil {
		b.steps = b.whole
	}
	return b
}

func linkLoops(phases []tlPhase) {
	var head *tlBlock
	for i := range phases {
		bs := phases[i].blocks
		if len(bs) == 0 {
			continue
		}
		if b := &bs[0]; head != nil && b.inLoop && b.loop == head.loop {
			b.cont = true
			head.whole = append(head.whole, b.steps...)
			if len(bs) > 1 {
				head = nil
			}
		} else {
			head = nil
		}
		if last := &bs[len(bs)-1]; last.inLoop && !last.cont {
			head = last
			head.whole = slices.Clone(last.steps)
		}
	}
}

func blocks(steps []tlStep) []tlBlock {
	var out []tlBlock
	for _, s := range steps {
		in := s.round > 0
		if n := len(out); in && n > 0 && out[n-1].inLoop && out[n-1].loop == s.Loop {
			out[n-1].steps = append(out[n-1].steps, s)
			continue
		}
		out = append(out, tlBlock{loop: s.Loop, inLoop: in, steps: []tlStep{s}})
	}
	return out
}

type tlRound struct {
	n        int
	from, to time.Duration
	waiting  bool
}

func (b tlBlock) rounds(tl timeline, now time.Time) []tlRound {
	var out []tlRound
	for _, s := range b.steps {
		to := tl.to(s, now)
		i := slices.IndexFunc(out, func(r tlRound) bool { return r.n == s.round })
		if i < 0 {
			out = append(out, tlRound{n: s.round, from: s.from, to: to, waiting: s.waiting()})
			continue
		}
		r := &out[i]
		r.from, r.to, r.waiting = min(r.from, s.from), max(r.to, to), r.waiting || s.waiting()
	}
	slices.SortFunc(out, func(a, b tlRound) int { return a.n - b.n })
	return out
}

func (b tlBlock) loopState() string {
	st := "done"
	for _, s := range b.steps {
		switch {
		case s.state == "failed":
			return "failed"
		case s.waiting():
			st = "live"
		}
	}
	return st
}

func (b tlBlock) lastRound() (n, most int) {
	for _, s := range b.steps {
		n, most = max(n, s.round), max(most, s.MaxRounds)
	}
	return n, most
}

func span(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm", s/3600, s/60%60)
}

func stages(steps []tlStep) [][]tlStep {
	var out [][]tlStep
	for _, s := range steps {
		if n := len(out); n > 0 && out[n-1][0].round == s.round && s.from < stageEnd(out[n-1]) {
			out[n-1] = append(out[n-1], s)
			continue
		}
		out = append(out, []tlStep{s})
	}
	return out
}

func stageEnd(stage []tlStep) time.Duration {
	end := time.Duration(math.MaxInt64)
	for _, s := range stage {
		if !s.waiting() {
			end = min(end, s.to)
		}
	}
	return end
}
