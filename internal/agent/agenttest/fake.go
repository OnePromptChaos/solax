package agenttest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/slash"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

var FakeCaps = protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeInterrupt: true, protocol.ModeCommand: true}}

type FakeRuntime struct {
	KindV      protocol.Kind
	Reply      func(spec agent.SessionSpec, text string) string
	Reject     func(in protocol.Input) error
	Silent     func(in protocol.Input) bool
	SetConfig  func(sessionID, configID, value string) (agent.SessionConfig, error)
	Commands   []command.Command
	TurnDelay  time.Duration
	StartDelay time.Duration
	Steer      bool
	FollowUp   bool
	RefuseTurn bool

	StuckOnClose bool
	CloseErr     error

	mu         sync.Mutex
	starts     []agent.SessionSpec
	sent       []string
	inputs     []protocol.Input
	interrupts int
}

func (d *FakeRuntime) Kind() protocol.Kind { return d.KindV }

func (d *FakeRuntime) Fingerprint() string { return "" }

func (d *FakeRuntime) Probe(context.Context) (agent.Probe, error) {
	return agent.Probe{OK: true, Version: "fake", Caps: d.Caps(), Commands: append([]command.Command(nil), d.Commands...)}, nil
}

func (d *FakeRuntime) Caps() protocol.Caps {
	native := map[protocol.InputMode]bool{}
	for m, ok := range FakeCaps.Native {
		native[m] = ok
	}
	native[protocol.ModeSteer] = d.Steer
	native[protocol.ModeFollowUp] = d.FollowUp
	return protocol.Caps{Native: native}
}

func (d *FakeRuntime) Starts() []agent.SessionSpec {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]agent.SessionSpec(nil), d.starts...)
}

func (d *FakeRuntime) Sent() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.sent...)
}

func (d *FakeRuntime) Inputs() []protocol.Input {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]protocol.Input(nil), d.inputs...)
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
	s := &fakeSession{d: d, spec: spec, em: agent.NewEmitter(spec.SessionID), ref: protocol.SessionRef{Kind: d.KindV, NativeID: "native-" + spec.SessionID}}
	s.em.Emit(agent.SessionStarted(s.ref, spec.Model, d.Commands)...)
	return s, nil
}

type fakeSession struct {
	d    *FakeRuntime
	spec agent.SessionSpec
	em   *agent.Emitter

	mu         sync.Mutex
	ref        protocol.SessionRef
	turns      int
	busy       bool
	compacting bool
	steered    []protocol.Input
	closed     bool
}

func (s *fakeSession) Ref() protocol.SessionRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ref
}
func (s *fakeSession) Caps() protocol.Caps           { return s.d.Caps() }
func (s *fakeSession) Events() <-chan protocol.Event { return s.em.Events() }
func (s *fakeSession) Emitted() uint64               { return s.em.Emitted() }

func (s *fakeSession) SetConfig(_ context.Context, configID, value string) (agent.SessionConfig, error) {
	if s.d.SetConfig == nil {
		return agent.SessionConfig{}, errors.ErrUnsupported
	}
	cfg, err := s.d.SetConfig(s.spec.SessionID, configID, value)
	if err != nil {
		return agent.SessionConfig{}, err
	}
	if cfg.Model != "" || cfg.Effort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(cfg.Model, cfg.Effort)))
	}
	return cfg, nil
}

func (s *fakeSession) Send(ctx context.Context, in protocol.Input) (agent.Accepted, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Mode == protocol.ModeInterrupt {
		s.d.mu.Lock()
		s.d.interrupts++
		s.d.mu.Unlock()
		return agent.Accepted{}, nil
	}
	if s.d.Reject != nil {
		if err := s.d.Reject(in); err != nil {
			if s.d.RefuseTurn && in.Mode == protocol.ModePrompt {
				s.turns++
				turn := fmt.Sprintf("turn-%d", s.turns)
				s.em.Emit(protocol.NewEvent(turn, protocol.Running(protocol.CauseInput)), protocol.NewEvent(turn, protocol.Failed(err.Error(), nil)))
			}
			return agent.Accepted{}, err
		}
	}
	s.d.mu.Lock()
	s.d.sent = append(s.d.sent, string(in.Mode)+":"+in.Text())
	s.d.inputs = append(s.d.inputs, in)
	s.d.mu.Unlock()
	if s.d.Silent != nil && s.d.Silent(in) {
		return agent.Accepted{}, nil
	}
	switch {
	case in.Mode == protocol.ModeSteer && s.d.Steer, in.Mode == protocol.ModeFollowUp && s.d.FollowUp:
		if !s.busy {
			return agent.Accepted{}, fmt.Errorf("fake: %s while idle", in.Mode)
		}
		s.steered = append(s.steered, in)
		return agent.Accepted{}, nil
	case in.Mode == protocol.ModeCommand:
		if s.busy || s.compacting {
			return agent.Accepted{}, fmt.Errorf("fake: command while busy")
		}
		reset := func(_ context.Context, call slash.Call) (agent.Accepted, error) {
			s.turns++
			s.ref = protocol.SessionRef{Kind: s.d.KindV, NativeID: fmt.Sprintf("native-%s-%d", s.spec.SessionID, s.turns)}
			s.em.Emit(agent.CommandStarted(call.ID, call.Input.Text())...)
			s.em.Emit(append(agent.SessionReset(s.ref, s.spec.Model, s.d.Commands), agent.CommandEnded(call.ID))...)
			return agent.Accepted{Handled: true}, nil
		}
		rt := slash.Router{
			Kind:     s.d.KindV,
			Commands: func() []command.Command { return s.d.Commands },
			Handlers: map[string]slash.Handler{
				"new":   reset,
				"clear": reset,
				"compact": func(_ context.Context, call slash.Call) (agent.Accepted, error) {
					s.compacting = true
					s.em.Emit(agent.CommandStarted(call.ID, call.Input.Text())...)
					go s.compact(call.ID)
					return agent.Accepted{}, nil
				},
			},
			Fallback: func(_ context.Context, call slash.Call) (agent.Accepted, error) {
				s.busy = true
				s.turns++
				turn := fmt.Sprintf("turn-%d", s.turns)
				s.em.Emit(protocol.NewEvent("", protocol.UserMessage(call.ID, call.Input.Text())))
				go s.run(turn, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt(call.CanonicalText(), call.Input.Ref(), call.Input.Images()...)})
				return agent.Accepted{}, nil
			},
		}
		return rt.Dispatch(ctx, in.Ref(), in, s.em, nil)
	}
	if in.Mode != protocol.ModePrompt {
		return agent.Accepted{}, fmt.Errorf("fake: mode %q not native", in.Mode)
	}
	if s.busy || s.compacting {
		return agent.Accepted{}, fmt.Errorf("fake: prompt while busy")
	}
	s.busy = true
	s.turns++
	turn := fmt.Sprintf("turn-%d", s.turns)
	s.em.Emit(protocol.NewEvent("", protocol.UserMessage(in.Ref(), in.Text())))
	go s.run(turn, in)
	return agent.Accepted{}, nil
}

func (s *fakeSession) run(turn string, in protocol.Input) {
	time.Sleep(s.d.StartDelay)
	s.em.Emit(protocol.NewEvent(turn, protocol.Running(protocol.CauseInput)))
	time.Sleep(s.d.TurnDelay)
	s.mu.Lock()
	steered := s.steered
	s.steered = nil
	s.mu.Unlock()
	parts := []string{agent.InlineReminders(in)}
	for _, st := range steered {
		parts = append(parts, agent.InlineReminders(st))
		s.em.Emit(protocol.NewEvent(turn, protocol.UserMessage(st.Ref(), st.Text())))
	}
	prompt := strings.Join(parts, "\n\n")
	text := "ok"
	if s.d.Reply != nil {
		text = s.d.Reply(s.spec, prompt)
	}
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
	s.em.Emit(
		protocol.NewEvent(turn, protocol.AgentMessage(turn+":msg", text)),
		protocol.NewEvent(turn, protocol.EndTurn(text, nil)),
	)
}

func (s *fakeSession) compact(turn string) {
	s.mu.Lock()
	id := fmt.Sprintf("compact-%d", s.turns)
	s.mu.Unlock()
	s.em.Emit(protocol.NewEvent(turn, protocol.Compaction(id, acp.CompactionStatusInProgress, "")))
	time.Sleep(s.d.TurnDelay)
	s.mu.Lock()
	s.compacting = false
	s.mu.Unlock()
	s.em.Emit(protocol.NewEvent(turn, protocol.Compaction(id, acp.CompactionStatusCompleted, "")), agent.CommandEnded(turn))
}

func (s *fakeSession) Close(context.Context) error {
	if s.d.StuckOnClose {
		return s.d.CloseErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.em.Emit(agent.SessionExited(s.ref, 0, "closed"))
		s.em.Close()
	}
	return nil
}
