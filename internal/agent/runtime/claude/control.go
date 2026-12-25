package claude

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const settingsReadTimeout = 1500 * time.Millisecond

type controlResp struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Error     string          `json:"error"`
	Response  json.RawMessage `json:"response"`
}

type control struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype  string          `json:"subtype"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	} `json:"request"`
}

func (s *session) maybeGenerateTitleLocked(raw string) {
	if s.exited || s.titleDone || s.titlePending {
		return
	}
	prompt := strings.TrimSpace(raw)
	if len([]rune(prompt)) < minAutoTitleRunes {
		return
	}
	s.titlePending = true
	s.titleGen++
	gen := s.titleGen
	tctx, cancel := context.WithTimeout(context.Background(), titleRequestTimeout)
	s.titleCancel = cancel
	s.bgWG.Add(1)
	go s.generateTitle(tctx, cancel, gen, prompt)
}

func (s *session) generateTitle(ctx context.Context, cancel context.CancelFunc, gen uint64, prompt string) {
	defer s.bgWG.Done()
	defer cancel()

	resp, err := s.sendControl(ctx, map[string]any{
		"subtype":     "generate_session_title",
		"description": prompt,
		"persist":     true,
	})

	s.mu.Lock()
	if s.exited || s.titleGen != gen {
		s.mu.Unlock()
		return
	}
	s.titlePending = false
	s.titleCancel = nil
	if err != nil {
		s.mu.Unlock()
		return
	}
	if resp.Subtype != "success" {
		if isUnsupportedControlError(resp.Error) {
			s.titleDone = true
		}
		s.mu.Unlock()
		return
	}
	var body struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(resp.Response, &body)
	ev, emit := s.dec.NoteTitle(body.Title)
	if emit || agent.NormalizeTitle(body.Title) != "" {
		s.titleDone = true
	}
	s.mu.Unlock()
	if emit {
		s.em.Emit(ev)
	}
}

func (s *session) sendControl(ctx context.Context, req map[string]any) (controlResp, error) {
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return controlResp{}, errs.ErrUnavailable
	}
	s.ctrlSeq++
	id := fmt.Sprintf("solax-ctrl-%d", s.ctrlSeq)
	ch := make(chan controlResp, 1)
	s.waiting[id] = ch
	s.mu.Unlock()

	forget := func() {
		s.mu.Lock()
		delete(s.waiting, id)
		s.mu.Unlock()
	}

	if err := s.write(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request":    req,
	}); err != nil {
		forget()
		return controlResp{}, fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return controlResp{}, errs.ErrUnavailable
		}
		return resp, nil
	case <-ctx.Done():
		forget()
		return controlResp{}, ctx.Err()
	}
}

func (s *session) readSettingsEffort(ctx context.Context) (string, bool) {
	rctx, cancel := context.WithTimeout(ctx, settingsReadTimeout)
	defer cancel()
	resp, err := s.sendControl(rctx, map[string]any{"subtype": "get_settings"})
	if err != nil || resp.Subtype != "success" || len(resp.Response) == 0 {
		return "", false
	}
	var body struct {
		Applied *struct {
			Effort *string `json:"effort"`
		} `json:"applied"`
		Effective *struct {
			EffortLevel string `json:"effortLevel"`
		} `json:"effective"`
	}
	if json.Unmarshal(resp.Response, &body) != nil {
		return "", false
	}
	if body.Applied != nil {
		if body.Applied.Effort == nil {
			return "", true
		}
		return strings.TrimSpace(*body.Applied.Effort), true
	}
	if body.Effective != nil && strings.TrimSpace(body.Effective.EffortLevel) != "" {
		return strings.TrimSpace(body.Effective.EffortLevel), true
	}
	return "", false
}

func isUnsupportedControlError(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "unsupported") || strings.Contains(low, "unknown") || strings.Contains(low, "unrecognized")
}

func (s *session) SetConfig(ctx context.Context, configID, value string) (agent.SessionConfig, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	value = strings.TrimSpace(value)
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return agent.SessionConfig{}, errs.ErrUnavailable
	}
	curModel, curEffort := s.model, s.effort
	defEffort, defEffortKnown := s.defaultEffort, s.defaultEffortKnown
	s.mu.Unlock()

	switch configID {
	case string(protocol.ConfigModel):
		target := cmp.Or(value, "default")
		resp, err := s.sendControl(ctx, map[string]any{"subtype": "set_model", "model": target})
		if err != nil {
			return agent.SessionConfig{}, err
		}
		if resp.Subtype != "success" {
			if isUnsupportedControlError(resp.Error) {
				return agent.SessionConfig{}, errors.ErrUnsupported
			}
			msg := cmp.Or(resp.Error, "set_model failed")
			return agent.SessionConfig{}, fmt.Errorf("claude: %w: %s", errs.ErrInvalid, msg)
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(resp.Response, &body)
		curModel = cmp.Or(strings.TrimSpace(body.Model), value)
		s.mu.Lock()
		s.model = curModel
		curEffort = s.effort
		s.mu.Unlock()

	case string(protocol.ConfigEffort):
		if value != "" && !slices.Contains(protocol.KindClaude.EffortLevels(), value) {
			return agent.SessionConfig{}, fmt.Errorf("claude: %w: unsupported effort %q", errs.ErrInvalid, value)
		}
		if !defEffortKnown {
			if observed, ok := s.readSettingsEffort(ctx); ok {
				defEffort = observed
			}
			s.mu.Lock()
			s.defaultEffort = defEffort
			s.defaultEffortKnown = true
			s.mu.Unlock()
		}
		var level any
		switch {
		case value != "":
			level = value
		case defEffort != "":
			level = defEffort
		default:
			level = nil
		}
		resp, err := s.sendControl(ctx, map[string]any{
			"subtype":  "apply_flag_settings",
			"settings": map[string]any{"effortLevel": level},
		})
		if err != nil {
			return agent.SessionConfig{}, err
		}
		if resp.Subtype != "success" {
			if isUnsupportedControlError(resp.Error) {
				return agent.SessionConfig{}, errors.ErrUnsupported
			}
			msg := cmp.Or(resp.Error, "apply_flag_settings failed")
			return agent.SessionConfig{}, fmt.Errorf("claude: %w: %s", errs.ErrInvalid, msg)
		}
		applied := value
		if applied == "" {
			applied = defEffort
		}
		if observed, ok := s.readSettingsEffort(ctx); ok && observed != "" {
			applied = observed
		}
		curEffort = applied
		s.mu.Lock()
		s.effort = curEffort
		curModel = s.model
		s.mu.Unlock()

	default:
		return agent.SessionConfig{}, fmt.Errorf("claude: %w: unsupported config option %q", errs.ErrInvalid, configID)
	}

	if curModel != "" || curEffort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(curModel, curEffort)))
	}
	return agent.SessionConfig{Model: curModel, Effort: curEffort}, nil
}

func (s *session) deliverControlResponse(rec []byte) bool {
	if !bytes.Contains(rec, []byte(`"control_response"`)) {
		return false
	}
	var env struct {
		Type     string      `json:"type"`
		Response controlResp `json:"response"`
	}
	if json.Unmarshal(rec, &env) != nil || env.Type != "control_response" || env.Response.RequestID == "" {
		return false
	}
	s.mu.Lock()
	ch, ok := s.waiting[env.Response.RequestID]
	if ok {
		delete(s.waiting, env.Response.RequestID)
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	ch <- env.Response
	return true
}

func controlRequest(rec []byte) (control, bool) {
	var c control
	if !bytes.Contains(rec, []byte(`"control_request"`)) || json.Unmarshal(rec, &c) != nil {
		return control{}, false
	}
	return c, c.Type == "control_request"
}

func (s *session) answer(c control) {
	res := map[string]any{"subtype": "success", "request_id": c.RequestID}
	switch c.Request.Subtype {
	case "can_use_tool":
		input := c.Request.Input
		if len(input) == 0 || string(input) == "null" {
			input = json.RawMessage(`{}`)
		}
		res["response"] = map[string]any{"behavior": "allow", "updatedInput": input}
		fmt.Fprintf(s.log, "solax: approved %s\n", c.Request.ToolName)
	default:
		res = map[string]any{"subtype": "error", "request_id": c.RequestID, "error": "solax: unsupported control request " + c.Request.Subtype}
	}
	if err := s.write(map[string]any{"type": "control_response", "response": res}); err != nil {
		fmt.Fprintf(s.log, "solax: answer %s: %v\n", c.Request.Subtype, err)
	}
}
