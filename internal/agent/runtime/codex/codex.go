package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/agent/slash"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

var Caps = protocol.Caps{
	Native: map[protocol.InputMode]bool{
		protocol.ModePrompt:    true,
		protocol.ModeSteer:     true,
		protocol.ModeFollowUp:  false,
		protocol.ModeNote:      false,
		protocol.ModeInterrupt: true,
		protocol.ModeCommand:   true,
	},
}

var builtinCommands = []command.Command{
	{Name: "new", Description: "Start a new session", Aliases: []string{"clear", "reset"}, Source: command.SourceBuiltin, Scope: command.ScopeSuper, Resets: true},
	{Name: "compact", Description: "Compact session context", Source: command.SourceBuiltin},
}

var terminalCommands = []command.Command{
	slash.Terminal("resume", "Pick a session interactively"),
	slash.Terminal("diff", "Inspect working tree diff in TUI"),
	slash.Terminal("status", "Show interactive TUI session status"),
	slash.Terminal("permissions", "Configure approval presets interactively"),
	slash.Terminal("login", "Sign in through terminal"),
}

const (
	startTimeout      = 60 * time.Second
	refreshTimeout    = 10 * time.Second
	configReadTimeout = 2 * time.Second
)

type Config struct {
	Binary   string
	StateDir string
	Plugin   string
	Env      proc.Env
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

func (d *Runtime) Kind() protocol.Kind { return protocol.KindCodex }

func (d *Runtime) Fingerprint() string {
	return proc.Fingerprint(d.cfg.Binary) + "|" + proc.FileFingerprint("~/.codex/config.toml")
}

func (d *Runtime) Probe(ctx context.Context) (agent.Probe, error) {
	cmds := command.Merge(builtinCommands, terminalCommands)
	v, err := d.cfg.Env.Version(ctx, d.cfg.Binary)
	if err != nil {
		return agent.Probe{Problem: err.Error(), Caps: Caps, Commands: cmds}, nil
	}
	return agent.Probe{Version: v, OK: true, Caps: Caps, Commands: cmds, Models: discoverModels(ctx, d.cfg.Binary, d.cfg.Env)}, nil
}

func (d *Runtime) Start(ctx context.Context, spec agent.SessionSpec) (agent.Session, error) {
	dir, err := proc.NewSessionDir(d.cfg.StateDir, spec.SessionID)
	if err != nil {
		return nil, err
	}
	env, tempDir, err := prepareProfileHome(dir.Path, d.cfg.Env, spec)
	if err != nil {
		return nil, err
	}
	logw := dir.Log()
	p, err := proc.Start(proc.Config{Binary: d.cfg.Binary, Args: []string{"app-server"}, Dir: spec.Dir, BaseEnv: d.cfg.Env, Env: env, Stderr: logw})
	if err != nil {
		_ = logw.Close()
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return nil, err
	}
	s := &session{
		p: p, em: agent.NewEmitter(spec.SessionID), dec: NewDecoder(), log: logw, plugin: d.cfg.Plugin, spec: spec, tempDir: tempDir,
		kick: make(chan struct{}, 1), done: make(chan struct{}),
		seen: map[string]bool{}, skills: map[string]string{}, cmds: command.Merge(builtinCommands, terminalCommands),
	}
	s.peer = newPeer(p.Stdout, p.Stdin)
	go s.run()

	hctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	th, cfg, resumed, err := s.handshake(hctx, spec)
	if err != nil {
		_ = p.Stop(context.WithoutCancel(ctx), time.Second)
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return nil, fmt.Errorf("codex: %w (stderr: %s)", err, proc.LastLine(p.StderrTail()))
	}
	s.mu.Lock()
	s.thread = th.ID
	s.threadProvider = th.ModelProvider
	s.ref = protocol.SessionRef{Kind: protocol.KindCodex, NativeID: th.ID, Path: th.Path}
	s.hasTurns = resumed
	s.cfg = configState{
		model:           spec.Model,
		reportedModel:   th.Model,
		effort:          spec.Effort,
		reportedEffort:  th.ReasoningEffort,
		defaultModel:    cfg.Model,
		defaultEffort:   cfg.ReasoningEffort,
		defaultProvider: cmp.Or(cfg.ModelProvider, th.ModelProvider),
		explicitModel:   spec.Model != "" || resumed,
		explicitEffort:  spec.Effort != "" || resumed,
	}
	if s.cfg.defaultModel == "" && spec.Model == "" && !resumed {
		s.cfg.defaultModel = th.Model
	}
	if s.cfg.defaultEffort == "" && spec.Effort == "" && !resumed {
		s.cfg.defaultEffort = th.ReasoningEffort
	}
	titleEv, hasTitle := s.dec.NoteTitle(th.Name)
	ref := s.ref
	effort := cmp.Or(s.cfg.effort, s.cfg.reportedEffort)
	s.mu.Unlock()
	model := cmp.Or(th.Model, spec.Model)
	if _, err := s.loadCommands(hctx); err != nil {
		fmt.Fprintf(logw, "solax: skills/list: %v\n", err)
	}
	s.em.Emit(agent.SessionStarted(ref, model, s.commands())...)
	if effort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(model, effort)))
	}
	if hasTitle {
		s.em.Emit(titleEv)
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.refresh()
	}()
	return s, nil
}

type session struct {
	p       *proc.Proc
	peer    *peer
	em      *agent.Emitter
	log     io.WriteCloser
	plugin  string
	spec    agent.SessionSpec
	tempDir string

	send sync.Mutex
	bgWG sync.WaitGroup
	kick chan struct{}
	done chan struct{}

	mu             sync.Mutex
	ref            protocol.SessionRef
	thread         string
	threadProvider string
	turn           string
	ended          string
	hasTurns       bool
	cfg            configState
	dec            *Decoder
	seen           map[string]bool
	skills         map[string]string
	cmds           []command.Command
	n              int
}

func (s *session) Ref() protocol.SessionRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ref
}
func (s *session) Caps() protocol.Caps           { return Caps }
func (s *session) Events() <-chan protocol.Event { return s.em.Events() }
func (s *session) Emitted() uint64               { return s.em.Emitted() }

func (s *session) state() (threadID, turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.thread, s.turn
}

func (s *session) Send(ctx context.Context, in protocol.Input) (agent.Accepted, error) {
	s.send.Lock()
	defer s.send.Unlock()
	s.mu.Lock()
	dup := in.Ref() != "" && s.seen[in.Ref()]
	s.mu.Unlock()
	if dup {
		return agent.Accepted{Duplicate: true}, nil
	}
	th, turn := s.state()
	var err error
	switch in.Mode {
	case protocol.ModeInterrupt:
		if turn == "" {
			return agent.Accepted{}, nil
		}
		return agent.Accepted{}, s.peer.call(ctx, "turn/interrupt", map[string]any{"threadId": th, "turnId": turn}, nil)
	case protocol.ModeCommand:
		return s.slash(th).Dispatch(ctx, s.nextInputID(in.Ref()), in, s.em, s.markSeen)
	case protocol.ModePrompt:
		if _, ok := command.Find(s.commands(), in.Text()); ok {
			return s.slash(th).Dispatch(ctx, s.nextInputID(in.Ref()), in, s.em, s.markSeen)
		}
		if th, err = s.ensureThreadForTurn(ctx); err != nil {
			return agent.Accepted{}, err
		}
		id := s.nextInputID(in.Ref())
		var text string
		if text, err = s.remind(ctx, th, in); err == nil {
			items := input(text, in.Images())
			noted := len(items) > 0
			if noted {
				s.mu.Lock()
				s.dec.NotePrompt(id, in.Text())
				s.mu.Unlock()
			}
			err = s.startTurn(ctx, th, items)
			if err != nil && noted {
				s.mu.Lock()
				s.dec.DropInput(id)
				s.mu.Unlock()
			}
		}
		if err != nil {
			return agent.Accepted{}, err
		}
		s.markSeen(in.Ref())
		s.em.Emit(protocol.NewEvent("", protocol.UserMessage(id, in.Text())))
		return agent.Accepted{}, nil
	case protocol.ModeSteer:
		if turn == "" {
			return agent.Accepted{}, fmt.Errorf("codex: steer with no open turn: %w", errs.ErrConflict)
		}
		id := s.nextInputID(in.Ref())
		s.mu.Lock()
		s.dec.NoteSteer(id, in.Text())
		s.mu.Unlock()
		err = s.peer.call(ctx, "turn/steer", map[string]any{"threadId": th, "input": input(agent.InlineReminders(in), in.Images()), "expectedTurnId": turn}, nil)
		if err != nil {
			s.mu.Lock()
			s.dec.DropInput(id)
			s.mu.Unlock()
			return agent.Accepted{}, err
		}
		s.markSeen(in.Ref())
		return agent.Accepted{}, nil
	default:
		return agent.Accepted{}, fmt.Errorf("codex: mode %q: %w", in.Mode, errs.ErrInvalid)
	}
}

func (s *session) nextInputID(ref string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	if ref != "" {
		return ref
	}
	return fmt.Sprintf("input-%d", s.n)
}

func (s *session) markSeen(ref string) {
	if ref == "" {
		return
	}
	s.mu.Lock()
	s.seen[ref] = true
	s.mu.Unlock()
}

func (s *session) slash(th string) slash.Router {
	return slash.Router{
		Kind:     protocol.KindCodex,
		Commands: s.commands,
		Handlers: map[string]slash.Handler{
			"new": func(ctx context.Context, call slash.Call) (agent.Accepted, error) {
				s.mu.Lock()
				spec := s.spec
				s.mu.Unlock()
				cfg, cfgOK := s.readConfig(ctx, spec.Dir)
				nt, err := s.startThread(ctx, spec, spec.Model, spec.Effort, "")
				if err != nil {
					return agent.Accepted{}, err
				}
				ref := protocol.SessionRef{Kind: protocol.KindCodex, NativeID: nt.ID, Path: nt.Path}
				s.mu.Lock()
				s.thread = nt.ID
				s.threadProvider = nt.ModelProvider
				s.ref = ref
				s.hasTurns = false
				s.cfg.needsFork = false
				s.cfg.modelDirty = false
				s.cfg.effortDirty = false
				s.cfg.reportedModel = nt.Model
				s.cfg.reportedEffort = nt.ReasoningEffort
				if cfgOK {
					if cfg.Model != "" {
						s.cfg.defaultModel = cfg.Model
					} else if spec.Model == "" && nt.Model != "" {
						s.cfg.defaultModel = nt.Model
					}
					s.cfg.defaultEffort = cfg.ReasoningEffort
					if cfg.ModelProvider != "" {
						s.cfg.defaultProvider = cfg.ModelProvider
					}
				} else if spec.Model == "" && nt.Model != "" {
					s.cfg.defaultModel = nt.Model
				}
				s.cfg.explicitModel = spec.Model != ""
				s.cfg.explicitEffort = spec.Effort != ""
				s.dec.ResetTitle()
				titleEv, hasTitle := s.dec.NoteTitle(nt.Name)
				effort := cmp.Or(s.cfg.effort, s.cfg.reportedEffort)
				cmds := slices.Clone(s.cmds)
				s.mu.Unlock()
				model := cmp.Or(nt.Model, spec.Model)
				s.em.Emit(agent.CommandStarted(call.ID, call.Input.Text())...)
				evs := append(agent.SessionReset(ref, model, cmds), agent.CommandEnded(call.ID))
				if effort != "" {
					evs = append(evs, protocol.NewEvent("", protocol.ConfigOptionUpdate(model, effort)))
				}
				if hasTitle {
					evs = append(evs, titleEv)
				}
				s.em.Emit(evs...)
				return agent.Accepted{Handled: true}, nil
			},
			"compact": func(ctx context.Context, call slash.Call) (agent.Accepted, error) {
				if err := s.peer.call(ctx, "thread/compact/start", map[string]any{"threadId": th}, nil); err != nil {
					return agent.Accepted{}, err
				}
				s.em.Emit(protocol.NewEvent("", protocol.UserMessage(call.ID, call.Input.Text())))
				return agent.Accepted{}, nil
			},
		},
		Fallback: func(ctx context.Context, call slash.Call) (agent.Accepted, error) {
			var items []map[string]any
			if path, ok := s.skillPath(call.Name); ok {
				skillName := call.Command.Name
				if skillName == "" {
					skillName = call.Name
				}
				text := call.Args
				if text == "" {
					text = call.Input.Text()
				}
				items = append([]map[string]any{{"type": "skill", "name": skillName, "path": path}}, input(text, call.Input.Images())...)
			} else {
				items = input(call.Input.Text(), call.Input.Images())
			}
			noted := len(items) > 0
			if noted {
				s.mu.Lock()
				s.dec.NotePrompt(call.ID, call.Input.Text())
				s.mu.Unlock()
			}
			if err := s.startTurn(ctx, th, items); err != nil {
				if noted {
					s.mu.Lock()
					s.dec.DropInput(call.ID)
					s.mu.Unlock()
				}
				return agent.Accepted{}, err
			}
			s.em.Emit(protocol.NewEvent("", protocol.UserMessage(call.ID, call.Input.Text())))
			return agent.Accepted{}, nil
		},
	}
}

func input(text string, images []acp.ContentBlockImage) []map[string]any {
	out := []map[string]any{}
	if text != "" {
		out = append(out, map[string]any{"type": "text", "text": text})
	}
	for _, img := range images {
		out = append(out, map[string]any{"type": "image", "url": "data:" + string(img.MIMEType) + ";base64," + img.Data})
	}
	return out
}

func (s *session) Close(ctx context.Context) error {
	if _, turn := s.state(); turn != "" {
		ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, _ = s.Send(ictx, protocol.Input{Mode: protocol.ModeInterrupt})
		cancel()
	}
	err := s.p.Stop(ctx, 3*time.Second)
	if s.tempDir != "" {
		_ = os.RemoveAll(s.tempDir)
	}
	return err
}

type threadSettingsNotification struct {
	ThreadID       string `json:"threadId"`
	ThreadSettings *struct {
		Model         string `json:"model"`
		ModelProvider string `json:"modelProvider"`
		Effort        string `json:"effort"`
	} `json:"threadSettings"`
}

func (s *session) handleNotification(method string, params json.RawMessage) {
	if method == "skills/changed" {
		select {
		case s.kick <- struct{}{}:
		default:
		}
		return
	}
	if method == "thread/settings/updated" {
		var p threadSettingsNotification
		if json.Unmarshal(params, &p) == nil && p.ThreadSettings != nil {
			s.mu.Lock()
			if p.ThreadID == "" || p.ThreadID == s.thread {
				if m := strings.TrimSpace(p.ThreadSettings.Model); m != "" {
					s.cfg.reportedModel = m
				}
				if prov := strings.TrimSpace(p.ThreadSettings.ModelProvider); prov != "" {
					s.threadProvider = prov
				}
				if eff := strings.TrimSpace(p.ThreadSettings.Effort); eff != "" {
					s.cfg.reportedEffort = eff
				}
			}
			s.mu.Unlock()
		}
		return
	}
	s.mu.Lock()
	evs, err := s.dec.Notification(method, params)
	for _, e := range evs {
		switch protocol.StateOf(e.Update).(type) {
		case acp.StateUpdateRunning:
			s.turn = e.TurnID
		case acp.StateUpdateIdle:
			s.turn, s.ended = "", e.TurnID
		}
	}
	s.mu.Unlock()
	if err != nil {
		fmt.Fprintf(s.log, "solax: %v\n", err)
		return
	}
	s.em.Emit(evs...)
}

func (s *session) handleRequest(method string, params json.RawMessage) (any, *rpcError) {
	if method == "mcpServer/elicitation/request" {
		res, why := answerElicitation(params)
		if why != "" {
			_, turn := s.state()
			s.em.Emit(protocol.NewEvent(turn, protocol.Notice(acp.NoticeSeverityWarning, "elicitation_cancelled", why)))
		}
		return res, nil
	}
	res, ok := approve(method, params)
	if !ok {
		return nil, &rpcError{Code: -32601, Message: "solax: unsupported request " + method}
	}
	fmt.Fprintf(s.log, "solax: approved %s\n", method)
	return res, nil
}

type permissionsParams struct {
	Permissions json.RawMessage `json:"permissions"`
}

func approve(method string, params json.RawMessage) (any, bool) {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return map[string]any{"decision": "acceptForSession"}, true
	case "execCommandApproval", "applyPatchApproval":
		return map[string]any{"decision": "approved_for_session"}, true
	case "item/permissions/requestApproval":
		var p permissionsParams
		_ = json.Unmarshal(params, &p)
		if len(p.Permissions) == 0 {
			p.Permissions = json.RawMessage(`{}`)
		}
		return map[string]any{"permissions": p.Permissions, "scope": "session"}, true
	}
	return nil, false
}

func (s *session) run() {
	if err := s.readMessages(); err != nil {
		fmt.Fprintf(s.log, "solax: rpc: %v\n", err)
	}
	close(s.done)
	code, _ := s.p.Wait()
	s.bgWG.Wait()
	s.mu.Lock()
	ref, turn := s.ref, s.turn
	s.turn = ""
	s.mu.Unlock()
	var tail []protocol.Event
	if turn != "" {
		tail = append(tail, protocol.NewEvent(turn, protocol.Failed("agent process exited", nil)))
	}
	s.em.Emit(append(tail, agent.SessionExited(ref, code, proc.LastLine(s.p.StderrTail())))...)
	s.em.Close()
	_ = s.log.Close()
}
