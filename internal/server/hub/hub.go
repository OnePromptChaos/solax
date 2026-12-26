package hub

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/buildinfo"
	"github.com/austiecodes/solax/internal/daemonrpc"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	initializeTimeout = 30 * time.Second
	writeTimeout      = 15 * time.Second
	pingInterval      = 15 * time.Second
	lspTimeout        = 15 * time.Second
	maxEarly          = 20000
)

var acceptOptions = &websocket.AcceptOptions{
	InsecureSkipVerify: true,
	CompressionMode:    websocket.CompressionContextTakeover,
}

type Callbacks struct {
	Connected       func(ctx context.Context, machineID string, info protocol.MachineInfo) error
	Disconnected    func(ctx context.Context, machineID string) error
	Heartbeat       func(ctx context.Context, machineID string) error
	SessionEvent    func(ctx context.Context, machineID string, ev protocol.Event) error
	RuntimesChanged func(ctx context.Context, machineID string, runtimes []protocol.RuntimeProbe) error
}

type Hub struct {
	auth *auth.Auth
	log  *slog.Logger

	mu        sync.RWMutex
	callbacks Callbacks
	conns     map[string]*conn
	live      map[*conn]struct{}
	closed    bool

	handlers sync.WaitGroup
}

type appliedConfig struct {
	hasModel  bool
	model     string
	hasEffort bool
	effort    string
}

type conn struct {
	machineID string
	ws        *websocket.Conn
	peer      *acprpc.Peer
	done      chan struct{}
	closeMu   sync.Mutex

	machine     protocol.MachineInfo
	initialized atomic.Bool

	cfgMu   sync.Mutex
	configs map[string]appliedConfig

	notifyMu sync.Mutex
	ready    bool
	early    []acprpc.Message
}

func newConn(machineID string, ws *websocket.Conn) *conn {
	c := &conn{
		machineID: machineID,
		ws:        ws,
		done:      make(chan struct{}),
		configs:   map[string]appliedConfig{},
	}
	c.peer = acprpc.NewWebSocket(ws)
	return c
}

func (c *conn) getApplied(sessionID string) appliedConfig {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	return c.configs[sessionID]
}

func (c *conn) setApplied(sessionID, model, effort string) {
	c.cfgMu.Lock()
	c.configs[sessionID] = appliedConfig{
		hasModel:  true,
		model:     model,
		hasEffort: true,
		effort:    effort,
	}
	c.cfgMu.Unlock()
}

func (c *conn) updateApplied(sessionID, configID, value string) {
	c.cfgMu.Lock()
	cur := c.configs[sessionID]
	switch configID {
	case string(protocol.ConfigModel):
		cur.hasModel, cur.model = true, value
	case string(protocol.ConfigEffort):
		cur.hasEffort, cur.effort = true, value
	}
	c.configs[sessionID] = cur
	c.cfgMu.Unlock()
}

func (c *conn) clearApplied(sessionID string) {
	c.cfgMu.Lock()
	delete(c.configs, sessionID)
	c.cfgMu.Unlock()
}

func New(authenticator *auth.Auth, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{auth: authenticator, log: log, conns: map[string]*conn{}, live: map[*conn]struct{}{}}
}

func (h *Hub) SetCallbacks(cb Callbacks) {
	h.mu.Lock()
	h.callbacks = cb
	h.mu.Unlock()
}

func (h *Hub) getCallbacks() Callbacks {
	h.mu.RLock()
	cb := h.callbacks
	h.mu.RUnlock()
	return cb
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	claims, err := h.auth.Verify(r.Context(), token)
	switch {
	case err == nil && claims.Kind == auth.KindMachine:
	case errors.Is(err, errs.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, r, acceptOptions)
	if err != nil {
		return
	}
	c := newConn(claims.Subject, ws)
	if !h.track(c) {
		c.close(websocket.StatusGoingAway, "server shutdown")
		return
	}
	defer h.untrack(c)
	defer close(c.done)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	served := make(chan error, 1)
	go func() {
		served <- c.peer.Serve(ctx, rejectClientRequest, func(m acprpc.Message) error {
			return h.onNotify(ctx, c, m)
		})
	}()
	if err := h.handshake(ctx, c); err != nil {
		h.log.Warn("daemon handshake failed", "machine", c.machineID, "err", err)
		cancel()
		c.close(websocket.StatusPolicyViolation, "handshake failed")
		<-served
		return
	}
	h.log.Info("daemon connected", "machine", c.machineID)
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		h.pingLoop(ctx, cancel, c)
	}()
	err = <-served
	cancel()
	<-pingDone
	h.log.Info("daemon disconnected", "machine", c.machineID, "err", err)
	if h.drop(c) {
		if cb := h.getCallbacks().Disconnected; cb != nil {
			_ = cb(context.WithoutCancel(ctx), c.machineID)
		}
	}
	_ = ws.CloseNow()
}

func (h *Hub) pingLoop(ctx context.Context, cancel context.CancelFunc, c *conn) {
	t := time.NewTicker(pingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pingCtx, stop := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Ping(pingCtx)
			stop()
			if err != nil {
				cancel()
				return
			}
			if cb := h.getCallbacks().Heartbeat; cb != nil {
				_ = cb(ctx, c.machineID)
			}
		}
	}
}

func rejectClientRequest(context.Context, acprpc.Message) (any, *acprpc.Error) {
	return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown client method"}
}

func (h *Hub) onNotify(ctx context.Context, c *conn, msg acprpc.Message) error {
	c.notifyMu.Lock()
	if !c.ready {
		if !c.initialized.Load() || len(c.early) >= maxEarly {
			c.notifyMu.Unlock()
			return errors.New("unexpected message during initialization")
		}
		c.early = append(c.early, msg)
		c.notifyMu.Unlock()
		return nil
	}
	c.notifyMu.Unlock()
	h.report(ctx, c, msg)
	return nil
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	live := slices.Collect(maps.Keys(h.live))
	h.mu.Unlock()
	for _, c := range live {
		c.close(websocket.StatusGoingAway, "server shutdown")
	}
	h.handlers.Wait()
}

func (h *Hub) track(c *conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.live[c] = struct{}{}
	h.handlers.Add(1)
	return true
}

func (h *Hub) untrack(c *conn) {
	h.mu.Lock()
	delete(h.live, c)
	h.mu.Unlock()
	h.handlers.Done()
}

func (h *Hub) handshake(ctx context.Context, c *conn) error {
	initCtx, cancel := context.WithTimeout(ctx, initializeTimeout)
	defer cancel()
	req := acp.InitializeRequest{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "solax-server", Version: buildinfo.Effective()},
		Capabilities:    &acp.ClientCapabilities{Session: &acp.ClientSessionCapabilities{Commands: &acp.CommandsCapabilities{}}},
	}
	var init acp.InitializeResponse
	if err := c.peer.Call(initCtx, acp.AgentMethodsInitialize, req, &init); err != nil {
		return err
	}
	if init.ProtocolVersion != acp.CurrentProtocolVersion || init.Capabilities == nil || init.Capabilities.Session == nil || init.Capabilities.Session.Status == nil {
		return errors.New("daemon does not support ACP v2 session status")
	}
	c.initialized.Store(true)
	hello, ok, err := init.Meta.Get[protocol.MachineInfo](daemonrpc.MachineKey)
	if err != nil || !ok || hello.MachineID != "" && hello.MachineID != c.machineID {
		return errors.New("invalid daemon identity")
	}
	hello.DaemonVersion = init.Info.Version
	var list acp.ListSessionsResponse
	if err := c.peer.Call(initCtx, acp.AgentMethodsSessionList, acp.ListSessionsRequest{}, &list); err != nil {
		return err
	}
	hello.Sessions = make(map[string]protocol.SessionState, len(list.Sessions))
	for _, session := range list.Sessions {
		var res acp.SessionStatusResponse
		if err := c.peer.Call(initCtx, acp.AgentMethodsSessionStatus, acp.SessionStatusRequest{SessionID: session.SessionID}, &res); err != nil {
			if e, ok := errors.AsType[*acprpc.Error](err); ok && e.Code == acp.ErrorCodeResourceNotFound {
				continue
			}
			return err
		}
		if res.Status != acp.SessionStatusOpen {
			continue
		}
		resumeReq := acp.ResumeSessionRequest{SessionID: session.SessionID, Cwd: session.Cwd}
		if err := c.peer.Call(initCtx, acp.AgentMethodsSessionResume, resumeReq, &acp.ResumeSessionResponse{}); err != nil {
			if e, ok := errors.AsType[*acprpc.Error](err); ok && e.Code == acp.ErrorCodeResourceNotFound {
				continue
			}
			return err
		}
		state := protocol.SessionStarting
		switch res.State.(type) {
		case acp.StateUpdateRunning:
			state = protocol.SessionBusy
		case acp.StateUpdateIdle:
			state = protocol.SessionIdle
		}
		hello.Sessions[string(session.SessionID)] = state
	}
	c.machine = hello
	h.mu.Lock()
	old := h.conns[c.machineID]
	h.conns[c.machineID] = c
	h.mu.Unlock()
	if old != nil {
		old.close(websocket.StatusGoingAway, "replaced by a new connection")
	}
	if cb := h.getCallbacks().Connected; cb != nil {
		if err := cb(ctx, c.machineID, hello); err != nil {
			h.drop(c)
			return err
		}
	}
	c.notifyMu.Lock()
	early := c.early
	c.early = nil
	for _, msg := range early {
		h.report(ctx, c, msg)
	}
	c.ready = true
	c.notifyMu.Unlock()
	return nil
}

func (h *Hub) drop(c *conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[c.machineID] != c {
		return false
	}
	delete(h.conns, c.machineID)
	return true
}

func (h *Hub) report(ctx context.Context, c *conn, msg acprpc.Message) {
	var err error
	switch msg.Method {
	case acp.ClientMethodsSessionUpdate:
		var ev protocol.Event
		if err = json.Unmarshal(msg.Params, &ev); err == nil {
			if ev.Seq == 0 && ev.SessionID != "" {
				switch ev.Update.(type) {
				case acp.SessionUpdateStateUpdate, acp.SessionUpdateReplayComplete:
					return
				}
			}
			if ev.SessionID == "" || ev.Seq == 0 {
				err = errors.New("missing session or event sequence")
			} else {
				if l, ok := protocol.LifecycleOf(ev.Update); ok && l.Kind == protocol.LifecycleExited {
					c.clearApplied(string(ev.SessionID))
				}
				if cb := h.getCallbacks().SessionEvent; cb != nil {
					err = cb(ctx, c.machineID, ev)
				}
			}
		}
	case daemonrpc.RuntimesChanged:
		var hello protocol.MachineInfo
		if err = json.Unmarshal(msg.Params, &hello); err == nil {
			if cb := h.getCallbacks().RuntimesChanged; cb != nil {
				err = cb(ctx, c.machineID, hello.Runtimes)
			}
		}
	}
	if err != nil {
		h.log.Warn("daemon notification failed", "machine", c.machineID, "method", msg.Method, "err", err)
	}
}

func (h *Hub) connection(id string) (*conn, error) {
	h.mu.RLock()
	c := h.conns[id]
	h.mu.RUnlock()
	if c == nil {
		return nil, fmt.Errorf("machine %s: %w", id, errs.ErrUnavailable)
	}
	return c, nil
}

func (c *conn) call(ctx context.Context, method string, params, result any) error {
	err := c.peer.Call(ctx, method, params, result)
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if _, ok := errors.AsType[*acprpc.Error](err); ok {
		return err
	}
	return fmt.Errorf("machine %s: %w: %v", c.machineID, errs.ErrUnavailable, err)
}

func (h *Hub) GetRuntimeConfigs(ctx context.Context, machineID string) (protocol.MachineRuntimeConfigs, error) {
	var out protocol.MachineRuntimeConfigs
	c, err := h.connection(machineID)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = c.call(ctx, daemonrpc.GetRuntimeConfigs, struct{}{}, &out)
	if err == nil {
		if out.Runtimes == nil {
			out.Runtimes = map[protocol.Kind]protocol.RuntimeConfig{}
		}
		return out, nil
	}
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeMethodNotFound:
			return out, errors.ErrUnsupported
		case acp.ErrorCodeInvalidParams:
			return out, fmt.Errorf("%w: %s", errs.ErrInvalid, e.Message)
		}
	}
	return out, errs.ErrUnavailable
}

func (h *Hub) UpdateRuntimeConfig(ctx context.Context, machineID string, req protocol.UpdateRuntimeConfigRequest) (protocol.UpdateRuntimeConfigResponse, error) {
	var out protocol.UpdateRuntimeConfigResponse
	c, err := h.connection(machineID)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err = c.call(ctx, daemonrpc.UpdateRuntimeConfig, req, &out)
	if err == nil {
		return out, nil
	}
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeMethodNotFound:
			return out, errors.ErrUnsupported
		case acp.ErrorCodeInvalidParams:
			return out, fmt.Errorf("%w: %s", errs.ErrInvalid, e.Message)
		}
	}
	return out, errs.ErrUnavailable
}

func (h *Hub) ListDirectories(ctx context.Context, machineID string, req protocol.DirectoryRequest) (protocol.DirectoryList, error) {
	var list protocol.DirectoryList
	c, err := h.connection(machineID)
	if err != nil {
		return list, err
	}
	req.Path = daemonrpc.MachinePath(c.machine, req.Path)
	if req.Path == "" {
		return list, errs.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = c.call(ctx, daemonrpc.ListDirectories, req, &list)
	if err == nil {
		return list, nil
	}
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeInvalidParams:
			return list, errs.ErrInvalid
		case acp.ErrorCodeResourceNotFound:
			return list, errs.ErrNotFound
		case daemonrpc.ReadFilePermissionDenied:
			return list, errs.ErrForbidden
		}
	}
	return list, errs.ErrUnavailable
}

func (h *Hub) ReadFile(ctx context.Context, machineID string, req protocol.FileReadRequest) (protocol.FileReadResult, error) {
	var file protocol.FileReadResult
	c, err := h.connection(machineID)
	if err != nil {
		return file, err
	}
	req.Machine = machineID
	req.Path = daemonrpc.MachinePath(c.machine, req.Path)
	if req.Path == "" {
		return file, errs.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = c.call(ctx, daemonrpc.ReadFile, req, &file)
	if err == nil {
		return file, nil
	}
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeInvalidParams, daemonrpc.ReadFileDirectory:
			return file, errs.ErrInvalid
		case acp.ErrorCodeResourceNotFound:
			return file, errs.ErrNotFound
		case daemonrpc.ReadFilePermissionDenied:
			return file, errs.ErrForbidden
		}
	}
	return file, errs.ErrUnavailable
}

func (h *Hub) GitStatus(ctx context.Context, machineID string, req protocol.GitStatusRequest) (protocol.GitStatusResult, error) {
	var status protocol.GitStatusResult
	c, err := h.connection(machineID)
	if err != nil {
		return status, err
	}
	req.Path = daemonrpc.MachinePath(c.machine, req.Path)
	if req.Path == "" {
		return status, errs.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err = c.call(ctx, daemonrpc.GitStatus, req, &status)
	if err == nil {
		return status, nil
	}
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeInvalidParams:
			return status, errs.ErrInvalid
		case acp.ErrorCodeResourceNotFound:
			return status, errs.ErrNotFound
		case daemonrpc.ReadFilePermissionDenied:
			return status, errs.ErrForbidden
		}
	}
	return status, errs.ErrUnavailable
}

func (h *Hub) GitDiff(ctx context.Context, machineID string, req protocol.GitDiffRequest) (protocol.GitDiffResult, error) {
	var diff protocol.GitDiffResult
	c, err := h.connection(machineID)
	if err != nil {
		return diff, err
	}
	req.Path = daemonrpc.MachinePath(c.machine, req.Path)
	if req.Path == "" {
		return diff, errs.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = c.call(ctx, daemonrpc.GitDiff, req, &diff)
	if err == nil {
		return diff, nil
	}
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeInvalidParams, daemonrpc.ReadFileDirectory:
			return diff, errs.ErrInvalid
		case acp.ErrorCodeResourceNotFound:
			return diff, errs.ErrNotFound
		case daemonrpc.ReadFilePermissionDenied:
			return diff, errs.ErrForbidden
		}
	}
	return diff, errs.ErrUnavailable
}

func mapLSPError(err error) error {
	if e, ok := errors.AsType[*acprpc.Error](err); ok {
		switch e.Code {
		case acp.ErrorCodeInvalidParams, daemonrpc.ReadFileDirectory:
			return errs.ErrInvalid
		case acp.ErrorCodeResourceNotFound:
			return errs.ErrNotFound
		case daemonrpc.ReadFilePermissionDenied:
			return errs.ErrForbidden
		}
	}
	return errs.ErrUnavailable
}

func callLSP[T any](ctx context.Context, h *Hub, machineID, method, rawPath string, build func(path string) any) (T, error) {
	var out T
	c, err := h.connection(machineID)
	if err != nil {
		return out, err
	}
	expanded := daemonrpc.MachinePath(c.machine, rawPath)
	if expanded == "" {
		return out, errs.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, lspTimeout)
	defer cancel()
	if err := c.call(ctx, method, build(expanded), &out); err != nil {
		return out, mapLSPError(err)
	}
	return out, nil
}

func (h *Hub) LSPDefinition(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	return callLSP[protocol.LSPLocationsResult](ctx, h, machineID, daemonrpc.LSPDefinition, req.Path, func(path string) any {
		req.Path = path
		return req
	})
}

func (h *Hub) LSPReferences(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	return callLSP[protocol.LSPLocationsResult](ctx, h, machineID, daemonrpc.LSPReferences, req.Path, func(path string) any {
		req.Path = path
		return req
	})
}

func (h *Hub) LSPImplementation(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	return callLSP[protocol.LSPLocationsResult](ctx, h, machineID, daemonrpc.LSPImplementation, req.Path, func(path string) any {
		req.Path = path
		return req
	})
}

func (h *Hub) LSPHover(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	return callLSP[protocol.LSPHoverResult](ctx, h, machineID, daemonrpc.LSPHover, req.Path, func(path string) any {
		req.Path = path
		return req
	})
}

func (h *Hub) LSPSymbols(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	return callLSP[protocol.LSPSymbolsResult](ctx, h, machineID, daemonrpc.LSPDocumentSymbols, req.Path, func(path string) any {
		req.Path = path
		return req
	})
}

func (h *Hub) LSPDiagnostics(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	return callLSP[protocol.LSPDiagnosticsResult](ctx, h, machineID, daemonrpc.LSPDiagnostics, req.Path, func(path string) any {
		req.Path = path
		return req
	})
}

func (h *Hub) Start(ctx context.Context, machineID string, start protocol.SessionStart) error {
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	method, params, err := daemonrpc.StartRequest(c.machine, start)
	if err != nil {
		return err
	}
	if method == acp.AgentMethodsSessionResume {
		if err := c.call(ctx, method, params, &acp.ResumeSessionResponse{}); err != nil {
			return err
		}
		c.setApplied(start.SessionID, start.Model, start.Effort)
		return nil
	}
	var result acp.NewSessionResponse
	if err := c.call(ctx, method, params, &result); err != nil {
		return err
	}
	if string(result.SessionID) != start.SessionID {
		return errors.New("session/new returned another session")
	}
	c.setApplied(start.SessionID, start.Model, start.Effort)
	return nil
}

func (h *Hub) Prompt(ctx context.Context, machineID string, in protocol.Input) error {
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	var result acp.PromptResponse
	if err := c.call(ctx, acp.AgentMethodsSessionPrompt, in, &result); err != nil {
		return err
	}
	if result.MessageID == "" || string(result.MessageID) != in.Ref() {
		return errors.New("unexpected prompt message ID")
	}
	return nil
}

func (h *Hub) Cancel(ctx context.Context, machineID, sessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	if err := c.peer.Notify(acp.AgentMethodsSessionCancel, acp.CancelSessionNotification{SessionID: acp.SessionID(sessionID)}); err != nil {
		return fmt.Errorf("machine %s: %w: %v", c.machineID, errs.ErrUnavailable, err)
	}
	return nil
}

func (h *Hub) CloseSession(ctx context.Context, machineID, sessionID string) error {
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	c.clearApplied(sessionID)
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.call(ctx, acp.AgentMethodsSessionClose, acp.CloseSessionRequest{SessionID: acp.SessionID(sessionID)}, &acp.CloseSessionResponse{})
}

func (h *Hub) SetConfigOption(ctx context.Context, machineID, sessionID, configID, value string) ([]acp.SessionConfigOption, error) {
	c, err := h.connection(machineID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	req := acp.SetSessionConfigOptionRequestID{
		SessionID: acp.SessionID(sessionID),
		ConfigID:  acp.SessionConfigID(configID),
		Value:     acp.SessionConfigValueID(value),
	}
	var res acp.SetSessionConfigOptionResponse
	if err := c.call(ctx, acp.AgentMethodsSessionSetConfigOption, req, &res); err != nil {
		if e, ok := errors.AsType[*acprpc.Error](err); ok {
			switch e.Code {
			case acp.ErrorCodeMethodNotFound:
				return nil, errors.ErrUnsupported
			case acp.ErrorCodeResourceNotFound:
				c.clearApplied(sessionID)
				return nil, fmt.Errorf("%s: %w", sessionID, errs.ErrNotFound)
			case acprpc.AgentBusy:
				return nil, fmt.Errorf("%s: %w", sessionID, errs.ErrUnavailable)
			case acp.ErrorCodeInvalidParams:
				return nil, fmt.Errorf("%w: %s", errs.ErrInvalid, e.Message)
			}
		}
		return nil, err
	}
	c.updateApplied(sessionID, configID, value)
	return res.ConfigOptions, nil
}

func (h *Hub) SyncConfig(ctx context.Context, machineID, sessionID, model, effort string, syncModel, syncEffort bool) error {
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	cur := c.getApplied(sessionID)
	needModel := (cur.hasModel && cur.model != model) || (!cur.hasModel && syncModel)
	needEffort := (cur.hasEffort && cur.effort != effort) || (!cur.hasEffort && syncEffort)
	if needModel {
		if _, err := h.SetConfigOption(ctx, machineID, sessionID, string(protocol.ConfigModel), model); err != nil {
			return err
		}
	}
	if needEffort {
		if _, err := h.SetConfigOption(ctx, machineID, sessionID, string(protocol.ConfigEffort), effort); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) Online(machineID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.conns[machineID]
	return ok
}

func (h *Hub) Disconnect(machineID string) {
	h.mu.RLock()
	c := h.conns[machineID]
	h.mu.RUnlock()
	if c != nil {
		c.close(websocket.StatusPolicyViolation, "machine revoked")
	}
}

func (c *conn) close(code websocket.StatusCode, reason string) {
	c.closeMu.Lock()
	_ = c.ws.Close(code, reason)
	c.closeMu.Unlock()
}
