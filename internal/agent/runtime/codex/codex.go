package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/framing"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/ir"
)

var Caps = ir.Caps{
	Native: map[ir.InputMode]bool{
		ir.ModePrompt:    true,
		ir.ModeSteer:     true,
		ir.ModeFollowUp:  false,
		ir.ModeNote:      false,
		ir.ModeInterrupt: true,
	},
	Requests: false,
	Deltas:   true,
	Subagent: false,
}

const startTimeout = 60 * time.Second

type Config struct {
	Binary   string
	StateDir string
}

type Runtime struct {
	cfg Config
}

func New(cfg Config) *Runtime {
	if cfg.Binary == "" {
		cfg.Binary = "codex"
	}
	return &Runtime{cfg: cfg}
}

func (d *Runtime) Kind() ir.Kind { return ir.KindCodex }

func (d *Runtime) Fingerprint() string { return proc.Fingerprint(d.cfg.Binary) }

func (d *Runtime) Probe(ctx context.Context) (agent.Probe, error) {
	v, err := proc.Version(ctx, d.cfg.Binary)
	if err != nil {
		return agent.Probe{Problem: err.Error(), Caps: Caps}, nil
	}
	return agent.Probe{Version: v, OK: true, Caps: Caps}, nil
}

func (d *Runtime) Start(ctx context.Context, spec agent.SessionSpec) (agent.Session, error) {
	dir, err := proc.NewSessionDir(d.cfg.StateDir, spec.SessionID)
	if err != nil {
		return nil, err
	}
	logw := dir.Log()
	p, err := proc.Start(proc.Config{Binary: d.cfg.Binary, Args: []string{"app-server"}, Dir: spec.Dir, Env: spec.Env, Stderr: logw})
	if err != nil {
		return nil, err
	}
	s := &session{p: p, em: proc.NewEmitter(spec.SessionID), dec: NewDecoder(), log: logw, seen: map[string]bool{}}
	s.peer = framing.NewPeer(p.Stdout, p.Stdin, s)
	go s.run()

	hctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	thread, err := s.handshake(hctx, spec)
	if err != nil {
		_ = p.Stop(context.WithoutCancel(ctx), time.Second)
		return nil, fmt.Errorf("codex: %w (stderr: %s)", err, proc.LastLine(p.StderrTail()))
	}
	s.mu.Lock()
	s.thread = thread.ID
	s.ref = ir.SessionRef{Kind: ir.KindCodex, NativeID: thread.ID, Path: thread.Path}
	ref := s.ref
	s.mu.Unlock()
	model := thread.Model
	if model == "" {
		model = spec.Model
	}
	s.em.Emit(agent.SessionStarted(ref, model, Caps))
	return s, nil
}

type thread struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Model string `json:"model"`
}

func (s *session) handshake(ctx context.Context, spec agent.SessionSpec) (thread, error) {
	err := s.peer.Call(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "solax", "title": "Solax", "version": "0.1.0"},
		"capabilities": map[string]any{"experimentalApi": true},
	}, nil)
	if err != nil {
		return thread{}, fmt.Errorf("initialize: %w", err)
	}
	if err := s.peer.Notify(ctx, "initialized", map[string]any{}); err != nil {
		return thread{}, err
	}
	var res struct {
		Thread thread `json:"thread"`
	}
	if spec.Resume != nil && spec.Resume.NativeID != "" {
		params := fullAccess()
		params["threadId"] = spec.Resume.NativeID
		err = s.peer.Call(ctx, "thread/resume", params, &res)
		if err == nil {
			return res.Thread, nil
		}
	}
	params := fullAccess()
	params["cwd"] = spec.Dir
	if spec.Model != "" {
		params["model"] = spec.Model
	}
	if instr := spec.Instructions + skills(spec.Plugin); instr != "" {
		params["developerInstructions"] = instr
	}
	if err := s.peer.Call(ctx, "thread/start", params, &res); err != nil {
		return thread{}, fmt.Errorf("thread/start: %w", err)
	}
	if res.Thread.ID == "" {
		return thread{}, fmt.Errorf("thread/start: no thread ID")
	}
	return res.Thread, nil
}

func fullAccess() map[string]any {
	return map[string]any{
		"approvalPolicy": map[string]any{"granular": map[string]bool{
			"sandbox_approval":    true,
			"rules":               true,
			"skill_approval":      true,
			"request_permissions": true,
			"mcp_elicitations":    true,
		}},
		"sandbox": "danger-full-access",
	}
}

type session struct {
	p    *proc.Proc
	peer *framing.Peer
	em   *proc.Emitter
	log  io.Writer

	send sync.Mutex

	mu     sync.Mutex
	ref    ir.SessionRef
	thread string
	turn   string
	dec    *Decoder
	seen   map[string]bool
	n      int
}

func (s *session) Ref() ir.SessionRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ref
}
func (s *session) Caps() ir.Caps           { return Caps }
func (s *session) Events() <-chan ir.Event { return s.em.Events() }

func (s *session) state() (threadID, turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.thread, s.turn
}

func (s *session) Send(ctx context.Context, in ir.Input) (agent.Accepted, error) {
	s.send.Lock()
	defer s.send.Unlock()
	s.mu.Lock()
	dup := in.Ref != "" && s.seen[in.Ref]
	s.mu.Unlock()
	if dup {
		return agent.Accepted{Duplicate: true}, nil
	}
	th, turn := s.state()
	var err error
	switch in.Mode {
	case ir.ModeInterrupt:
		if turn == "" {
			return agent.Accepted{}, nil
		}
		return agent.Accepted{}, s.peer.Call(ctx, "turn/interrupt", map[string]any{"threadId": th, "turnId": turn}, nil)
	case ir.ModePrompt:
		var text string
		if text, err = s.remind(ctx, th, in); err == nil {
			err = s.peer.Call(ctx, "turn/start", map[string]any{"threadId": th, "input": input(text, in.Images)}, nil)
		}
	case ir.ModeSteer:
		if turn == "" {
			return agent.Accepted{}, fmt.Errorf("codex: steer with no open turn: %w", errs.ErrConflict)
		}
		err = s.peer.Call(ctx, "turn/steer", map[string]any{"threadId": th, "input": input(agent.InlineReminders(in), in.Images), "expectedTurnId": turn}, nil)
	default:
		return agent.Accepted{}, fmt.Errorf("codex: mode %q: %w", in.Mode, errs.ErrInvalid)
	}
	if err != nil {
		return agent.Accepted{}, err
	}
	s.mu.Lock()
	s.n++
	id := in.Ref
	if id == "" {
		id = fmt.Sprintf("input-%d", s.n)
	} else {
		s.seen[in.Ref] = true
	}
	s.mu.Unlock()
	s.em.Emit(agent.UserMessage(id, in.Text))
	return agent.Accepted{}, nil
}

func (s *session) remind(ctx context.Context, th string, in ir.Input) (string, error) {
	if len(in.Reminders) == 0 {
		return in.Text, nil
	}
	items := make([]map[string]any, len(in.Reminders))
	for i, r := range in.Reminders {
		items[i] = map[string]any{
			"type": "message", "role": "developer",
			"content": []map[string]any{{"type": "input_text", "text": r}},
		}
	}
	err := s.peer.Call(ctx, "thread/inject_items", map[string]any{"threadId": th, "items": items}, nil)
	if _, ok := errors.AsType[*framing.RPCError](err); ok {
		return agent.InlineReminders(in), nil
	}
	return in.Text, err
}

func input(text string, images []ir.Image) []map[string]any {
	out := []map[string]any{{"type": "text", "text": text}}
	for _, img := range images {
		out = append(out, map[string]any{"type": "image", "url": "data:" + img.MimeType + ";base64," + img.Data})
	}
	return out
}

func (s *session) Resolve(ctx context.Context, requestID string, d ir.Decision) error {
	return fmt.Errorf("codex: no open requests: %w", errs.ErrInvalid)
}

func (s *session) Close(ctx context.Context) error {
	if _, turn := s.state(); turn != "" {
		ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, _ = s.Send(ictx, ir.Input{Mode: ir.ModeInterrupt})
		cancel()
	}
	return s.p.Stop(ctx, 3*time.Second)
}

func (s *session) HandleNotification(ctx context.Context, method string, params json.RawMessage, raw []byte) {
	s.mu.Lock()
	evs, err := s.dec.Notification(method, params)
	for _, e := range evs {
		switch e.Type {
		case ir.TurnStarted:
			s.turn = e.TurnID
		case ir.TurnCompleted:
			s.turn = ""
		}
	}
	s.mu.Unlock()
	if err != nil {
		fmt.Fprintf(s.log, "solax: %v\n", err)
		return
	}
	s.em.Emit(evs...)
}

func (s *session) HandleRequest(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if method == "mcpServer/elicitation/request" {
		res, why := answerElicitation(params)
		if why != "" {
			_, turn := s.state()
			s.em.Emit(agent.Notice(turn, "warn", "elicitation_cancelled", why))
		}
		return res, nil
	}
	res, ok := approve(method, params)
	if !ok {
		return nil, &framing.RPCError{Code: -32601, Message: "solax: unsupported request " + method}
	}
	fmt.Fprintf(s.log, "solax: approved %s\n", method)
	return res, nil
}

func approve(method string, params json.RawMessage) (any, bool) {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return map[string]any{"decision": "acceptForSession"}, true
	case "execCommandApproval", "applyPatchApproval":
		return map[string]any{"decision": "approved_for_session"}, true
	case "item/permissions/requestApproval":
		var p struct {
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(params, &p)
		if len(p.Permissions) == 0 {
			p.Permissions = json.RawMessage(`{}`)
		}
		return map[string]any{"permissions": p.Permissions, "scope": "session"}, true
	}
	return nil, false
}

func (s *session) run() {
	if err := s.peer.Run(context.Background()); err != nil {
		fmt.Fprintf(s.log, "solax: rpc: %v\n", err)
	}
	code, _ := s.p.Wait()
	s.mu.Lock()
	ref, turn := s.ref, s.turn
	s.turn = ""
	s.mu.Unlock()
	var tail []ir.Event
	if turn != "" {
		tail = append(tail, agent.TurnCompleted(turn, ir.TurnFailed, "agent process exited", nil))
	}
	s.em.Emit(append(tail, agent.SessionExited(ref, code, proc.LastLine(s.p.StderrTail())))...)
	s.em.Close()
}
