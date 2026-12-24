package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"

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
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return nil, err
	}
	s := &session{
		p: p, em: proc.NewEmitter(spec.SessionID), dec: NewDecoder(), log: logw, spec: spec, tempDir: tempDir,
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
	s.model = spec.Model
	s.reportedModel = th.Model
	s.effort = spec.EffortValue()
	s.reportedEffort = th.ReasoningEffort
	s.defaultModel = cfg.Model
	if s.defaultModel == "" && spec.Model == "" && !resumed {
		s.defaultModel = th.Model
	}
	s.defaultEffort = cfg.ReasoningEffort
	if s.defaultEffort == "" && spec.EffortValue() == "" && !resumed {
		s.defaultEffort = th.ReasoningEffort
	}
	s.defaultProvider = cmp.Or(cfg.ModelProvider, th.ModelProvider)
	s.explicitModel = spec.Model != "" || resumed
	s.explicitEffort = spec.EffortValue() != "" || resumed
	titleEv, hasTitle := s.dec.NoteTitle(th.Name)
	ref := s.ref
	effort := cmp.Or(s.effort, s.reportedEffort)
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
	go s.refresh()
	return s, nil
}

type thread struct {
	ID              string `json:"id"`
	Path            string `json:"path"`
	Model           string `json:"model"`
	ModelProvider   string `json:"modelProvider"`
	ReasoningEffort string `json:"reasoningEffort"`
	Name            string `json:"name"`
}

type threadResult struct {
	Thread          thread `json:"thread"`
	Model           string `json:"model"`
	ModelProvider   string `json:"modelProvider"`
	ReasoningEffort string `json:"reasoningEffort"`
}

func (r threadResult) resolved() thread {
	t := r.Thread
	t.Model = cmp.Or(strings.TrimSpace(r.Model), strings.TrimSpace(t.Model))
	t.ModelProvider = cmp.Or(strings.TrimSpace(r.ModelProvider), strings.TrimSpace(t.ModelProvider))
	t.ReasoningEffort = cmp.Or(strings.TrimSpace(r.ReasoningEffort), strings.TrimSpace(t.ReasoningEffort))
	return t
}

type codexConfig struct {
	Model           string `json:"model"`
	ModelProvider   string `json:"model_provider"`
	ReasoningEffort string `json:"model_reasoning_effort"`
}

type configReadResult struct {
	Config codexConfig `json:"config"`
}

func (s *session) readConfig(ctx context.Context, cwd string) (codexConfig, bool) {
	rctx, cancel := context.WithTimeout(ctx, configReadTimeout)
	defer cancel()
	params := map[string]any{}
	if cwd != "" {
		params["cwd"] = cwd
	}
	var res configReadResult
	if err := s.peer.call(rctx, "config/read", params, &res); err != nil {
		return codexConfig{}, false
	}
	return codexConfig{
		Model:           strings.TrimSpace(res.Config.Model),
		ModelProvider:   strings.TrimSpace(res.Config.ModelProvider),
		ReasoningEffort: strings.TrimSpace(res.Config.ReasoningEffort),
	}, true
}

func (s *session) handshake(ctx context.Context, spec agent.SessionSpec) (thread, codexConfig, bool, error) {
	err := s.peer.call(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "solax", "title": "Solax", "version": "0.1.0"},
		"capabilities": map[string]any{"experimentalApi": true},
	}, nil)
	if err != nil {
		return thread{}, codexConfig{}, false, fmt.Errorf("initialize: %w", err)
	}
	if err := s.peer.notify("initialized", map[string]any{}); err != nil {
		return thread{}, codexConfig{}, false, err
	}
	cfg, cfgOK := s.readConfig(ctx, spec.Dir)
	if spec.Resume != nil && spec.Resume.NativeID != "" {
		var res threadResult
		params := fullAccess()
		params["threadId"] = spec.Resume.NativeID
		effModel := cmp.Or(spec.Model, cfg.Model)
		effEffort := cmp.Or(spec.EffortValue(), cfg.ReasoningEffort)
		if effModel != "" {
			params["model"] = effModel
		}
		if effEffort != "" {
			params["config"] = map[string]any{"model_reasoning_effort": effEffort}
		}
		if err = s.peer.call(ctx, "thread/resume", params, &res); err == nil {
			th := res.resolved()
			if cfgOK && cfg.ModelProvider != "" && th.ModelProvider != "" && th.ModelProvider != cfg.ModelProvider {
				if forked, ferr := s.forkThread(ctx, th.ID, spec, effModel, effEffort, cfg.ModelProvider); ferr == nil {
					return forked, cfg, true, nil
				} else {
					fmt.Fprintf(s.log, "solax: thread/fork provider %s->%s: %v\n", th.ModelProvider, cfg.ModelProvider, ferr)
				}
			}
			return th, cfg, true, nil
		}
	}
	th, err := s.startThread(ctx, spec, spec.Model, spec.EffortValue(), "")
	return th, cfg, false, err
}

func (s *session) startThread(ctx context.Context, spec agent.SessionSpec, model, effort, provider string) (thread, error) {
	var res threadResult
	params := fullAccess()
	params["cwd"] = spec.Dir
	if model != "" {
		params["model"] = model
	}
	if provider != "" {
		params["modelProvider"] = provider
	}
	if effort != "" {
		params["config"] = map[string]any{"model_reasoning_effort": effort}
	}
	if instr := spec.Instructions + skills(spec.Plugin); instr != "" {
		params["developerInstructions"] = instr
	}
	if err := s.peer.call(ctx, "thread/start", params, &res); err != nil {
		return thread{}, fmt.Errorf("thread/start: %w", err)
	}
	th := res.resolved()
	if th.ID == "" {
		return thread{}, fmt.Errorf("thread/start: no thread ID")
	}
	return th, nil
}

func (s *session) forkThread(ctx context.Context, threadID string, spec agent.SessionSpec, model, effort, provider string) (thread, error) {
	var res threadResult
	params := fullAccess()
	params["threadId"] = threadID
	params["excludeTurns"] = true
	if spec.Dir != "" {
		params["cwd"] = spec.Dir
	}
	if model != "" {
		params["model"] = model
	}
	if provider != "" {
		params["modelProvider"] = provider
	}
	if effort != "" {
		params["config"] = map[string]any{"model_reasoning_effort": effort}
	}
	if instr := spec.Instructions + skills(spec.Plugin); instr != "" {
		params["developerInstructions"] = instr
	}
	if err := s.peer.call(ctx, "thread/fork", params, &res); err != nil {
		return thread{}, fmt.Errorf("thread/fork: %w", err)
	}
	th := res.resolved()
	if th.ID == "" {
		return thread{}, fmt.Errorf("thread/fork: no thread ID")
	}
	return th, nil
}

type skillsResult struct {
	Data []struct {
		Skills []struct {
			Name             string `json:"name"`
			Description      string `json:"description"`
			ShortDescription string `json:"shortDescription"`
			Path             string `json:"path"`
			Enabled          bool   `json:"enabled"`
			Interface        *struct {
				ShortDescription string `json:"shortDescription"`
			} `json:"interface"`
		} `json:"skills"`
	} `json:"data"`
}

func (s *session) loadCommands(ctx context.Context) (changed bool, err error) {
	params := map[string]any{}
	if s.spec.Dir != "" {
		params["cwds"] = []string{s.spec.Dir}
	}
	var res skillsResult
	if err := s.peer.call(ctx, "skills/list", params, &res); err != nil {
		return false, err
	}
	skillPaths := map[string]string{}
	var extra []command.Command
	for _, entry := range res.Data {
		for _, sk := range entry.Skills {
			if !sk.Enabled || strings.TrimSpace(sk.Name) == "" {
				continue
			}
			desc := sk.Description
			if sk.ShortDescription != "" {
				desc = sk.ShortDescription
			}
			if sk.Interface != nil && sk.Interface.ShortDescription != "" {
				desc = sk.Interface.ShortDescription
			}
			key := strings.ToLower(sk.Name)
			if sk.Path != "" {
				skillPaths[key] = sk.Path
			}
			extra = append(extra, command.Command{Name: sk.Name, Description: strings.TrimSpace(desc), Source: command.SourceSkill})
		}
	}
	cmds := command.Merge(builtinCommands, extra, terminalCommands)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed = !reflect.DeepEqual(cmds, s.cmds)
	s.skills, s.cmds = skillPaths, cmds
	return changed, nil
}

func (s *session) refresh() {
	for {
		select {
		case <-s.done:
			return
		case <-s.kick:
		}
		ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
		changed, err := s.loadCommands(ctx)
		cancel()
		switch {
		case err != nil:
			fmt.Fprintf(s.log, "solax: skills/list: %v\n", err)
		case changed:
			s.em.Emit(agent.Commands(s.commands()))
		}
	}
}

func (s *session) commands() []command.Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cmds)
}

func (s *session) skillPath(name string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.skills[strings.ToLower(name)]
	return p, ok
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
	p       *proc.Proc
	peer    *peer
	em      *proc.Emitter
	log     io.Writer
	spec    agent.SessionSpec
	tempDir string

	send sync.Mutex
	kick chan struct{}
	done chan struct{}

	mu              sync.Mutex
	ref             protocol.SessionRef
	thread          string
	threadProvider  string
	turn            string
	ended           string
	hasTurns        bool
	model           string
	reportedModel   string
	effort          string
	reportedEffort  string
	defaultModel    string
	defaultEffort   string
	defaultProvider string
	explicitModel   bool
	explicitEffort  bool
	modelDirty      bool
	effortDirty     bool
	needsFork       bool
	dec             *Decoder
	seen            map[string]bool
	skills          map[string]string
	cmds            []command.Command
	n               int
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
				nt, err := s.startThread(ctx, spec, spec.Model, spec.EffortValue(), "")
				if err != nil {
					return agent.Accepted{}, err
				}
				ref := protocol.SessionRef{Kind: protocol.KindCodex, NativeID: nt.ID, Path: nt.Path}
				s.mu.Lock()
				s.thread = nt.ID
				s.threadProvider = nt.ModelProvider
				s.ref = ref
				s.hasTurns = false
				s.needsFork = false
				s.modelDirty = false
				s.effortDirty = false
				s.reportedModel = nt.Model
				s.reportedEffort = nt.ReasoningEffort
				if cfgOK {
					if cfg.Model != "" {
						s.defaultModel = cfg.Model
					} else if spec.Model == "" && nt.Model != "" {
						s.defaultModel = nt.Model
					}
					s.defaultEffort = cfg.ReasoningEffort
					if cfg.ModelProvider != "" {
						s.defaultProvider = cfg.ModelProvider
					}
				} else if spec.Model == "" && nt.Model != "" {
					s.defaultModel = nt.Model
				}
				s.explicitModel = spec.Model != ""
				s.explicitEffort = spec.EffortValue() != ""
				s.dec.ResetTitle()
				titleEv, hasTitle := s.dec.NoteTitle(nt.Name)
				effort := cmp.Or(s.effort, s.reportedEffort)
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

type turnResult struct {
	Turn turn `json:"turn"`
}

func (s *session) ensureThreadForTurn(ctx context.Context) (string, error) {
	s.mu.Lock()
	th, needsFork := s.thread, s.needsFork
	s.mu.Unlock()
	if !needsFork {
		return th, nil
	}
	return s.rebindThread(ctx, true)
}

// rebindThread switches the active thread to apply changes that turn/start
// cannot express directly (such as changing modelProvider, clearing sticky
// effort when config.toml has no default, or resetting model when default is
// unknown). Caller must hold s.send.
func (s *session) rebindThread(ctx context.Context, allowResumeFallback bool) (string, error) {
	s.mu.Lock()
	th := s.thread
	hasTurns := s.hasTurns
	spec := s.spec
	model := cmp.Or(s.model, s.defaultModel)
	effort := cmp.Or(s.effort, s.defaultEffort)
	provider := s.defaultProvider
	needProviderChange := provider != "" && s.threadProvider != "" && s.threadProvider != provider
	s.mu.Unlock()

	var (
		next    thread
		err     error
		changed bool
	)
	if !hasTurns {
		next, err = s.startThread(ctx, spec, model, effort, provider)
		changed = err == nil && next.ID != th
	} else {
		next, err = s.forkThread(ctx, th, spec, model, effort, provider)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "no rollout") {
				next, err = s.startThread(ctx, spec, model, effort, provider)
				changed = err == nil && next.ID != th
			} else if allowResumeFallback && !needProviderChange {
				var res threadResult
				params := fullAccess()
				params["threadId"] = th
				if model != "" {
					params["model"] = model
				}
				if effort != "" {
					params["config"] = map[string]any{"model_reasoning_effort": effort}
				}
				if rerr := s.peer.call(ctx, "thread/resume", params, &res); rerr == nil {
					next, err = res.resolved(), nil
				}
			}
		} else {
			changed = next.ID != th
		}
	}
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	if next.ID != "" {
		s.thread = next.ID
		s.ref = protocol.SessionRef{Kind: protocol.KindCodex, NativeID: next.ID, Path: cmp.Or(next.Path, s.ref.Path)}
	}
	if next.ModelProvider != "" {
		s.threadProvider = next.ModelProvider
	} else if provider != "" && changed {
		s.threadProvider = provider
	}
	if next.Model != "" {
		s.reportedModel = next.Model
		if s.model == "" && s.defaultModel == "" {
			s.defaultModel = next.Model
		}
	}
	s.reportedEffort = next.ReasoningEffort
	s.explicitModel = s.model != ""
	s.explicitEffort = s.effort != ""
	s.modelDirty = false
	s.effortDirty = false
	s.needsFork = false
	ref := s.ref
	outThread := s.thread
	s.mu.Unlock()

	if changed {
		s.em.Emit(agent.SessionUpdated(ref, "")...)
	}
	return outThread, nil
}

func (s *session) startTurn(ctx context.Context, th string, items []map[string]any) error {
	var err error
	if th, err = s.ensureThreadForTurn(ctx); err != nil {
		return err
	}
	var res turnResult
	s.mu.Lock()
	th = s.thread
	model := s.model
	if model == "" && s.modelDirty && s.defaultModel != "" {
		model = s.defaultModel
	}
	effort := s.effort
	if effort == "" && s.effortDirty && s.defaultEffort != "" {
		effort = s.defaultEffort
	}
	s.mu.Unlock()
	params := map[string]any{"threadId": th, "input": items}
	if model != "" {
		params["model"] = model
	}
	if effort != "" {
		params["effort"] = effort
	}
	if err := s.peer.call(ctx, "turn/start", params, &res); err != nil {
		return err
	}
	s.mu.Lock()
	s.hasTurns = true
	if model != "" {
		s.explicitModel = s.model != ""
		s.modelDirty = false
	}
	if effort != "" {
		s.explicitEffort = s.effort != ""
		s.effortDirty = false
	}
	if s.turn == "" && res.Turn.ID != s.ended {
		s.turn = res.Turn.ID
	}
	s.mu.Unlock()
	return nil
}

// SetConfig updates the session's model or effort for subsequent turns.
// When resetting to runtime defaults or migrating across model providers, it
// uses explicit config defaults on turn/start or forks the thread cleanly so
// conversation history is preserved.
func (s *session) SetConfig(ctx context.Context, configID, value string) (agent.SessionConfig, error) {
	s.send.Lock()
	defer s.send.Unlock()

	value = strings.TrimSpace(value)
	if configID != string(protocol.ConfigModel) && configID != string(protocol.ConfigEffort) {
		return agent.SessionConfig{}, fmt.Errorf("codex: %w: unsupported config option %q", errs.ErrInvalid, configID)
	}

	s.mu.Lock()
	cwd := s.spec.Dir
	s.mu.Unlock()
	cfg, cfgOK := s.readConfig(ctx, cwd)

	s.mu.Lock()
	if cfgOK {
		if cfg.Model != "" {
			s.defaultModel = cfg.Model
		}
		s.defaultEffort = cfg.ReasoningEffort
		if cfg.ModelProvider != "" {
			s.defaultProvider = cfg.ModelProvider
		}
	}
	th, turn := s.thread, s.turn
	prevModel, prevEffort := s.model, s.effort
	prevSpecModel, prevSpecEffort, prevSpecOpts := s.spec.Model, s.spec.Effort, s.spec.Options
	prevReportedModel, prevReportedEffort := s.reportedModel, s.reportedEffort
	prevExplicitModel, prevExplicitEffort := s.explicitModel, s.explicitEffort
	prevModelDirty, prevEffortDirty, prevNeedsFork := s.modelDirty, s.effortDirty, s.needsFork
	providerMismatch := s.defaultProvider != "" && s.threadProvider != "" && s.threadProvider != s.defaultProvider
	needFork := providerMismatch
	if configID == string(protocol.ConfigModel) {
		s.model = value
		s.spec.Model = value
		if value != "" {
			s.explicitModel = true
			s.modelDirty = true
		} else {
			if s.defaultModel != "" {
				s.explicitModel = false
				s.reportedModel = s.defaultModel
				s.modelDirty = true
			} else if s.explicitModel {
				needFork = true
			}
		}
	} else {
		s.effort = value
		s.spec.Effort = value
		if s.spec.Options != nil {
			opts := maps.Clone(s.spec.Options)
			delete(opts, "effort")
			s.spec.Options = opts
		}
		if value != "" {
			s.explicitEffort = true
			s.effortDirty = true
		} else {
			if s.defaultEffort != "" {
				s.explicitEffort = false
				s.reportedEffort = s.defaultEffort
				s.effortDirty = true
			} else if s.explicitEffort {
				needFork = true
			}
		}
	}
	if needFork {
		s.needsFork = true
	}
	s.mu.Unlock()

	if needFork && turn == "" && th != "" {
		if _, err := s.rebindThread(ctx, true); err != nil {
			s.mu.Lock()
			s.model, s.effort = prevModel, prevEffort
			s.spec.Model, s.spec.Effort, s.spec.Options = prevSpecModel, prevSpecEffort, prevSpecOpts
			s.reportedModel, s.reportedEffort = prevReportedModel, prevReportedEffort
			s.explicitModel, s.explicitEffort = prevExplicitModel, prevExplicitEffort
			s.modelDirty, s.effortDirty, s.needsFork = prevModelDirty, prevEffortDirty, prevNeedsFork
			s.mu.Unlock()
			return agent.SessionConfig{}, err
		}
	}

	s.mu.Lock()
	effModel := cmp.Or(s.model, s.reportedModel, s.defaultModel)
	effEffort := cmp.Or(s.effort, s.reportedEffort, s.defaultEffort)
	s.mu.Unlock()

	if effModel != "" || effEffort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(effModel, effEffort)))
	}
	return agent.SessionConfig{Model: effModel, Effort: effEffort}, nil
}

func (s *session) remind(ctx context.Context, th string, in protocol.Input) (string, error) {
	if len(in.Reminders) == 0 {
		return in.Text(), nil
	}
	items := make([]map[string]any, len(in.Reminders))
	for i, r := range in.Reminders {
		items[i] = map[string]any{
			"type": "message", "role": "developer",
			"content": []map[string]any{{"type": "input_text", "text": r}},
		}
	}
	err := s.peer.call(ctx, "thread/inject_items", map[string]any{"threadId": th, "items": items}, nil)
	if _, ok := errors.AsType[*rpcError](err); ok {
		return agent.InlineReminders(in), nil
	}
	return in.Text(), err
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

func prepareProfileHome(stateDir string, baseEnv proc.Env, spec agent.SessionSpec) (map[string]string, string, error) {
	profile := strings.TrimSpace(spec.Option("profile", ""))
	if profile == "" {
		return spec.Env, "", nil
	}
	if strings.ContainsAny(profile, "/\\") || profile == "." || profile == ".." || strings.Contains(profile, "..") {
		return nil, "", fmt.Errorf("codex: invalid profile %q: %w", profile, errs.ErrInvalid)
	}
	baseHome := strings.TrimSpace(baseEnv.Lookup("CODEX_HOME", spec.Env))
	if baseHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, "", fmt.Errorf("codex: resolve home dir: %w", err)
		}
		baseHome = filepath.Join(home, ".codex")
	}
	baseHome, err := filepath.Abs(baseHome)
	if err != nil {
		return nil, "", err
	}
	base, err := readProfileConfig(filepath.Join(baseHome, "config.toml"), true)
	if err != nil {
		return nil, "", err
	}
	overrides, err := readProfileConfig(filepath.Join(baseHome, profile+".config.toml"), false)
	if err != nil {
		return nil, "", err
	}
	mergeProfileConfig(base, overrides)
	config, err := toml.Marshal(base)
	if err != nil {
		return nil, "", fmt.Errorf("codex: encode profile config: %w", err)
	}
	var profileHome, tempDir string
	if stateDir != "" {
		profileHome = filepath.Join(stateDir, "codex-home")
		if err := os.MkdirAll(profileHome, 0o700); err != nil {
			return nil, "", fmt.Errorf("codex: create profile home: %w", err)
		}
	} else {
		var err error
		tempDir, err = os.MkdirTemp("", "solax-codex-*")
		if err != nil {
			return nil, "", fmt.Errorf("codex: create temp profile home: %w", err)
		}
		profileHome = tempDir
	}
	cleanup := func() {
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
	}
	if err := writeProfileConfig(profileHome, config); err != nil {
		cleanup()
		return nil, "", err
	}
	for _, name := range []string{"AGENTS.md", "AGENTS.override.md", "skills", "auth.json", "rules", "plugins", "hooks", "hooks.json"} {
		if err := linkProfileResource(baseHome, profileHome, name); err != nil {
			cleanup()
			return nil, "", fmt.Errorf("codex: link profile resource %s: %w", name, err)
		}
	}
	env := make(map[string]string, len(spec.Env)+1)
	maps.Copy(env, spec.Env)
	env["CODEX_HOME"] = profileHome
	return env, tempDir, nil
}

func readProfileConfig(path string, optional bool) (map[string]any, error) {
	out := make(map[string]any)
	data, err := os.ReadFile(path)
	if optional && errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("codex: read config %s: %w", path, err)
	}
	if err := toml.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("codex: parse config %s: %w", path, err)
	}
	return out, nil
}

func mergeProfileConfig(base, overrides map[string]any) {
	for key, value := range overrides {
		parent, parentOK := base[key].(map[string]any)
		child, childOK := value.(map[string]any)
		if parentOK && childOK {
			mergeProfileConfig(parent, child)
		} else {
			base[key] = value
		}
	}
}

func writeProfileConfig(dir string, config []byte) error {
	f, err := os.CreateTemp(dir, "config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(config)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	// Rename replaces old profile symlinks without writing to the original config.
	return os.Rename(f.Name(), filepath.Join(dir, "config.toml"))
}

func linkProfileResource(base, home, name string) error {
	src, dst := filepath.Join(base, name), filepath.Join(home, name)
	if _, err := os.Lstat(src); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Symlink(src, dst)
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
					s.reportedModel = m
				}
				if prov := strings.TrimSpace(p.ThreadSettings.ModelProvider); prov != "" {
					s.threadProvider = prov
				}
				if eff := strings.TrimSpace(p.ThreadSettings.Effort); eff != "" {
					s.reportedEffort = eff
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
}
