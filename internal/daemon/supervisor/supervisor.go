package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/session"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

var ErrUnknownSession = errors.New("unknown session")

type Config struct {
	Runtimes  []agent.Runtime
	Prompt    func(role protocol.SessionRole) (string, error)
	Plugin    func(kind ir.Kind) string
	Env       func(e protocol.SessionEnsure) map[string]string
	Workspace func(ctx context.Context, w protocol.Workspace) (string, error)
	MaxSlots  int
	Send      func(ctx context.Context, env protocol.Envelope) error
	Log       *slog.Logger
}

type Supervisor struct {
	cfg  Config
	base context.Context

	mu       sync.Mutex
	sessions map[string]*running
	starting map[string]chan struct{}
	seqs     map[string]uint64
}

type running struct {
	id    string
	sess  agent.Session
	caps  ir.Caps
	super bool

	mu       sync.Mutex
	state    *session.Machine
	queue    *session.Queue
	prompted bool
	active   time.Time
}

func New(base context.Context, cfg Config) *Supervisor {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Workspace == nil {
		cfg.Workspace = func(_ context.Context, w protocol.Workspace) (string, error) { return w.Path, nil }
	}
	return &Supervisor{cfg: cfg, base: base, sessions: map[string]*running{}, starting: map[string]chan struct{}{}, seqs: map[string]uint64{}}
}

func (s *Supervisor) SetMaxSlots(n int) {
	s.mu.Lock()
	s.cfg.MaxSlots = n
	s.mu.Unlock()
}

func (s *Supervisor) Handle(ctx context.Context, env protocol.Envelope) protocol.Ack {
	var err error
	switch env.Type {
	case protocol.TypeSessionEnsure:
		err = s.ensure(ctx, env.Payload)
	case protocol.TypeSessionDeliver:
		err = s.deliver(ctx, env.Payload)
	case protocol.TypeSessionStop:
		err = s.stop(ctx, env.Payload)
	case protocol.TypeSessionResolve:
		err = s.resolve(ctx, env.Payload)
	default:
		err = fmt.Errorf("%w: unknown command %q", errs.ErrInvalid, env.Type)
	}
	if err != nil {
		return protocol.Ack{Error: err.Error()}
	}
	return protocol.Ack{OK: true}
}

func (s *Supervisor) FreeSlots() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.MaxSlots - len(s.sessions) - len(s.starting)
}

func (s *Supervisor) States() map[string]ir.SessionState {
	s.mu.Lock()
	all := maps.Clone(s.sessions)
	s.mu.Unlock()
	out := make(map[string]ir.SessionState, len(all))
	for id, r := range all {
		out[id] = r.state.State()
	}
	return out
}

func (s *Supervisor) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	all := make([]*running, 0, len(s.sessions))
	for _, r := range s.sessions {
		all = append(all, r)
	}
	s.mu.Unlock()
	var out []error
	for _, r := range all {
		if err := r.sess.Close(ctx); err != nil {
			out = append(out, fmt.Errorf("close %s: %w", r.id, err))
		}
	}
	return errors.Join(out...)
}

func (s *Supervisor) ensure(ctx context.Context, payload json.RawMessage) error {
	var e protocol.SessionEnsure
	if err := json.Unmarshal(payload, &e); err != nil || e.SessionID == "" {
		return fmt.Errorf("%w: bad session.ensure", errs.ErrInvalid)
	}
	s.mu.Lock()
	if _, ok := s.sessions[e.SessionID]; ok {
		s.mu.Unlock()
		return nil
	}
	if wait, ok := s.starting[e.SessionID]; ok {
		s.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
		if s.get(e.SessionID) == nil {
			return errors.New("session failed to start")
		}
		return nil
	}
	if len(s.sessions)+len(s.starting) >= s.cfg.MaxSlots {
		victim := s.idlest()
		s.mu.Unlock()
		if victim == nil {
			return fmt.Errorf("%w: no free session slot (max %d)", errs.ErrUnavailable, s.cfg.MaxSlots)
		}
		s.cfg.Log.Info("evicting idle session", "session", victim.id)
		_ = victim.sess.Close(ctx)
		s.mu.Lock()
		delete(s.sessions, victim.id)
		if len(s.sessions)+len(s.starting) >= s.cfg.MaxSlots {
			s.mu.Unlock()
			return fmt.Errorf("%w: no free session slot (max %d)", errs.ErrUnavailable, s.cfg.MaxSlots)
		}
	}
	done := make(chan struct{})
	s.starting[e.SessionID] = done
	s.seqs[e.SessionID] = max(s.seqs[e.SessionID], e.LastSeq)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.starting, e.SessionID)
		s.mu.Unlock()
		close(done)
	}()

	drv, err := agent.Find(s.cfg.Runtimes, e.Runtime)
	if err != nil {
		return err
	}
	var prompt string
	if s.cfg.Prompt != nil {
		if prompt, err = s.cfg.Prompt(e.Role); err != nil {
			return err
		}
	}
	dir, err := s.cfg.Workspace(ctx, e.Workspace)
	if err != nil {
		return err
	}
	spec := agent.SessionSpec{
		SessionID: e.SessionID, Resume: e.Resume, Dir: dir, Model: e.Model,
		Instructions: systemPrompt(prompt, e.Instructions), Options: e.Options,
	}
	if s.cfg.Env != nil {
		spec.Env = s.cfg.Env(e)
	}
	if s.cfg.Plugin != nil && e.Role == protocol.RoleSuper {
		spec.Plugin = s.cfg.Plugin(e.Runtime)
	}
	sess, err := drv.Start(ctx, spec)
	if err != nil && e.Resume != nil {
		s.cfg.Log.Warn("resume failed; starting a new session", "session", e.SessionID, "err", err)
		spec.Resume = nil
		sess, err = drv.Start(ctx, spec)
	}
	if err != nil {
		return err
	}
	r := &running{id: e.SessionID, sess: sess, caps: sess.Caps(), super: e.Role == protocol.RoleSuper,
		state: session.NewMachine(), queue: session.NewQueue(), active: time.Now()}
	s.mu.Lock()
	s.sessions[e.SessionID] = r
	s.mu.Unlock()
	ref := sess.Ref()
	s.report(protocol.SessionStateReport{SessionID: e.SessionID, State: ir.SessionStarting, Ref: &ref})
	go s.pump(r)
	s.cfg.Log.Info("session started", "session", e.SessionID, "agent", e.Agent, "runtime", e.Runtime, "role", e.Role)
	return nil
}

func (s *Supervisor) deliver(ctx context.Context, payload json.RawMessage) error {
	var d protocol.SessionDeliver
	if err := json.Unmarshal(payload, &d); err != nil {
		return fmt.Errorf("%w: bad session.deliver", errs.ErrInvalid)
	}
	r := s.get(d.SessionID)
	if r == nil {
		return fmt.Errorf("%s: %w", d.SessionID, ErrUnknownSession)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = time.Now()
	in := d.Input
	if in.Ref != "" && r.queue.Seen(in.Ref) {
		return nil
	}
	mode, queue := r.route(in.Mode)
	in.Mode = mode
	if queue {
		return r.queue.Push(in)
	}
	return r.send(ctx, in)
}

func (r *running) route(mode ir.InputMode) (_ ir.InputMode, queue bool) {
	if mode != ir.ModeFollowUp && mode != ir.ModePrompt && mode != ir.ModeSteer {
		return mode, false
	}
	if r.idle() {
		return ir.ModePrompt, false
	}
	if mode == ir.ModePrompt {
		mode = ir.ModeFollowUp
	}
	if r.caps.Native[mode] && r.state.State() != ir.SessionStarting {
		return mode, false
	}
	return ir.ModeFollowUp, true
}

func (r *running) idle() bool {
	return r.state.State() == ir.SessionIdle && !r.prompted
}

func (r *running) send(ctx context.Context, in ir.Input) error {
	if !r.caps.Native[in.Mode] {
		return fmt.Errorf("%w: runtime has no mode %q", errs.ErrInvalid, in.Mode)
	}
	if _, err := r.sess.Send(ctx, in); err != nil {
		return err
	}
	r.queue.Remember(in.Ref)
	if in.Mode == ir.ModePrompt {
		r.prompted = true
	}
	return nil
}

func (s *Supervisor) pump(r *running) {
	for e := range r.sess.Events() {
		r.mu.Lock()
		r.active = time.Now()
		if e.Type == ir.TurnStarted || e.Type == ir.TurnCompleted {
			r.prompted = false
		}
		st, err := r.state.Apply(e)
		if err != nil {
			s.cfg.Log.Debug("event out of order", "session", r.id, "type", e.Type, "err", err)
		}
		if st == ir.SessionIdle && !r.prompted {
			s.flush(r)
		}
		r.mu.Unlock()
		s.mu.Lock()
		s.seqs[r.id]++
		e.Seq = s.seqs[r.id]
		s.mu.Unlock()
		ch := protocol.ChannelReliable
		if !e.Type.Reliable() {
			ch = protocol.ChannelLive
		}
		if err := s.cfg.Send(s.base, envelope(protocol.TypeSessionEvent, protocol.SessionEvent{Channel: ch, Event: e})); err != nil {
			s.cfg.Log.Warn("event not queued", "session", r.id, "err", err)
		}
	}
	s.mu.Lock()
	if s.sessions[r.id] == r {
		delete(s.sessions, r.id)
	}
	s.mu.Unlock()
	s.report(protocol.SessionStateReport{SessionID: r.id, State: ir.SessionExited})
	s.cfg.Log.Info("session ended", "session", r.id)
}

func (s *Supervisor) flush(r *running) {
	queued, _ := r.queue.Drain(ir.SessionIdle)
	if len(queued) == 0 {
		return
	}
	in := ir.Input{Mode: ir.ModePrompt, Ref: queued[len(queued)-1].Ref}
	for i, q := range queued {
		if i > 0 {
			in.Text += "\n\n---\n\n"
		}
		in.Text += q.Text
		in.Reminders = append(in.Reminders, q.Reminders...)
		in.Images = append(in.Images, q.Images...)
	}
	if err := r.send(s.base, in); err != nil {
		s.cfg.Log.Warn("queued input not sent", "session", r.id, "err", err)
	}
}

func (s *Supervisor) stop(ctx context.Context, payload json.RawMessage) error {
	var st protocol.SessionStop
	if err := json.Unmarshal(payload, &st); err != nil {
		return fmt.Errorf("%w: bad session.stop", errs.ErrInvalid)
	}
	r := s.get(st.SessionID)
	if r == nil {
		return nil
	}
	return r.sess.Close(ctx)
}

func (s *Supervisor) resolve(ctx context.Context, payload json.RawMessage) error {
	var rs protocol.SessionResolve
	if err := json.Unmarshal(payload, &rs); err != nil {
		return fmt.Errorf("%w: bad session.resolve", errs.ErrInvalid)
	}
	r := s.get(rs.SessionID)
	if r == nil {
		return fmt.Errorf("%s: %w", rs.SessionID, ErrUnknownSession)
	}
	return r.sess.Resolve(ctx, rs.RequestID, rs.Decision)
}

func (s *Supervisor) idlest() *running {
	var best *running
	var bestAt time.Time
	for _, r := range s.sessions {
		if r.super {
			continue
		}
		r.mu.Lock()
		idle, at := r.idle() && r.queue.Len() == 0, r.active
		r.mu.Unlock()
		if idle && (best == nil || at.Before(bestAt)) {
			best, bestAt = r, at
		}
	}
	return best
}

func (s *Supervisor) get(id string) *running {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Supervisor) report(r protocol.SessionStateReport) {
	_ = s.cfg.Send(s.base, envelope(protocol.TypeSessionState, r))
}

func envelope(t protocol.MessageType, v any) protocol.Envelope {
	b, _ := json.Marshal(v)
	return protocol.Envelope{Type: t, Payload: b}
}

func systemPrompt(role, instructions string) string {
	role, instructions = strings.TrimSpace(role), strings.TrimSpace(instructions)
	switch {
	case instructions == "":
		return role
	case role == "":
		return instructions
	}
	return role + "\n\n# Instructions\n\n" + instructions
}
