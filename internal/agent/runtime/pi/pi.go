package pi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/framing"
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
		protocol.ModeFollowUp:  true,
		protocol.ModeNote:      false,
		protocol.ModeInterrupt: true,
		protocol.ModeCommand:   true,
	},
}

var builtinCommands = []command.Command{
	{Name: "new", Description: "Start a new session", Aliases: []string{"clear", "reset"}, Source: command.SourceBuiltin, Scope: command.ScopeSuper, Resets: true},
	{Name: "compact", Description: "Compact session context", ArgsHint: "[instructions]", Source: command.SourceBuiltin},
}

var terminalCommands = []command.Command{
	slash.Terminal("resume", "Pick a session interactively"),
	slash.Terminal("tree", "Browse conversation tree in TUI"),
	slash.Terminal("settings", "Open TUI settings"),
	slash.Terminal("login", "Sign in through terminal"),
	slash.Terminal("hotkeys", "Show TUI keyboard shortcuts"),
}

const startTimeout = 30 * time.Second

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
		cfg.Binary = "pi"
	}
	return &Runtime{cfg: cfg}
}

func (d *Runtime) Kind() protocol.Kind { return protocol.KindPi }

func (d *Runtime) Fingerprint() string {
	return proc.Fingerprint(d.cfg.Binary) + "|" + proc.FileFingerprint("~/.pi/agent/models.json", "~/.pi/agent/settings.json")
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
	args := []string{"--mode", "rpc"}
	if dir.Path != "" {
		args = append(args, "--session-dir", filepath.Join(dir.Path, "sessions"))
	}
	switch {
	case spec.Resume != nil && spec.Resume.Path != "":
		args = append(args, "--session", spec.Resume.Path)
	case dir.Path == "":
		args = append(args, "--no-session")
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if t := spec.EffortValue(); t != "" {
		args = append(args, "--thinking", t)
	} else if t := spec.Option("thinking", ""); t != "" {
		args = append(args, "--thinking", t)
	}
	if len(spec.Tools.Allow) > 0 {
		args = append(args, "--tools", strings.Join(spec.Tools.Allow, ","))
	}
	if len(spec.Tools.Deny) > 0 {
		args = append(args, "--exclude-tools", strings.Join(spec.Tools.Deny, ","))
	}
	if spec.Instructions != "" {
		f, ok, err := dir.WriteFile("prompt.md", spec.Instructions)
		if err != nil {
			return nil, err
		}
		if !ok {
			f = spec.Instructions
		}
		args = append(args, "--append-system-prompt", f)
	}
	for _, e := range spec.Extensions {
		args = append(args, "-e", e)
	}
	if spec.Plugin != "" {
		args = append(args, "-e", spec.Plugin)
	}

	logw := dir.Log()
	p, err := proc.Start(proc.Config{Binary: d.cfg.Binary, Args: args, Dir: spec.Dir, BaseEnv: d.cfg.Env, Env: spec.Env, Stderr: logw})
	if err != nil {
		return nil, err
	}
	dec := NewDecoder()
	dec.Run = agent.NewRun()
	s := &session{
		p: p, w: framing.NewWriter(p.Stdin), em: proc.NewEmitter(spec.SessionID), log: logw,
		dec: dec, waiting: map[string]chan response{}, seen: map[string]bool{},
	}
	go s.pump()

	hctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	st, err := s.getState(hctx)
	if err != nil {
		_ = p.Stop(context.WithoutCancel(ctx), time.Second)
		return nil, fmt.Errorf("pi: get_state: %w (stderr: %s)", err, proc.LastLine(p.StderrTail()))
	}
	ref := protocol.SessionRef{Kind: protocol.KindPi, NativeID: st.SessionID, Path: st.SessionFile}
	model, provider := spec.Model, ""
	if st.Model != nil {
		if st.Model.ID != "" {
			model = st.Model.ID
		}
		provider = st.Model.Provider
	}
	effort := cmp.Or(st.ThinkingLevel, spec.EffortValue(), spec.Option("thinking", ""))
	cmds := s.getCommands(hctx)
	s.mu.Lock()
	s.ref = ref
	s.cmds = slices.Clone(cmds)
	s.model, s.provider, s.effort = model, provider, effort
	if spec.Model == "" {
		s.defaultModel, s.defaultProvider = model, provider
	}
	if spec.EffortValue() == "" && spec.Option("thinking", "") == "" {
		s.defaultEffort = effort
	}
	if s.defaultModel == "" || s.defaultProvider == "" || s.defaultEffort == "" {
		defProv, defMod, defEff := readPiDefaultsEnv(d.cfg.Env, spec.Env)
		if s.defaultModel == "" && defMod != "" {
			s.defaultModel = defMod
			s.defaultProvider = defProv
		}
		if s.defaultEffort == "" && defEff != "" {
			s.defaultEffort = defEff
		}
	}
	titleEv, hasTitle := s.dec.NoteTitle(st.SessionName)
	s.mu.Unlock()
	s.em.Emit(agent.SessionStarted(ref, model, cmds)...)
	if effort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(model, effort)))
	}
	if hasTitle {
		s.em.Emit(titleEv)
	}
	return s, nil
}

type stateData struct {
	SessionID     string `json:"sessionId"`
	SessionFile   string `json:"sessionFile"`
	SessionName   string `json:"sessionName"`
	ThinkingLevel string `json:"thinkingLevel"`
	Model         *struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
	} `json:"model"`
}

func (s *session) getState(ctx context.Context) (stateData, error) {
	var st stateData
	err := s.command(ctx, map[string]any{"type": "get_state"}, &st)
	return st, err
}

type commandsData struct {
	Commands []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Source      string `json:"source"`
	} `json:"commands"`
}

func (s *session) getCommands(ctx context.Context) []command.Command {
	var res commandsData
	if err := s.command(ctx, map[string]any{"type": "get_commands"}, &res); err != nil {
		return command.Merge(builtinCommands, terminalCommands)
	}
	extra := make([]command.Command, 0, len(res.Commands))
	for _, c := range res.Commands {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		extra = append(extra, command.Command{
			Name:        c.Name,
			Description: c.Description,
			Source:      commandSource(c.Source),
		})
	}
	return command.Merge(builtinCommands, extra, terminalCommands)
}

func commandSource(s string) command.Source {
	switch s {
	case "extension":
		return command.SourceExtension
	case "prompt":
		return command.SourcePrompt
	case "skill":
		return command.SourceSkill
	}
	return command.SourceBuiltin
}

type response struct {
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

type session struct {
	ref protocol.SessionRef
	p   *proc.Proc
	w   *framing.Writer
	em  *proc.Emitter
	log io.Writer

	send sync.Mutex

	mu              sync.Mutex
	dec             *Decoder
	cmds            []command.Command
	model           string
	provider        string
	effort          string
	defaultModel    string
	defaultProvider string
	defaultEffort   string
	waiting         map[string]chan response
	seen            map[string]bool
	n               int
	exited          bool
}

func (s *session) Ref() protocol.SessionRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ref
}
func (s *session) Caps() protocol.Caps           { return Caps }
func (s *session) Events() <-chan protocol.Event { return s.em.Events() }
func (s *session) Emitted() uint64               { return s.em.Emitted() }

func (s *session) sendAsync(cmd map[string]any) (string, chan response, error) {
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return "", nil, errs.ErrUnavailable
	}
	s.n++
	id := fmt.Sprintf("solax-%d", s.n)
	ch := make(chan response, 1)
	s.waiting[id] = ch
	s.mu.Unlock()

	cmd["id"] = id
	if err := s.w.Write(cmd); err != nil {
		s.forget(id)
		return "", nil, err
	}
	return id, ch, nil
}

func (s *session) command(ctx context.Context, cmd map[string]any, out any) error {
	id, ch, err := s.sendAsync(cmd)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		s.forget(id)
		return ctx.Err()
	case r, ok := <-ch:
		if !ok {
			return errors.New("pi: process exited")
		}
		if !r.Success {
			return fmt.Errorf("pi: %s: %s", r.Command, r.Error)
		}
		if out != nil && len(r.Data) > 0 {
			return json.Unmarshal(r.Data, out)
		}
		return nil
	}
}

func (s *session) forget(id string) {
	s.mu.Lock()
	delete(s.waiting, id)
	s.mu.Unlock()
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

	var cmd map[string]any
	switch in.Mode {
	case protocol.ModeInterrupt:
		return agent.Accepted{}, s.command(ctx, map[string]any{"type": "abort"}, nil)
	case protocol.ModeCommand:
		return s.slash().Dispatch(ctx, s.nextInputID(in.Ref()), in, s.em, s.markSeen)
	case protocol.ModePrompt:
		if _, ok := command.Find(s.commands(), in.Text()); ok {
			return s.slash().Dispatch(ctx, s.nextInputID(in.Ref()), in, s.em, s.markSeen)
		}
		cmd = map[string]any{"type": "prompt", "message": agent.InlineReminders(in)}
	case protocol.ModeSteer:
		if _, ok := command.Unsupported(s.commands(), in.Text()); ok {
			return s.slash().Dispatch(ctx, s.nextInputID(in.Ref()), in, s.em, s.markSeen)
		}
		cmd = map[string]any{"type": "steer", "message": agent.InlineReminders(in)}
	case protocol.ModeFollowUp:
		if _, ok := command.Unsupported(s.commands(), in.Text()); ok {
			return s.slash().Dispatch(ctx, s.nextInputID(in.Ref()), in, s.em, s.markSeen)
		}
		cmd = map[string]any{"type": "follow_up", "message": agent.InlineReminders(in)}
	default:
		return agent.Accepted{}, fmt.Errorf("pi: mode %q: %w", in.Mode, errs.ErrInvalid)
	}
	return s.submit(ctx, cmd, in, s.nextInputID(in.Ref()))
}

type submitResult struct {
	Disposition string `json:"disposition"`
}

func (s *session) submit(ctx context.Context, cmd map[string]any, in protocol.Input, id string) (agent.Accepted, error) {
	if images := in.Images(); len(images) > 0 {
		imgs := make([]map[string]any, len(images))
		for i, img := range images {
			imgs[i] = map[string]any{"type": "image", "data": img.Data, "mimeType": string(img.MIMEType)}
		}
		cmd["images"] = imgs
	}
	prompt := cmd["type"] == "prompt"
	s.mu.Lock()
	if prompt {
		s.dec.NoteInput()
		s.dec.NotePrompt(id, in.Text())
	} else {
		s.dec.NotePending(id, in.Text())
	}
	s.mu.Unlock()
	if prompt {
		s.em.Emit(protocol.NewEvent("", protocol.UserMessage(id, in.Text())))
	}

	var res submitResult
	err := s.command(ctx, cmd, &res)
	handled := prompt && err == nil && res.Disposition == "handled"
	var tail []protocol.Event
	s.mu.Lock()
	switch {
	case err != nil:
		s.dec.DropInput(id)
		if prompt {
			tail = s.dec.Refused(err.Error())
		}
	case handled:
		s.dec.DropInput(id)
		s.dec.Handled()
	}
	if err == nil && in.Ref() != "" {
		s.seen[in.Ref()] = true
	}
	s.mu.Unlock()
	if err != nil {
		s.em.Emit(tail...)
		return agent.Accepted{}, err
	}
	if handled {
		s.em.Emit(protocol.NewEvent(id, protocol.Running(protocol.CauseInput)), agent.CommandEnded(id))
		return agent.Accepted{Handled: true}, nil
	}
	return agent.Accepted{}, nil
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

func (s *session) commands() []command.Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cmds)
}

type newSessionResult struct {
	Cancelled bool `json:"cancelled"`
}

func (s *session) slash() slash.Router {
	return slash.Router{
		Kind:     protocol.KindPi,
		Commands: s.commands,
		Handlers: map[string]slash.Handler{
			"new": func(ctx context.Context, call slash.Call) (agent.Accepted, error) {
				s.em.Emit(agent.CommandStarted(call.ID, call.Input.Text())...)
				var res newSessionResult
				if err := s.command(ctx, map[string]any{"type": "new_session"}, &res); err != nil {
					return slash.Settle(s.em, call.ID, acp.NoticeSeverityError, "command_failed", err.Error()), nil
				}
				if res.Cancelled {
					return slash.Settle(s.em, call.ID, acp.NoticeSeverityWarning, "command_cancelled", "new session cancelled"), nil
				}
				st, err := s.getState(ctx)
				if err != nil {
					return slash.Settle(s.em, call.ID, acp.NoticeSeverityError, "command_failed", err.Error()), nil
				}
				ref := protocol.SessionRef{Kind: protocol.KindPi, NativeID: st.SessionID, Path: st.SessionFile}
				cmds := s.getCommands(ctx)
				model, provider := "", ""
				if st.Model != nil {
					model, provider = st.Model.ID, st.Model.Provider
				}
				s.mu.Lock()
				s.ref = ref
				s.cmds = slices.Clone(cmds)
				s.dec.ResetInline()
				s.dec.ResetTitle()
				titleEv, hasTitle := s.dec.NoteTitle(st.SessionName)
				if model != "" {
					s.model = model
				}
				if provider != "" {
					s.provider = provider
				}
				if st.ThinkingLevel != "" {
					s.effort = st.ThinkingLevel
				}
				effort := s.effort
				s.mu.Unlock()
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
				s.em.Emit(agent.CommandStarted(call.ID, call.Input.Text())...)
				cmd := map[string]any{"type": "compact"}
				if call.Args != "" {
					cmd["customInstructions"] = call.Args
				}
				s.mu.Lock()
				before := s.dec.compact
				s.mu.Unlock()
				_, ch, err := s.sendAsync(cmd)
				if err != nil {
					s.em.Emit(agent.CommandEnded(call.ID))
					return agent.Accepted{}, err
				}
				go func() {
					r, ok := <-ch
					if !ok {
						s.em.Emit(agent.CommandEnded(call.ID))
						return
					}
					s.mu.Lock()
					ran := s.dec.compact != before
					s.mu.Unlock()
					if !r.Success && !ran {
						msg := r.Error
						if msg == "" {
							msg = "compaction failed"
						}
						s.em.Emit(protocol.NewEvent(call.ID, protocol.Notice(acp.NoticeSeverityError, "command_failed", msg)))
					}
					s.em.Emit(agent.CommandEnded(call.ID))
				}()
				return agent.Accepted{}, nil
			},
		},
		Fallback: func(ctx context.Context, call slash.Call) (agent.Accepted, error) {
			return s.submit(ctx, map[string]any{"type": "prompt", "message": call.CanonicalText()}, call.Input, call.ID)
		},
	}
}

func (s *session) Close(ctx context.Context) error {
	s.mu.Lock()
	busy := s.dec.Busy()
	s.mu.Unlock()
	if busy {
		actx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = s.command(actx, map[string]any{"type": "abort"}, nil)
		cancel()
	}
	return s.p.Stop(ctx, 5*time.Second)
}

var validThinkingLevels = map[string]bool{
	"off": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

type availableModelsData struct {
	Models []struct {
		Provider string `json:"provider"`
		ID       string `json:"id"`
	} `json:"models"`
}

type setModelData struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
}

// SetConfig applies a live model or effort update through pi's RPC commands.
func (s *session) SetConfig(ctx context.Context, configID, value string) (agent.SessionConfig, error) {
	s.send.Lock()
	defer s.send.Unlock()

	value = strings.TrimSpace(value)
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return agent.SessionConfig{}, errs.ErrUnavailable
	}
	curModel, curProvider, curEffort := s.model, s.provider, s.effort
	defModel, defProvider, defEffort := s.defaultModel, s.defaultProvider, s.defaultEffort
	s.mu.Unlock()

	switch configID {
	case string(protocol.ConfigModel):
		var provider, modelID string
		if value == "" {
			if defModel == "" {
				return agent.SessionConfig{}, errors.ErrUnsupported
			}
			if defProvider != "" {
				provider, modelID = defProvider, defModel
			} else {
				var err error
				provider, modelID, err = s.resolveModel(ctx, defModel, curProvider)
				if err != nil {
					return agent.SessionConfig{}, err
				}
			}
		} else {
			var err error
			provider, modelID, err = s.resolveModel(ctx, value, curProvider)
			if err != nil {
				return agent.SessionConfig{}, err
			}
		}
		var res setModelData
		if err := s.command(ctx, map[string]any{"type": "set_model", "provider": provider, "modelId": modelID}, &res); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errs.ErrUnavailable) {
				return agent.SessionConfig{}, err
			}
			return agent.SessionConfig{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
		}
		curModel = cmp.Or(res.ID, modelID)
		curProvider = cmp.Or(res.Provider, provider)
		s.mu.Lock()
		s.model, s.provider = curModel, curProvider
		s.dec.ResetInline()
		curEffort = s.effort
		s.mu.Unlock()
	case string(protocol.ConfigEffort):
		level := value
		if level == "" {
			if defEffort == "" {
				return agent.SessionConfig{}, errors.ErrUnsupported
			}
			level = defEffort
		} else if !validThinkingLevels[level] {
			return agent.SessionConfig{}, fmt.Errorf("pi: %w: unsupported thinking level %q", errs.ErrInvalid, level)
		}
		if err := s.command(ctx, map[string]any{"type": "set_thinking_level", "level": level}, nil); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errs.ErrUnavailable) {
				return agent.SessionConfig{}, err
			}
			return agent.SessionConfig{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
		}
		curEffort = level
		if st, err := s.getState(ctx); err == nil && st.ThinkingLevel != "" {
			curEffort = st.ThinkingLevel
		}
		s.mu.Lock()
		s.effort = curEffort
		curModel = s.model
		s.mu.Unlock()
	default:
		return agent.SessionConfig{}, fmt.Errorf("pi: %w: unsupported config option %q", errs.ErrInvalid, configID)
	}
	if curModel != "" || curEffort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(curModel, curEffort)))
	}
	return agent.SessionConfig{Model: curModel, Effort: curEffort}, nil
}

type piSettings struct {
	DefaultProvider      string `json:"defaultProvider"`
	DefaultModel         string `json:"defaultModel"`
	DefaultThinkingLevel string `json:"defaultThinkingLevel"`
}

func readPiDefaults(env map[string]string) (provider, model, effort string) {
	return readPiDefaultsEnv(proc.Env{}, env)
}

func readPiDefaultsEnv(base proc.Env, env map[string]string) (provider, model, effort string) {
	dir := strings.TrimSpace(base.Lookup("PI_CODING_AGENT_DIR", env))
	if dir == "" {
		home := strings.TrimSpace(base.Lookup("HOME", env))
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			dir = filepath.Join(home, ".pi", "agent")
		}
	}
	if dir == "" {
		return "", "", ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return "", "", ""
	}
	var cfg piSettings
	if json.Unmarshal(b, &cfg) != nil {
		return "", "", ""
	}
	return strings.TrimSpace(cfg.DefaultProvider), strings.TrimSpace(cfg.DefaultModel), strings.TrimSpace(cfg.DefaultThinkingLevel)
}

func (s *session) resolveModel(ctx context.Context, value, curProvider string) (provider, modelID string, err error) {
	var list availableModelsData
	if err := s.command(ctx, map[string]any{"type": "get_available_models"}, &list); err == nil && len(list.Models) > 0 {
		// 1. Exact provider/id match.
		for _, m := range list.Models {
			if m.Provider+"/"+m.ID == value {
				return m.Provider, m.ID, nil
			}
		}
		// 2. Exact id match, preferring the current provider.
		var firstIdx = -1
		for i, m := range list.Models {
			if m.ID == value {
				if m.Provider == curProvider {
					return m.Provider, m.ID, nil
				}
				if firstIdx < 0 {
					firstIdx = i
				}
			}
		}
		if firstIdx >= 0 {
			m := list.Models[firstIdx]
			return m.Provider, m.ID, nil
		}
		// 3. Case-insensitive provider/id or id match.
		for _, m := range list.Models {
			if strings.EqualFold(m.Provider+"/"+m.ID, value) {
				return m.Provider, m.ID, nil
			}
		}
		firstIdx = -1
		for i, m := range list.Models {
			if strings.EqualFold(m.ID, value) {
				if m.Provider == curProvider {
					return m.Provider, m.ID, nil
				}
				if firstIdx < 0 {
					firstIdx = i
				}
			}
		}
		if firstIdx >= 0 {
			m := list.Models[firstIdx]
			return m.Provider, m.ID, nil
		}
		return "", "", fmt.Errorf("pi: %w: model %q not found", errs.ErrInvalid, value)
	}
	if p, id, ok := strings.Cut(value, "/"); ok && p != "" && id != "" {
		return p, id, nil
	}
	return curProvider, value, nil
}

var dialogs = map[string]bool{"select": true, "confirm": true, "input": true, "editor": true}

type recordHead struct {
	Type string `json:"type"`
}

func (s *session) pump() {
	r := framing.NewReader(s.p.Stdout)
	for {
		rec, err := r.Next()
		if err != nil {
			break
		}
		var head recordHead
		if err := json.Unmarshal(rec, &head); err != nil {
			fmt.Fprintf(s.log, "solax: skip output that is not JSON: %.200s\n", rec)
			continue
		}
		switch head.Type {
		case "response":
			var res response
			_ = json.Unmarshal(rec, &res)
			s.mu.Lock()
			ch, ok := s.waiting[res.ID]
			delete(s.waiting, res.ID)
			s.mu.Unlock()
			if ok {
				ch <- res
			}
			continue
		case "extension_ui_request":
			var req uiRequest
			_ = json.Unmarshal(rec, &req)
			s.handleUI(req)
			continue
		}
		s.mu.Lock()
		evs, derr := s.dec.Decode(rec)
		turn := s.dec.TurnID()
		s.mu.Unlock()
		if derr != nil {
			fmt.Fprintf(s.log, "solax: %v\n", derr)
			s.em.Emit(protocol.NewEvent(turn, protocol.Notice(acp.NoticeSeverityWarning, "decode_error", derr.Error())))
			continue
		}
		s.em.Emit(evs...)
	}
	code, _ := s.p.Wait()
	s.mu.Lock()
	s.exited = true
	for id, ch := range s.waiting {
		close(ch)
		delete(s.waiting, id)
	}
	var tail []protocol.Event
	if s.dec.Busy() {
		tail = append(tail, protocol.NewEvent(s.dec.turn, protocol.Failed("agent process exited", nil)))
	}
	ref := s.ref
	s.mu.Unlock()
	s.em.Emit(append(tail, agent.SessionExited(ref, code, proc.LastLine(s.p.StderrTail())))...)
	s.em.Close()
}

type uiRequest struct {
	ID         string `json:"id"`
	Method     string `json:"method"`
	Message    string `json:"message"`
	NotifyType string `json:"notifyType"`
}

func (s *session) handleUI(req uiRequest) {
	switch {
	case req.Method == "notify" && strings.TrimSpace(req.Message) != "":
		s.em.Emit(protocol.NewEvent(s.turnID(), protocol.Notice(notifySeverity(req.NotifyType), "extension_notify", req.Message)))
	case req.Method == "editor":
		_ = s.w.Write(map[string]any{"type": "extension_ui_response", "id": req.ID, "cancelled": true})
		s.em.Emit(protocol.NewEvent(s.turnID(), protocol.Notice(acp.NoticeSeverityWarning, "command_unsupported", "interactive terminal editor is not supported")))
	case dialogs[req.Method]:
		_ = s.w.Write(map[string]any{"type": "extension_ui_response", "id": req.ID, "cancelled": true})
		s.em.Emit(protocol.NewEvent(s.turnID(), protocol.Notice(acp.NoticeSeverityWarning, "dialog_cancelled", "extension dialog cancelled: "+req.Method)))
	}
}

func (s *session) turnID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dec.TurnID()
}

func notifySeverity(t string) acp.NoticeSeverity {
	switch strings.ToLower(t) {
	case "error":
		return acp.NoticeSeverityError
	case "warning", "warn":
		return acp.NoticeSeverityWarning
	}
	return acp.NoticeSeverityInfo
}
