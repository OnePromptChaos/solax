package agenttest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/ir"
)

var FakeCaps = ir.Caps{Native: map[ir.InputMode]bool{ir.ModePrompt: true, ir.ModeInterrupt: true}}

type FakeRuntime struct {
	KindV     ir.Kind
	Reply     func(spec agent.SessionSpec, text string) string
	TurnDelay time.Duration
	Steer     bool

	mu         sync.Mutex
	starts     []agent.SessionSpec
	interrupts int
}

func (d *FakeRuntime) Kind() ir.Kind { return d.KindV }

func (d *FakeRuntime) Probe(context.Context) (agent.Probe, error) {
	return agent.Probe{OK: true, Version: "fake", Caps: d.Caps()}, nil
}

func (d *FakeRuntime) Caps() ir.Caps {
	if !d.Steer {
		return FakeCaps
	}
	native := map[ir.InputMode]bool{ir.ModeSteer: true}
	for m, ok := range FakeCaps.Native {
		native[m] = ok
	}
	return ir.Caps{Native: native}
}

func (d *FakeRuntime) Starts() []agent.SessionSpec {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]agent.SessionSpec(nil), d.starts...)
}

func (d *FakeRuntime) Interrupts() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.interrupts
}

func (d *FakeRuntime) Start(ctx context.Context, spec agent.SessionSpec) (agent.Session, error) {
	d.mu.Lock()
	d.starts = append(d.starts, spec)
	d.mu.Unlock()
	s := &fakeSession{d: d, spec: spec, em: proc.NewEmitter(spec.SessionID), ref: ir.SessionRef{Kind: d.KindV, NativeID: "native-" + spec.SessionID}}
	s.em.Emit(agent.SessionStarted(s.ref, spec.Model, d.Caps()))
	return s, nil
}

type fakeSession struct {
	d    *FakeRuntime
	spec agent.SessionSpec
	em   *proc.Emitter
	ref  ir.SessionRef

	mu      sync.Mutex
	turns   int
	busy    bool
	steered []string
	closed  bool
}

func (s *fakeSession) Ref() ir.SessionRef      { return s.ref }
func (s *fakeSession) Caps() ir.Caps           { return s.d.Caps() }
func (s *fakeSession) Events() <-chan ir.Event { return s.em.Events() }

func (s *fakeSession) Send(ctx context.Context, in ir.Input) (agent.Accepted, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Mode == ir.ModeInterrupt {
		s.d.mu.Lock()
		s.d.interrupts++
		s.d.mu.Unlock()
		return agent.Accepted{}, nil
	}
	if in.Mode == ir.ModeSteer && s.d.Steer {
		if !s.busy {
			return agent.Accepted{}, fmt.Errorf("fake: steer while idle")
		}
		s.steered = append(s.steered, agent.InlineReminders(in))
		s.em.Emit(agent.UserMessage(in.Ref, in.Text))
		return agent.Accepted{}, nil
	}
	if in.Mode != ir.ModePrompt {
		return agent.Accepted{}, fmt.Errorf("fake: mode %q not native", in.Mode)
	}
	if s.busy {
		return agent.Accepted{}, fmt.Errorf("fake: prompt while busy")
	}
	s.busy = true
	s.turns++
	turn := fmt.Sprintf("turn-%d", s.turns)
	s.em.Emit(agent.UserMessage(in.Ref, in.Text))
	go func() {
		s.em.Emit(agent.TurnStarted(turn, ir.CauseInput))
		time.Sleep(s.d.TurnDelay)
		s.mu.Lock()
		prompt := strings.Join(append([]string{agent.InlineReminders(in)}, s.steered...), "\n\n")
		s.steered = nil
		s.mu.Unlock()
		text := "ok"
		if s.d.Reply != nil {
			text = s.d.Reply(s.spec, prompt)
		}
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
		s.em.Emit(
			agent.ItemCompleted(turn, ir.Item{ID: turn + ":msg", Kind: ir.ItemAgentMessage, Text: text}),
			agent.TurnCompleted(turn, ir.TurnOK, text, nil),
		)
	}()
	return agent.Accepted{}, nil
}

func (s *fakeSession) Resolve(context.Context, string, ir.Decision) error { return nil }

func (s *fakeSession) Close(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.em.Emit(agent.SessionExited(s.ref, 0, "closed"))
		s.em.Close()
	}
	return nil
}
