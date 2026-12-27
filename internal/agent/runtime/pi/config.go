package pi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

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
		} else if !slices.Contains(protocol.KindPi.EffortLevels(), level) {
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
		match := func(eq func(a, b string) bool) (string, string, bool) {
			for _, m := range list.Models {
				if eq(m.Provider+"/"+m.ID, value) {
					return m.Provider, m.ID, true
				}
			}
			firstIdx := -1
			for i, m := range list.Models {
				if eq(m.ID, value) {
					if m.Provider == curProvider {
						return m.Provider, m.ID, true
					}
					if firstIdx < 0 {
						firstIdx = i
					}
				}
			}
			if firstIdx >= 0 {
				m := list.Models[firstIdx]
				return m.Provider, m.ID, true
			}
			return "", "", false
		}
		if p, id, ok := match(func(a, b string) bool { return a == b }); ok {
			return p, id, nil
		}
		if p, id, ok := match(strings.EqualFold); ok {
			return p, id, nil
		}
		return "", "", fmt.Errorf("pi: %w: model %q not found", errs.ErrInvalid, value)
	}
	if p, id, ok := strings.Cut(value, "/"); ok && p != "" && id != "" {
		return p, id, nil
	}
	return curProvider, value, nil
}
