package supervisor

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/daemonrpc"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *Supervisor) Handle(ctx context.Context, msg acprpc.Message, notify func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
	invalid := &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Invalid parameters for " + msg.Method}
	if (msg.ID == nil) != (msg.Method == acp.AgentMethodsSessionCancel) {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Expected a request ID except for session/cancel"}
	}
	switch msg.Method {
	case acp.AgentMethodsSessionNew:
		var req acp.NewSessionRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			return nil, invalid
		}
		start, err := daemonrpc.ParseStart(req, "")
		if err != nil {
			return nil, invalid
		}
		existed := s.get(start.SessionID) != nil
		if err := s.ensure(ctx, start); err != nil {
			return nil, sessionError(start.SessionID, err)
		}
		r := s.get(start.SessionID)
		if r == nil {
			return nil, sessionError(start.SessionID, ErrUnknownSession)
		}
		if existed && len(req.ConfigOptions) > 0 {
			if rpcErr := applyInitialConfigOptions(ctx, r, req.ConfigOptions); rpcErr != nil {
				return nil, rpcErr
			}
		}
		opts, cmds := r.setup()
		return acp.NewSessionResponse{SessionID: acp.SessionID(r.id), ConfigOptions: opts, AvailableCommands: cmds}, nil
	case acp.AgentMethodsSessionResume:
		var req acp.ResumeSessionRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil || req.SessionID == "" || req.Cwd == "" {
			return nil, invalid
		}
		if _, ok := req.ReplayFrom.(acp.ReplayFromStart); req.ReplayFrom != nil && !ok {
			return nil, invalid
		}
		id := string(req.SessionID)
		r := s.get(id)
		existed := r != nil
		if r == nil {
			if req.Meta == nil {
				return nil, sessionError(id, ErrUnknownSession)
			}
			setup := acp.NewSessionRequest{Cwd: req.Cwd, Meta: req.Meta, SystemPrompt: req.SystemPrompt, ConfigOptions: req.ConfigOptions, AdditionalDirectories: req.AdditionalDirectories, MCPServers: req.MCPServers}
			start, err := daemonrpc.ParseStart(setup, req.SessionID)
			if err != nil {
				return nil, invalid
			}
			if err := s.ensure(ctx, start); err != nil {
				return nil, sessionError(id, err)
			}
			r = s.get(id)
			if r == nil {
				return nil, sessionError(id, ErrUnknownSession)
			}
		}
		if string(req.Cwd) != r.cwd {
			return nil, invalid
		}
		if existed && len(req.ConfigOptions) > 0 {
			if rpcErr := applyInitialConfigOptions(ctx, r, req.ConfigOptions); rpcErr != nil {
				return nil, rpcErr
			}
		}
		if req.ReplayFrom != nil {
			if err := notify(acp.UpdateSessionNotification{SessionID: req.SessionID, Update: acp.SessionUpdateReplayComplete{}}); err != nil {
				return nil, sessionError(id, err)
			}
		}
		state, foreground := r.state.Snapshot()
		if state == protocol.SessionExited {
			return nil, sessionError(id, ErrUnknownSession)
		}
		if foreground == nil {
			foreground = acp.StateUpdateIdle{Value: acp.IdleStateUpdateUntagged{}}
		}
		if err := notify(acp.UpdateSessionNotification{SessionID: req.SessionID, Update: acp.SessionUpdateStateUpdate{Value: foreground}}); err != nil {
			return nil, sessionError(id, err)
		}
		opts, cmds := r.setup()
		return acp.ResumeSessionResponse{ConfigOptions: opts, AvailableCommands: cmds}, nil
	case acp.AgentMethodsSessionPrompt:
		var in protocol.Input
		if err := json.Unmarshal(msg.Params, &in); err != nil || in.SessionID == "" {
			return nil, invalid
		}
		switch in.Mode {
		case protocol.ModePrompt, protocol.ModeFollowUp, protocol.ModeSteer, protocol.ModeCommand:
		default:
			return nil, invalid
		}
		if in.Ref() == "" {
			in.SetRef(rand.Text())
		}
		if err := s.deliver(ctx, in); err != nil {
			return nil, sessionError(string(in.SessionID), err)
		}
		return acp.PromptResponse{MessageID: acp.MessageID(in.Ref())}, nil
	case acp.AgentMethodsSessionCancel:
		var req acp.CancelSessionNotification
		if err := json.Unmarshal(msg.Params, &req); err != nil || req.SessionID == "" {
			return nil, invalid
		}
		in := protocol.Input{Mode: protocol.ModeInterrupt, PromptRequest: acp.PromptRequest{SessionID: req.SessionID}}
		if err := s.deliver(ctx, in); err != nil {
			return nil, sessionError(string(req.SessionID), err)
		}
		return nil, nil
	case acp.AgentMethodsSessionClose:
		var req acp.CloseSessionRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil || req.SessionID == "" {
			return nil, invalid
		}
		id := string(req.SessionID)
		if r := s.get(id); r != nil {
			if err := r.sess.Close(ctx); err != nil {
				return nil, sessionError(id, err)
			}
			select {
			case <-r.done:
			case <-ctx.Done():
			}
		}
		return acp.CloseSessionResponse{}, nil
	case acp.AgentMethodsSessionList:
		var req acp.ListSessionsRequest
		if len(msg.Params) != 0 && json.Unmarshal(msg.Params, &req) != nil {
			return nil, invalid
		}
		if req.Cursor != nil {
			return nil, invalid
		}
		s.mu.Lock()
		sessions := make([]acp.SessionInfo, 0, len(s.sessions))
		for _, r := range s.sessions {
			if req.Cwd == nil || string(*req.Cwd) == r.cwd {
				sessions = append(sessions, acp.SessionInfo{SessionID: acp.SessionID(r.id), Cwd: acp.AbsolutePath(r.cwd)})
			}
		}
		s.mu.Unlock()
		slices.SortFunc(sessions, func(a, b acp.SessionInfo) int { return strings.Compare(string(a.SessionID), string(b.SessionID)) })
		return acp.ListSessionsResponse{Sessions: sessions}, nil
	case acp.AgentMethodsSessionStatus:
		var req acp.SessionStatusRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil || req.SessionID == "" {
			return nil, invalid
		}
		id := string(req.SessionID)
		r := s.get(id)
		if r == nil {
			return nil, sessionError(id, ErrUnknownSession)
		}
		state, foreground := r.state.Snapshot()
		if state == protocol.SessionExited {
			return nil, sessionError(id, ErrUnknownSession)
		}
		return acp.SessionStatusResponse{Status: acp.SessionStatusOpen, State: foreground}, nil
	case acp.AgentMethodsSessionSetConfigOption:
		req, err := acp.Decode[acp.SetSessionConfigOptionRequest](msg.Params)
		opt, ok := req.(acp.SetSessionConfigOptionRequestID)
		if err != nil || !ok || opt.SessionID == "" || opt.ConfigID == "" {
			return nil, invalid
		}
		if opt.ConfigID != protocol.ConfigModel && opt.ConfigID != protocol.ConfigEffort {
			return nil, invalid
		}
		id := string(opt.SessionID)
		r := s.get(id)
		if r == nil {
			return nil, sessionError(id, ErrUnknownSession)
		}
		opts, rpcErr := setLiveConfigOption(ctx, r, opt.ConfigID, opt.Value)
		if rpcErr != nil {
			return nil, rpcErr
		}
		return acp.SetSessionConfigOptionResponse{ConfigOptions: opts}, nil
	default:
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
	}
}

func sessionError(id string, err error) *acprpc.Error {
	e := &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: err.Error()}
	switch {
	case errors.Is(err, ErrAgentBusy), errors.Is(err, errs.ErrUnavailable):
		e.Code = acprpc.AgentBusy
	case errors.Is(err, ErrUnknownSession):
		e.Code = acp.ErrorCodeResourceNotFound
		e.Data, _ = acp.NewErrorData(acp.SessionNotFoundErrorData{SessionID: acp.SessionID(id)})
	case errors.Is(err, errs.ErrInvalid):
		e.Code = acp.ErrorCodeInvalidParams
	case errors.Is(err, errors.ErrUnsupported):
		e.Code = acp.ErrorCodeMethodNotFound
	case errors.Is(err, context.Canceled):
		e.Code = acp.ErrorCodeRequestCancelled
	}
	return e
}

func applyInitialConfigOptions(ctx context.Context, r *running, opts []acp.InitialSessionConfigOption) *acprpc.Error {
	for _, o := range opts {
		opt, ok := o.(acp.InitialSessionConfigOptionID)
		if !ok || (opt.ConfigID != protocol.ConfigModel && opt.ConfigID != protocol.ConfigEffort) {
			continue
		}
		if _, rpcErr := setLiveConfigOption(ctx, r, opt.ConfigID, opt.Value); rpcErr != nil {
			return rpcErr
		}
	}
	return nil
}

func setLiveConfigOption(ctx context.Context, r *running, configID acp.SessionConfigID, value acp.SessionConfigValueID) ([]acp.SessionConfigOption, *acprpc.Error) {
	updated, err := r.sess.SetConfig(ctx, string(configID), string(value))
	if errors.Is(err, errors.ErrUnsupported) {
		opts, _ := r.setup()
		for _, o := range opts {
			if v, ok := o.(acp.SessionConfigOptionSelect); ok && v.ConfigID == configID && v.CurrentValue == value {
				return opts, nil
			}
		}
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Runtime does not support live config changes"}
	}
	if err != nil {
		return nil, sessionError(r.id, err)
	}
	r.mu.Lock()
	r.options = applySessionConfigOptions(r.options, updated)
	opts := slices.Clone(r.options)
	r.mu.Unlock()
	return opts, nil
}

func applySessionConfigOptions(cur []acp.SessionConfigOption, cfg agent.SessionConfig) []acp.SessionConfigOption {
	merged := protocol.MergeConfigOptions(cur, protocol.ConfigOptions(cfg.Model, cfg.Effort))
	out := make([]acp.SessionConfigOption, 0, len(merged))
	for _, o := range merged {
		if sel, ok := o.(acp.SessionConfigOptionSelect); ok {
			if sel.ConfigID == protocol.ConfigModel && cfg.Model == "" {
				continue
			}
			if sel.ConfigID == protocol.ConfigEffort && cfg.Effort == "" {
				continue
			}
		}
		out = append(out, o)
	}
	return out
}
