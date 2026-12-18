package workflowrunner

import (
	"context"
	"crypto/rand"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/buildinfo"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

type agent struct {
	ctx  context.Context
	stop context.CancelCauseFunc
	peer *acprpc.Peer

	mu          sync.Mutex
	initialized bool
	current     *session
}

func Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	ctx, stop := context.WithCancelCause(ctx)
	a := &agent{ctx: ctx, stop: stop, peer: acprpc.NewPeer(r, w)}
	err := a.peer.Serve(ctx, a.handle, a.notify)
	stop(err)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current != nil {
		a.current.close()
	}
	return context.Cause(ctx)
}

func (a *agent) notify(m acprpc.Message) error {
	if m.Method != acp.AgentMethodsSessionCancel {
		return nil
	}
	req, err := acp.Decode[acp.CancelSessionNotification](m.Params)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.current; s != nil && req.SessionID == s.id && s.cancel != nil {
		s.cancel()
	}
	return nil
}

func (a *agent) handle(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Request cancelled"}
	}
	if m.Method == acp.AgentMethodsInitialize {
		return a.initialize(m)
	}
	if !a.initialized {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Expected initialize"}
	}

	s := a.current
	switch m.Method {
	case acp.AgentMethodsSessionNew:
		return a.open(ctx, m)
	case acp.AgentMethodsSessionList:
		if len(m.Params) == 0 {
			m.Params = []byte("{}")
		}
		req, err := acp.Decode[acp.ListSessionsRequest](m.Params)
		if err != nil || req.Cursor != nil {
			return nil, invalid("Invalid session/list parameters")
		}
		res := acp.ListSessionsResponse{Sessions: []acp.SessionInfo{}}
		if s != nil && (req.Cwd == nil || *req.Cwd == s.cwd) {
			res.Sessions = append(res.Sessions, acp.SessionInfo{SessionID: s.id, Cwd: s.cwd})
		}
		return res, nil
	case acp.AgentMethodsSessionStatus:
		req, err := acp.Decode[acp.SessionStatusRequest](m.Params)
		if err != nil || req.SessionID == "" {
			return nil, invalid("Invalid sessionId")
		}
		if s == nil || req.SessionID != s.id {
			return nil, missing(req.SessionID)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return acp.SessionStatusResponse{Status: acp.SessionStatusOpen, State: s.state}, nil
	case acp.AgentMethodsSessionResume:
		req, err := acp.Decode[acp.ResumeSessionRequest](m.Params)
		if err != nil || req.SessionID == "" {
			return nil, invalid("Invalid session/resume parameters")
		}
		if s == nil || req.SessionID != s.id {
			return nil, missing(req.SessionID)
		}
		if req.Cwd != s.cwd {
			return nil, invalid("Expected the original cwd")
		}
		if _, ok := req.ReplayFrom.(acp.ReplayFromStart); req.ReplayFrom != nil && !ok {
			return nil, invalid("Unsupported replayFrom")
		}
		s.resume(req.ReplayFrom != nil)
		return acp.ResumeSessionResponse{}, nil
	case acp.AgentMethodsSessionPrompt:
		req, err := acp.Decode[acp.PromptRequest](m.Params)
		if err != nil || req.SessionID == "" || len(req.Prompt) == 0 || req.IdempotencyKey == nil {
			return nil, invalid("Expected sessionId, prompt and idempotencyKey")
		}
		if s == nil || req.SessionID != s.id {
			return nil, missing(req.SessionID)
		}
		return s.start(ctx, req)
	case acp.AgentMethodsSessionClose:
		req, err := acp.Decode[acp.CloseSessionRequest](m.Params)
		if err != nil || req.SessionID == "" {
			return nil, invalid("Invalid sessionId")
		}
		if s != nil && req.SessionID == s.id {
			s.close()
			a.current = nil
		}
		return acp.CloseSessionResponse{}, nil
	case acp.AgentMethodsSessionCancel:
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "session/cancel must be a notification"}
	default:
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
	}
}

func (a *agent) initialize(m acprpc.Message) (any, *acprpc.Error) {
	if a.initialized {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Already initialized"}
	}
	req, err := acp.Decode[acp.InitializeRequest](m.Params)
	if err != nil || req.Info.Name == "" {
		return nil, invalid("Invalid initialize parameters")
	}
	if req.ProtocolVersion != acp.CurrentProtocolVersion {
		data, _ := acp.NewErrorData(acp.UnsupportedProtocolVersionErrorData{
			Requested: req.ProtocolVersion, Supported: []acp.ProtocolVersion{acp.CurrentProtocolVersion},
		})
		return nil, &acprpc.Error{Code: acp.ErrorCodeValue32022, Message: "Unsupported protocol version", Data: data}
	}
	caps := req.Capabilities
	if caps == nil || caps.Elicitation == nil || caps.Elicitation.Form == nil {
		return nil, invalid("Missing elicitation.form capability")
	}
	ext, ok, err := caps.Meta.Get[workflowrpc.Capabilities](workflowrpc.WorkflowKey)
	if err != nil || !ok || ext.Version != workflowrpc.Version {
		return nil, invalid("Missing or incompatible " + workflowrpc.WorkflowKey + " capability")
	}
	for _, method := range workflowrpc.Methods {
		if !slices.Contains(ext.Methods, method) {
			return nil, invalid("Missing workflow method " + method)
		}
	}
	res := acp.InitializeResponse{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "solax-workflow", Version: buildinfo.Effective()},
		Capabilities:    &acp.AgentCapabilities{Session: &acp.SessionCapabilities{Status: &acp.SessionStatusCapabilities{}}},
	}
	if err := res.Capabilities.Meta.Set(workflowrpc.WorkflowKey, workflowrpc.Capabilities{Version: workflowrpc.Version}); err != nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: err.Error()}
	}
	a.initialized = true
	return res, nil
}

func (a *agent) open(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
	if a.current != nil {
		return nil, &acprpc.Error{Code: acprpc.AgentBusy, Message: "A workflow session is already open"}
	}
	req, err := acp.Decode[acp.NewSessionRequest](m.Params)
	if err != nil || !filepath.IsAbs(string(req.Cwd)) {
		return nil, invalid("Expected an absolute cwd")
	}
	p, ok, err := req.Meta.Get[workflowrpc.Program](workflowrpc.WorkflowKey)
	if err != nil {
		return nil, invalid(err.Error())
	}
	if !ok || strings.TrimSpace(p.Source) == "" {
		return nil, invalid("Expected a workflow program with source")
	}
	if p.RunID != "" && p.Deadline.IsZero() {
		return nil, invalid("Missing workflow deadline")
	}
	vm, meta, err := load(ctx, p.Source)
	if err != nil {
		return nil, invalid(scriptError(err))
	}
	res := acp.NewSessionResponse{SessionID: acp.SessionID(rand.Text())}
	if err := res.Meta.Set(workflowrpc.WorkflowKey, meta); err != nil {
		vm.Close()
		return nil, invalid(err.Error())
	}
	if ctx.Err() != nil {
		vm.Close()
		return nil, &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Request cancelled"}
	}
	a.current = &session{
		agent: a, id: res.SessionID, cwd: req.Cwd, vm: vm, program: p,
		state: acp.StateUpdateIdle{Value: acp.IdleStateUpdateUntagged{}},
	}
	return res, nil
}

func invalid(message string) *acprpc.Error {
	return &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: message}
}

func missing(id acp.SessionID) *acprpc.Error {
	data, _ := acp.NewErrorData(acp.SessionNotFoundErrorData{SessionID: id})
	return &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "Unknown session", Data: data}
}
