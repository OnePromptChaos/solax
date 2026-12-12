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

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	initializeTimeout = 30 * time.Second
	writeTimeout      = 15 * time.Second
	readTimeout       = 60 * time.Second
	maxRecord         = 16 << 20
)

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

type Hub struct {
	log *slog.Logger

	mu     sync.RWMutex
	conns  map[string]*conn
	live   map[*conn]struct{}
	closed bool

	handlers sync.WaitGroup
}

type conn struct {
	machineID string
	ws        *websocket.Conn
	done      chan struct{}

	machine protocol.MachineInfo
	early   []acprpc.Message
	wmu     sync.Mutex

	next    atomic.Int64
	pmu     sync.Mutex
	pending map[string]chan acprpc.Message
}

func New(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{log: log, conns: map[string]*conn{}, live: map[*conn]struct{}{}}
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	claims, err := auth.Verify(r.Context(), token)
	switch {
	case err == nil && claims.Kind == auth.KindMachine:
	case errors.Is(err, errs.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(maxRecord)
	c := &conn{machineID: claims.Subject, ws: ws, done: make(chan struct{}), pending: map[string]chan acprpc.Message{}}
	if !h.track(c) {
		c.close(websocket.CloseGoingAway, "server shutdown")
		return
	}
	defer h.untrack(c)
	defer close(c.done)
	ctx := r.Context()
	if err := h.handshake(ctx, c); err != nil {
		h.log.Warn("daemon handshake failed", "machine", c.machineID, "err", err)
		c.close(websocket.ClosePolicyViolation, "handshake failed")
		return
	}
	h.log.Info("daemon connected", "machine", c.machineID)
	err = h.readLoop(ctx, c)
	h.log.Info("daemon disconnected", "machine", c.machineID, "err", err)
	if h.drop(c) {
		_ = service.MachineDisconnected(context.WithoutCancel(ctx), c.machineID)
	}
	ws.Close()
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	live := slices.Collect(maps.Keys(h.live))
	h.mu.Unlock()
	for _, c := range live {
		c.close(websocket.CloseGoingAway, "server shutdown")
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
	_ = c.ws.SetReadDeadline(time.Now().Add(initializeTimeout))
	req := acp.InitializeRequest{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "solax-server", Version: "dev"},
		Capabilities:    &acp.ClientCapabilities{Session: &acp.ClientSessionCapabilities{Commands: &acp.CommandsCapabilities{}}},
	}
	var init acp.InitializeResponse
	if err := c.bootstrap(acp.AgentMethodsInitialize, req, &init); err != nil {
		return err
	}
	if init.ProtocolVersion != acp.CurrentProtocolVersion || init.Capabilities == nil || init.Capabilities.Session == nil || init.Capabilities.Session.Status == nil {
		return errors.New("daemon does not support ACP v2 session status")
	}
	hello, ok, err := init.Meta.Get[protocol.MachineInfo](acprpc.MachineKey)
	if err != nil || !ok || hello.MachineID != "" && hello.MachineID != c.machineID {
		return errors.New("invalid daemon identity")
	}
	hello.DaemonVersion = init.Info.Version
	var list acp.ListSessionsResponse
	if err := c.bootstrap(acp.AgentMethodsSessionList, acp.ListSessionsRequest{}, &list); err != nil {
		return err
	}
	hello.Sessions = make(map[string]protocol.SessionState, len(list.Sessions))
	for _, session := range list.Sessions {
		var res acp.SessionStatusResponse
		if err := c.bootstrap(acp.AgentMethodsSessionStatus, acp.SessionStatusRequest{SessionID: session.SessionID}, &res); err != nil {
			if e, ok := errors.AsType[*acprpc.Error](err); ok && e.Code == acp.ErrorCodeResourceNotFound {
				continue
			}
			return err
		}
		if res.Status != acp.SessionStatusOpen {
			continue
		}
		req := acp.ResumeSessionRequest{SessionID: session.SessionID, Cwd: session.Cwd}
		if err := c.bootstrap(acp.AgentMethodsSessionResume, req, &acp.ResumeSessionResponse{}); err != nil {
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
		old.close(websocket.CloseGoingAway, "replaced by a new connection")
	}
	if err := service.MachineConnected(ctx, c.machineID, hello); err != nil {
		h.drop(c)
		return err
	}
	ping := c.ws.PingHandler()
	c.ws.SetPingHandler(func(data string) error {
		if err := ping(data); err != nil {
			return err
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(readTimeout))
		return service.Heartbeat(ctx, c.machineID)
	})
	return nil
}

func (c *conn) bootstrap(method string, params, result any) error {
	req, err := acprpc.Request(c.next.Add(1), method, params)
	if err != nil {
		return err
	}
	if err := c.write(req); err != nil {
		return err
	}
	for {
		m, err := c.read()
		if err != nil {
			return err
		}
		if m.Method == "" {
			return m.ReadResult(req.ID, result)
		}
		if method == acp.AgentMethodsInitialize || m.ID != nil || len(c.early) >= 20000 {
			return errors.New("unexpected message during initialization")
		}
		c.early = append(c.early, m)
	}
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

func (c *conn) read() (acprpc.Message, error) {
	_, data, err := c.ws.ReadMessage()
	if err != nil {
		return acprpc.Message{}, err
	}
	msg, failure := acprpc.Decode(data)
	if failure != nil {
		return acprpc.Message{}, failure
	}
	return msg, nil
}

func (h *Hub) readLoop(ctx context.Context, c *conn) error {
	for _, msg := range c.early {
		h.report(ctx, c, msg)
	}
	c.early = nil
	for {
		_ = c.ws.SetReadDeadline(time.Now().Add(readTimeout))
		msg, err := c.read()
		if err != nil {
			return err
		}
		switch {
		case msg.Method == "":
			c.pmu.Lock()
			ch := c.pending[string(msg.ID)]
			delete(c.pending, string(msg.ID))
			c.pmu.Unlock()
			if ch != nil {
				ch <- msg
			}
		case msg.ID != nil:
			if err := c.write(acprpc.Message{ID: msg.ID, Err: &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown client method"}}); err != nil {
				return err
			}
		default:
			h.report(ctx, c, msg)
		}
	}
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
				err = service.SessionEvent(ctx, c.machineID, ev)
			}
		}
	case acprpc.RuntimesChanged:
		var hello protocol.MachineInfo
		if err = json.Unmarshal(msg.Params, &hello); err == nil {
			err = service.RuntimesChanged(ctx, c.machineID, hello.Runtimes)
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
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := acprpc.Request(c.next.Add(1), method, params)
	if err != nil {
		return err
	}
	id := string(req.ID)
	ch := make(chan acprpc.Message, 1)
	c.pmu.Lock()
	c.pending[id] = ch
	c.pmu.Unlock()
	defer func() {
		c.pmu.Lock()
		delete(c.pending, id)
		c.pmu.Unlock()
	}()
	if err := c.write(req); err != nil {
		return fmt.Errorf("machine %s: %w: %v", c.machineID, errs.ErrUnavailable, err)
	}
	select {
	case reply := <-ch:
		return reply.ReadResult(req.ID, result)
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return fmt.Errorf("machine %s disconnected: %w", c.machineID, errs.ErrUnavailable)
	}
}

func (h *Hub) Start(ctx context.Context, machineID string, start protocol.SessionStart) error {
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	method, params, err := acprpc.StartRequest(c.machine, start)
	if err != nil {
		return err
	}
	if method == acp.AgentMethodsSessionResume {
		return c.call(ctx, method, params, &acp.ResumeSessionResponse{})
	}
	var result acp.NewSessionResponse
	if err := c.call(ctx, method, params, &result); err != nil {
		return err
	}
	if string(result.SessionID) != start.SessionID {
		return errors.New("session/new returned another session")
	}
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
	params, err := json.Marshal(acp.CancelSessionNotification{SessionID: acp.SessionID(sessionID)})
	if err != nil {
		return err
	}
	return c.write(acprpc.Message{Method: acp.AgentMethodsSessionCancel, Params: params})
}

func (h *Hub) CloseSession(ctx context.Context, machineID, sessionID string) error {
	c, err := h.connection(machineID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.call(ctx, acp.AgentMethodsSessionClose, acp.CloseSessionRequest{SessionID: acp.SessionID(sessionID)}, &acp.CloseSessionResponse{})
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
		c.close(websocket.ClosePolicyViolation, "machine revoked")
	}
}

func (c *conn) write(msg acprpc.Message) error {
	data, err := msg.Marshal()
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return c.ws.WriteMessage(websocket.TextMessage, data)
}

func (c *conn) close(code int, reason string) {
	c.wmu.Lock()
	_ = c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
	c.wmu.Unlock()
	_ = c.ws.Close()
}
