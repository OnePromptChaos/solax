package supervisor

import (
	"context"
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
	ErrAgentBusy      = errors.New("session limit reached")
)

const (
	dropPreview        = 60
	defaultSendTimeout = 2 * time.Minute
	defaultAwaitLimit  = 5 * time.Minute
)

// LSPProvider handles remote language server queries on the daemon machine.
type LSPProvider interface {
	Definition(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error)
	References(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error)
	Implementation(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error)
	Hover(ctx context.Context, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error)
	DocumentSymbols(ctx context.Context, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error)
	Diagnostics(ctx context.Context, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error)
}

type Config struct {
	Runtimes       []agent.Runtime
	LookupRuntimes func() []agent.Runtime
	Prompt         func(role protocol.SessionRole) (string, error)
	Plugin      func(kind protocol.Kind) string
	Env         func(e protocol.SessionStart) map[string]string
	Workspace   func(ctx context.Context, w protocol.Workspace) (string, error)
	LSP         LSPProvider
	SendTimeout time.Duration
	AwaitLimit  time.Duration
	Send        func(ctx context.Context, event protocol.Event) error
	Log         *slog.Logger
}

type pendingStart struct {
	slot string
	done chan struct{}
}

type Supervisor struct {
	cfg  Config
	base context.Context

	mu       sync.Mutex
	sessions map[string]*running
	starting map[string]pendingStart
	seqs     map[string]uint64
}

// awaiting tells what a session must report before it takes the next input.
type awaiting uint8

const (
	awaitNothing awaiting = iota
	// awaitTurn waits for the turn of a prompt to start.
	awaitTurn
	// awaitEnd waits for the turn of a slash command or of a handled input
	// to end. No input steers into a command, and an input after a handled one
	// does not see the turn that the handled input already ended as running.
	awaitEnd
)

type running struct {
	id      string
	cwd     string
	options []acp.SessionConfigOption
	slot    string
	sess    agent.Session
	caps    protocol.Caps

	emit      sync.Mutex
	mu        sync.Mutex
	state     *session.Machine
	queue     *session.Queue
	cmds      []command.Command
	available []acp.AvailableCommand
	await     awaiting
	since     uint64
	heard     time.Time
	watch     *time.Timer
	active    time.Time
	evicting  bool
	done      chan struct{}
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

func (s *Supervisor) runtimes() []agent.Runtime {
	if s.cfg.LookupRuntimes != nil {
		return s.cfg.LookupRuntimes()
	}
	return s.cfg.Runtimes
}

func (s *Supervisor) ensure(ctx context.Context, e protocol.SessionStart) error {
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
	slot := e.Slot()
	limit := max(e.MaxConcurrent, 1)
	for s.slotCount(slot) >= limit {
		candidates := s.evictionCandidates(slot)
		s.mu.Unlock()
		victim := idlest(candidates)
		if victim == nil {
			return fmt.Errorf("%w: %w: %s (max %d)", errs.ErrUnavailable, ErrAgentBusy, slot, limit)
		}
		if !victim.beginEviction() {
			s.mu.Lock()
			continue
		}
		s.cfg.Log.Info("evicting idle session", "session", victim.id, "slot", slot, "bot", e.Bot, "runtime", e.Runtime)
		if err := s.evict(ctx, victim); err != nil {
			return err
		}
		s.mu.Lock()
	}
	done := make(chan struct{})
	s.starting[e.SessionID] = pendingStart{slot: slot, done: done}
	s.seqs[e.SessionID] = max(s.seqs[e.SessionID], e.LastSeq)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.starting, e.SessionID)
		s.mu.Unlock()
		close(done)
	}()

	drv, err := agent.Find(s.runtimes(), e.Runtime)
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
	if s.cfg.Plugin != nil {
		kind := drv.Kind()
		if p, ok := drv.(interface{ PluginKind() protocol.Kind }); ok {
			kind = p.PluginKind()
		}
		spec.Plugin = s.cfg.Plugin(kind)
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
	r := &running{id: e.SessionID, cwd: dir, options: e.ConfigOptions(), slot: slot, sess: sess, caps: sess.Caps(),
		state: session.NewMachine(), queue: session.NewQueue(), active: time.Now(), done: make(chan struct{})}
	s.mu.Lock()
	s.sessions[e.SessionID] = r
	s.mu.Unlock()
	go s.pump(r)
	s.cfg.Log.Info("session started", "session", e.SessionID, "slot", slot, "bot", e.Bot, "runtime", e.Runtime, "role", e.Role)
	return nil
}

func (s *Supervisor) deliver(ctx context.Context, in protocol.Input) error {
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
		r.queue.Push(in)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.SendTimeout)
	defer cancel()
	waiting := r.await != awaitNothing
	err := r.send(ctx, in)
	if err != nil && in.Mode == protocol.ModeSteer && errors.Is(err, errs.ErrConflict) {
		in.Mode, queue = r.route(protocol.ModeFollowUp)
		if queue {
			r.queue.Push(in)
			return nil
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
	case !r.caps.Native[mode], r.state.State() == protocol.SessionStarting, r.await == awaitEnd:
		return false
	case mode == protocol.ModeSteer:
		return true
	}
	return r.queue.Len() == 0
}

func (r *running) permit(in protocol.Input) error {
	if c, ok := command.SuperOnly(r.cmds, in.Text()); ok {
		return fmt.Errorf("%w: /%s is unavailable in this session", errs.ErrForbidden, c.Name)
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
	case acc.Duplicate:
	case acc.Handled, in.Mode == protocol.ModeCommand:
		r.await, r.since = awaitEnd, since
	case in.Mode == protocol.ModePrompt:
		r.await, r.since = awaitTurn, since
	}
	return nil
}

func (r *running) setup() ([]acp.SessionConfigOption, []acp.AvailableCommand) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.options, r.available
}

func (r *running) observe(e protocol.Event) {
	switch u := e.Update.(type) {
	case acp.SessionUpdateAvailableCommandsUpdate:
		r.available = u.AvailableCommands
		r.cmds = command.FromACP(u.AvailableCommands)
	case acp.SessionUpdateConfigOptionUpdate:
		r.options = protocol.MergeConfigOptions(r.options, u.ConfigOptions)
	case acp.SessionUpdateStateUpdate:
		_, idle := u.Value.(acp.StateUpdateIdle)
		if e.Seq > r.since && (idle || r.await == awaitTurn) {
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
		s.arm(r)
		r.mu.Unlock()
		s.publish(r, e)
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
	r.emit.Lock()
	defer r.emit.Unlock()
	s.mu.Lock()
	if s.sessions[r.id] != r {
		s.mu.Unlock()
		return
	}
	delete(s.sessions, r.id)
	if r.state.State() == protocol.SessionExited {
		s.mu.Unlock()
		return
	}
	s.seqs[r.id]++
	seq := s.seqs[r.id]
	s.mu.Unlock()
	e := protocol.NewEvent("", protocol.Lifecycle{Kind: protocol.LifecycleExited}.Update())
	e.SessionID, e.At, e.Seq = acp.SessionID(r.id), time.Now().UTC(), seq
	s.send(e)
}

func (s *Supervisor) publish(r *running, e protocol.Event) {
	r.emit.Lock()
	defer r.emit.Unlock()
	s.mu.Lock()
	if s.sessions[r.id] != r {
		s.mu.Unlock()
		return
	}
	s.seqs[r.id]++
	e.Seq = s.seqs[r.id]
	s.mu.Unlock()
	s.send(e)
}

func (s *Supervisor) send(e protocol.Event) {
	if err := s.cfg.Send(s.base, e); err != nil {
		s.cfg.Log.Warn("event not queued", "session", e.SessionID, "err", err)
	}
}

func (s *Supervisor) flush(r *running) []protocol.Event {
	var dropped []protocol.Event
	for r.idle() {
		in, ok := r.queue.Next()
		if !ok {
			break
		}
		if in.Mode != protocol.ModeCommand {
			in.Mode = protocol.ModePrompt
		}
		in = r.classify(in)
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
	s.cfg.Log.Warn("the runtime did not respond in time", "session", r.id, "limit", s.cfg.AwaitLimit)
	r.await = awaitNothing
	out := []protocol.Event{notice(r.id, acp.NoticeSeverityWarning, "no_reply", fmt.Sprintf("The runtime did not respond within %s. Solax stopped waiting.", s.cfg.AwaitLimit))}
	if r.idle() {
		out = append(out, s.flush(r)...)
	}
	s.arm(r)
	r.mu.Unlock()
	for _, e := range out {
		s.publish(r, e)
	}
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

func (s *Supervisor) slotCount(slot string) int {
	n := 0
	for _, r := range s.sessions {
		if r.slot == slot {
			n++
		}
	}
	for _, p := range s.starting {
		if p.slot == slot {
			n++
		}
	}
	return n
}

func (s *Supervisor) evictionCandidates(slot string) []*running {
	var out []*running
	for _, r := range s.sessions {
		if r.slot == slot {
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
