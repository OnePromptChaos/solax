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
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

var (
	ErrUnknownSession = errors.New("unknown session")
	ErrAgentBusy      = errors.New("agent busy")
)

const (
	dropPreview        = 60
	defaultSendTimeout = 2 * time.Minute
	defaultAwaitLimit  = 5 * time.Minute
)

type Config struct {
	Runtimes    []agent.Runtime
	Prompt      func(role protocol.SessionRole) (string, error)
	Plugin      func(kind protocol.Kind) string
	Env         func(e protocol.SessionEnsure) map[string]string
	Workspace   func(ctx context.Context, w protocol.Workspace) (string, error)
	SendTimeout time.Duration
	AwaitLimit  time.Duration
	Send        func(ctx context.Context, env protocol.Envelope) error
	Log         *slog.Logger
}

type pendingStart struct {
	agent string
	done  chan struct{}
}

type Supervisor struct {
	cfg  Config
	base context.Context

	mu       sync.Mutex
	sessions map[string]*running
	starting map[string]pendingStart
	seqs     map[string]uint64
}

type awaiting uint8

const (
	awaitNothing awaiting = iota
	awaitTurn
	awaitCommand
)

type running struct {
	id    string
	agent string
	sess  agent.Session
	caps  protocol.Caps
	super bool

	mu       sync.Mutex
	state    *session.Machine
	queue    *session.Queue
	cmds     []command.Command
	await    awaiting
	since    uint64
	heard    time.Time
	watch    *time.Timer
	active   time.Time
	evicting bool
	done     chan struct{}
}

func New(base context.Context, cfg Config) *Supervisor {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Workspace == nil {
		cfg.Workspace = func(_ context.Context, w protocol.Workspace) (string, error) { return w.Path, nil }
	}
	if cfg.SendTimeout <= 0 {
		cfg.SendTimeout = defaultSendTimeout
	}
	if cfg.AwaitLimit <= 0 {
		cfg.AwaitLimit = defaultAwaitLimit
	}
	return &Supervisor{cfg: cfg, base: base, sessions: map[string]*running{}, starting: map[string]pendingStart{}, seqs: map[string]uint64{}}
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
		ack := protocol.Ack{Error: err.Error()}
		switch {
		case errors.Is(err, ErrAgentBusy):
			ack.Code = protocol.AckAgentBusy
		case errors.Is(err, ErrUnknownSession):
			ack.Code = protocol.AckUnknownSession
		}
		return ack
	}
	return protocol.Ack{OK: true}
}

func (s *Supervisor) States() map[string]protocol.SessionState {
	s.mu.Lock()
	all := maps.Clone(s.sessions)
	s.mu.Unlock()
	out := make(map[string]protocol.SessionState, len(all))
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
		case <-wait.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if s.get(e.SessionID) == nil {
			return errors.New("session failed to start")
		}
		return nil
	}
	limit := max(e.MaxConcurrent, 1)
	for s.agentCount(e.Agent) >= limit {
		candidates := s.evictionCandidates(e.Agent, e.Role == protocol.RoleSuper)
		s.mu.Unlock()
		victim := idlest(candidates)
		if victim == nil {
			return fmt.Errorf("%w: %w: %s (max %d)", errs.ErrUnavailable, ErrAgentBusy, e.Agent, limit)
		}
		if !victim.beginEviction() {
			s.mu.Lock()
			continue
		}
		s.cfg.Log.Info("evicting idle session", "session", victim.id, "agent", e.Agent)
		if err := s.evict(ctx, victim); err != nil {
			return err
		}
		s.mu.Lock()
	}
	done := make(chan struct{})
	s.starting[e.SessionID] = pendingStart{agent: e.Agent, done: done}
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
		SessionID: e.SessionID, Resume: e.Resume, Dir: dir, Model: e.Model, Effort: e.Effort,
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
	r := &running{id: e.SessionID, agent: e.Agent, sess: sess, caps: sess.Caps(), super: e.Role == protocol.RoleSuper,
		state: session.NewMachine(), queue: session.NewQueue(), active: time.Now(), done: make(chan struct{})}
	s.mu.Lock()
	s.sessions[e.SessionID] = r
	s.mu.Unlock()
	ref := sess.Ref()
	s.report(protocol.SessionStateReport{SessionID: e.SessionID, State: protocol.SessionStarting, Ref: &ref})
	go s.pump(r)
	s.cfg.Log.Info("session started", "session", e.SessionID, "agent", e.Agent, "runtime", e.Runtime, "role", e.Role)
	return nil
}

func (s *Supervisor) deliver(ctx context.Context, payload json.RawMessage) error {
	var in protocol.Input
	if err := json.Unmarshal(payload, &in); err != nil {
		return fmt.Errorf("%w: bad session.deliver", errs.ErrInvalid)
	}
	id := string(in.SessionID)
	r := s.get(id)
	if r == nil {
		return fmt.Errorf("%s: %w", id, ErrUnknownSession)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.evicting {
		return fmt.Errorf("%s: %w", id, ErrUnknownSession)
	}
	r.active = time.Now()
	if in.Ref() != "" && r.queue.Seen(in.Ref()) {
		return nil
	}
	if err := r.permit(in); err != nil {
		return err
	}
	in = r.classify(in)
	mode, queue := r.route(in.Mode)
	in.Mode = mode
	if queue {
		return r.queue.Push(in)
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.SendTimeout)
	defer cancel()
	waiting := r.await != awaitNothing
	err := r.send(ctx, in)
	if err != nil && in.Mode == protocol.ModeSteer && errors.Is(err, errs.ErrConflict) {
		in.Mode, queue = r.route(protocol.ModeFollowUp)
		if queue {
			return r.queue.Push(in)
		}
		err = r.send(ctx, in)
	}
	if !waiting {
		s.arm(r)
	}
	return err
}

func (r *running) route(mode protocol.InputMode) (_ protocol.InputMode, queue bool) {
	switch mode {
	case protocol.ModeCommand:
		return mode, !r.ready()
	case protocol.ModePrompt, protocol.ModeFollowUp, protocol.ModeSteer:
	default:
		return mode, false
	}
	if r.ready() {
		return protocol.ModePrompt, false
	}
	if mode == protocol.ModePrompt {
		mode = protocol.ModeFollowUp
	}
	if r.native(mode) {
		return mode, false
	}
	return protocol.ModeFollowUp, true
}

func (r *running) idle() bool {
	return r.state.State() == protocol.SessionIdle && r.await == awaitNothing
}

func (r *running) ready() bool {
	return r.idle() && r.queue.Len() == 0
}

func (r *running) native(mode protocol.InputMode) bool {
	switch {
	case !r.caps.Native[mode], r.state.State() == protocol.SessionStarting, r.await == awaitCommand:
		return false
	case mode == protocol.ModeSteer:
		return true
	}
	return r.queue.Len() == 0
}

func (r *running) permit(in protocol.Input) error {
	if r.super {
		return nil
	}
	if c, ok := command.SuperOnly(r.cmds, in.Text()); ok {
		return fmt.Errorf("%w: /%s is only for the Super Agent", errs.ErrForbidden, c.Name)
	}
	return nil
}

func (r *running) classify(in protocol.Input) protocol.Input {
	switch in.Mode {
	case protocol.ModePrompt, protocol.ModeFollowUp, protocol.ModeSteer:
		if _, ok := command.Find(r.cmds, in.Text()); ok && r.caps.Native[protocol.ModeCommand] {
			in.Mode = protocol.ModeCommand
		}
	}
	return in
}

func (r *running) send(ctx context.Context, in protocol.Input) error {
	if !r.caps.Native[in.Mode] {
		return fmt.Errorf("%w: runtime has no mode %q", errs.ErrInvalid, in.Mode)
	}
	if err := r.permit(in); err != nil {
		return err
	}
	since := r.sess.Emitted()
	acc, err := r.sess.Send(ctx, in)
	if err != nil {
		return err
	}
	r.queue.Remember(in.Ref())
	switch {
	case acc.Duplicate, acc.Handled:
	case in.Mode == protocol.ModePrompt:
		r.await, r.since = awaitTurn, since
	case in.Mode == protocol.ModeCommand:
		r.await, r.since = awaitCommand, since
	}
	return nil
}

func (r *running) observe(e protocol.Event) {
	switch u := e.Update.Variant().(type) {
	case acp.SessionUpdateAvailableCommandsUpdate:
		r.cmds = command.FromACP(u.AvailableCommands)
	case acp.SessionUpdateStateUpdate:
		if e.Seq > r.since {
			r.await = awaitNothing
		}
	case acp.SessionUpdateCustom:
		if protocol.LifecycleKind(u.SessionUpdate) == protocol.LifecycleCommandDone && r.await == awaitCommand && e.Seq > r.since {
			r.await = awaitNothing
		}
	}
}

func (s *Supervisor) pump(r *running) {
	defer close(r.done)
	for e := range r.sess.Events() {
		r.mu.Lock()
		r.active = time.Now()
		r.observe(e)
		if _, err := r.state.Apply(e); err != nil {
			s.cfg.Log.Debug("event out of order", "session", r.id, "update", e.Update.Tag(), "err", err)
		}
		var dropped []protocol.Event
		if r.idle() {
			dropped = s.flush(r)
		}
		skip := protocol.LifecycleKind(e.Update.Tag()) == protocol.LifecycleCommandDone && !r.ready()
		s.arm(r)
		r.mu.Unlock()
		if !skip {
			s.publish(r, e)
		}
		for _, d := range dropped {
			s.publish(r, d)
		}
	}
	r.mu.Lock()
	r.await = awaitNothing
	s.arm(r)
	r.mu.Unlock()
	s.release(r)
	s.cfg.Log.Info("session ended", "session", r.id)
}

func (s *Supervisor) evict(ctx context.Context, r *running) error {
	if err := r.sess.Close(ctx); err != nil {
		s.cfg.Log.Warn("close idle session failed; releasing its slot", "session", r.id, "err", err)
		s.release(r)
		return nil
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %w: idle session %s is still closing", errs.ErrUnavailable, ErrAgentBusy, r.id)
	}
}

func (s *Supervisor) release(r *running) {
	s.mu.Lock()
	current := s.sessions[r.id] == r
	if current {
		delete(s.sessions, r.id)
	}
	s.mu.Unlock()
	if current {
		s.report(protocol.SessionStateReport{SessionID: r.id, State: protocol.SessionExited})
	}
}

// publish drops the events of a released session. After a failed Close,
// the old process can still emit events, and a new session with the same
// ID shares its sequence counter.
func (s *Supervisor) publish(r *running, e protocol.Event) {
	id := r.id
	s.mu.Lock()
	if s.sessions[id] != r {
		s.mu.Unlock()
		s.cfg.Log.Debug("event from a released session dropped", "session", id, "update", e.Update.Tag())
		return
	}
	s.seqs[id]++
	e.Seq = s.seqs[id]
	s.mu.Unlock()
	if err := s.cfg.Send(s.base, envelope(protocol.TypeSessionEvent, protocol.SessionEvent{Channel: protocol.ChannelOf(e.Update), Event: e})); err != nil {
		s.cfg.Log.Warn("event not queued", "session", id, "err", err)
	}
}

func (s *Supervisor) flush(r *running) []protocol.Event {
	var dropped []protocol.Event
	for r.idle() {
		batch := r.queue.Next()
		if len(batch) == 0 {
			break
		}
		in := r.classify(merge(batch))
		ctx, cancel := context.WithTimeout(s.base, s.cfg.SendTimeout)
		err := r.send(ctx, in)
		cancel()
		if err != nil {
			s.cfg.Log.Warn("queued input not sent", "session", r.id, "err", err)
			dropped = append(dropped, dropNotice(r.id, in, err))
		}
	}
	return dropped
}

func (s *Supervisor) arm(r *running) {
	if r.await == awaitNothing {
		if r.watch != nil {
			r.watch.Stop()
		}
		return
	}
	r.heard = time.Now()
	if r.watch == nil {
		r.watch = time.AfterFunc(s.cfg.AwaitLimit, func() { s.expire(r) })
		return
	}
	r.watch.Reset(s.cfg.AwaitLimit)
}

func (s *Supervisor) expire(r *running) {
	r.mu.Lock()
	if r.await == awaitNothing {
		r.mu.Unlock()
		return
	}
	if left := s.cfg.AwaitLimit - time.Since(r.heard); left > 0 {
		r.watch.Reset(left)
		r.mu.Unlock()
		return
	}
	s.cfg.Log.Warn("agent did not answer; stop waiting", "session", r.id, "limit", s.cfg.AwaitLimit)
	r.await = awaitNothing
	out := []protocol.Event{notice(r.id, acp.NoticeSeverityWarning, "no_reply", fmt.Sprintf("no reply from the agent for %s; solax stops waiting for it", s.cfg.AwaitLimit))}
	if r.idle() {
		out = append(out, s.flush(r)...)
	}
	s.arm(r)
	r.mu.Unlock()
	for _, e := range out {
		s.publish(r, e)
	}
}

func merge(batch []protocol.Input) protocol.Input {
	if len(batch) == 1 && batch[0].Mode == protocol.ModeCommand {
		return batch[0]
	}
	in := protocol.Input{Mode: protocol.ModePrompt}
	var images []acp.ContentBlockImage
	var texts []string
	for _, q := range batch {
		if strings.TrimSpace(q.Text()) != "" {
			texts = append(texts, q.Text())
		}
		in.Reminders = append(in.Reminders, q.Reminders...)
		images = append(images, q.Images()...)
	}
	in.PromptRequest = protocol.Prompt(strings.Join(texts, "\n\n---\n\n"), batch[len(batch)-1].Ref(), images...)
	in.SessionID = batch[0].SessionID
	return in
}

func dropNotice(sessionID string, in protocol.Input, err error) protocol.Event {
	text := strings.Join(strings.Fields(in.Text()), " ")
	if r := []rune(text); len(r) > dropPreview {
		text = string(r[:dropPreview]) + "…"
	}
	msg := fmt.Sprintf("input %q was not sent: %v", text, err)
	if text == "" {
		msg = fmt.Sprintf("input was not sent: %v", err)
	}
	return notice(sessionID, acp.NoticeSeverityError, protocol.NoticeInputDropped, msg)
}

func notice(sessionID string, severity acp.NoticeSeverity, code, msg string) protocol.Event {
	e := protocol.NewEvent("", protocol.Notice(severity, code, msg))
	e.SessionID, e.At = acp.SessionID(sessionID), time.Now().UTC()
	return e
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

func (s *Supervisor) agentCount(agent string) int {
	n := 0
	for _, r := range s.sessions {
		if r.agent == agent {
			n++
		}
	}
	for _, p := range s.starting {
		if p.agent == agent {
			n++
		}
	}
	return n
}

func (s *Supervisor) evictionCandidates(agent string, super bool) []*running {
	var out []*running
	for _, r := range s.sessions {
		if r.agent == agent && r.super == super {
			out = append(out, r)
		}
	}
	return out
}

func (r *running) beginEviction() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.evicting || !r.ready() {
		return false
	}
	r.evicting = true
	return true
}

func idlest(rs []*running) *running {
	var best *running
	var bestAt time.Time
	for _, r := range rs {
		r.mu.Lock()
		idle, at := !r.evicting && r.ready(), r.active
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
