package codex

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type configState struct {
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
		effEffort := cmp.Or(spec.Effort, cfg.ReasoningEffort)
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
	th, err := s.startThread(ctx, spec, spec.Model, spec.Effort, "")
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
	if instr := spec.Instructions + agent.PluginSkills(s.plugin); instr != "" {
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
	if instr := spec.Instructions + agent.PluginSkills(s.plugin); instr != "" {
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

type turnResult struct {
	Turn turn `json:"turn"`
}

func (s *session) ensureThreadForTurn(ctx context.Context) (string, error) {
	s.mu.Lock()
	th, needsFork := s.thread, s.cfg.needsFork
	s.mu.Unlock()
	if !needsFork {
		return th, nil
	}
	return s.rebindThread(ctx, true)
}

func (s *session) rebindThread(ctx context.Context, allowResumeFallback bool) (string, error) {
	s.mu.Lock()
	th := s.thread
	hasTurns := s.hasTurns
	spec := s.spec
	model := cmp.Or(s.cfg.model, s.cfg.defaultModel)
	effort := cmp.Or(s.cfg.effort, s.cfg.defaultEffort)
	provider := s.cfg.defaultProvider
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
		s.cfg.reportedModel = next.Model
		if s.cfg.model == "" && s.cfg.defaultModel == "" {
			s.cfg.defaultModel = next.Model
		}
	}
	s.cfg.reportedEffort = next.ReasoningEffort
	s.cfg.explicitModel = s.cfg.model != ""
	s.cfg.explicitEffort = s.cfg.effort != ""
	s.cfg.modelDirty = false
	s.cfg.effortDirty = false
	s.cfg.needsFork = false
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
	model := s.cfg.model
	if model == "" && s.cfg.modelDirty && s.cfg.defaultModel != "" {
		model = s.cfg.defaultModel
	}
	effort := s.cfg.effort
	if effort == "" && s.cfg.effortDirty && s.cfg.defaultEffort != "" {
		effort = s.cfg.defaultEffort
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
		s.cfg.explicitModel = s.cfg.model != ""
		s.cfg.modelDirty = false
	}
	if effort != "" {
		s.cfg.explicitEffort = s.cfg.effort != ""
		s.cfg.effortDirty = false
	}
	if s.turn == "" && res.Turn.ID != s.ended {
		s.turn = res.Turn.ID
	}
	s.mu.Unlock()
	return nil
}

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
			s.cfg.defaultModel = cfg.Model
		}
		s.cfg.defaultEffort = cfg.ReasoningEffort
		if cfg.ModelProvider != "" {
			s.cfg.defaultProvider = cfg.ModelProvider
		}
	}
	th, turn := s.thread, s.turn
	prevCfg, prevSpec := s.cfg, s.spec
	needFork := s.cfg.defaultProvider != "" && s.threadProvider != "" && s.threadProvider != s.cfg.defaultProvider
	if configID == string(protocol.ConfigModel) {
		s.cfg.model = value
		s.spec.Model = value
		if value != "" {
			s.cfg.explicitModel = true
			s.cfg.modelDirty = true
		} else if s.cfg.defaultModel != "" {
			s.cfg.explicitModel = false
			s.cfg.reportedModel = s.cfg.defaultModel
			s.cfg.modelDirty = true
		} else if s.cfg.explicitModel {
			needFork = true
		}
	} else {
		s.cfg.effort = value
		s.spec.Effort = value
		if value != "" {
			s.cfg.explicitEffort = true
			s.cfg.effortDirty = true
		} else if s.cfg.defaultEffort != "" {
			s.cfg.explicitEffort = false
			s.cfg.reportedEffort = s.cfg.defaultEffort
			s.cfg.effortDirty = true
		} else if s.cfg.explicitEffort {
			needFork = true
		}
	}
	if needFork {
		s.cfg.needsFork = true
	}
	s.mu.Unlock()

	if needFork && turn == "" && th != "" {
		if _, err := s.rebindThread(ctx, true); err != nil {
			s.mu.Lock()
			s.cfg, s.spec = prevCfg, prevSpec
			s.mu.Unlock()
			return agent.SessionConfig{}, err
		}
	}

	s.mu.Lock()
	effModel := cmp.Or(s.cfg.model, s.cfg.reportedModel, s.cfg.defaultModel)
	effEffort := cmp.Or(s.cfg.effort, s.cfg.reportedEffort, s.cfg.defaultEffort)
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
