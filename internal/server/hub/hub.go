package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	helloTimeout = 30 * time.Second
	writeTimeout = 15 * time.Second
	readTimeout  = 60 * time.Second
	maxRecord    = 16 << 20
)

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

type Hub struct {
	log *slog.Logger

	mu     sync.RWMutex
	conns  map[model.ID]*conn
	live   map[*conn]struct{}
	closed bool

	handlers sync.WaitGroup
}

type conn struct {
	machineID model.ID
	ws        *websocket.Conn
	done      chan struct{}

	wmu sync.Mutex

	next    atomic.Int64
	pmu     sync.Mutex
	pending map[string]chan protocol.Ack
}

func New(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{log: log, conns: map[model.ID]*conn{}, live: map[*conn]struct{}{}}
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
	c := &conn{machineID: claims.Subject, ws: ws, done: make(chan struct{}), pending: map[string]chan protocol.Ack{}}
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
	var env protocol.Envelope
	_ = c.ws.SetReadDeadline(time.Now().Add(helloTimeout))
	if err := c.ws.ReadJSON(&env); err != nil {
		return err
	}
	if env.Type != protocol.TypeHello {
		return fmt.Errorf("first record is %q, want hello", env.Type)
	}
	var hello protocol.Hello
	if err := json.Unmarshal(env.Payload, &hello); err != nil {
		return err
	}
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

func (h *Hub) readLoop(ctx context.Context, c *conn) error {
	for {
		var env protocol.Envelope
		_ = c.ws.SetReadDeadline(time.Now().Add(readTimeout))
		if err := c.ws.ReadJSON(&env); err != nil {
			c.failPending()
			return err
		}
		if env.Type == protocol.TypeAck {
			c.resolve(env)
			continue
		}
		err := h.report(ctx, c, env)
		if err != nil {
			h.log.Warn("daemon record failed", "machine", c.machineID, "type", env.Type, "err", err)
		}
		if env.ID != "" {
			ack := protocol.Ack{OK: err == nil}
			if err != nil {
				ack.Error = err.Error()
			}
			_ = c.write(ctx, protocol.Envelope{ID: env.ID, Type: protocol.TypeAck, Payload: mustJSON(ack)})
		}
	}
}

func (h *Hub) report(ctx context.Context, c *conn, env protocol.Envelope) error {
	switch env.Type {
	case protocol.TypeHello:
		var v protocol.Hello
		if err := json.Unmarshal(env.Payload, &v); err != nil {
			return err
		}
		return service.MachineConnected(ctx, c.machineID, v)
	case protocol.TypeHeartbeat:
		var v protocol.Heartbeat
		if err := json.Unmarshal(env.Payload, &v); err != nil {
			return err
		}
		return service.Heartbeat(ctx, c.machineID, v)
	case protocol.TypeSessionEvent:
		var v protocol.SessionEvent
		if err := json.Unmarshal(env.Payload, &v); err != nil {
			return err
		}
		return service.SessionEvent(ctx, c.machineID, v)
	case protocol.TypeSessionState:
		var v protocol.SessionStateReport
		if err := json.Unmarshal(env.Payload, &v); err != nil {
			return err
		}
		return service.SessionStateChanged(ctx, c.machineID, v)
	}
	return fmt.Errorf("%w: unknown record %q", errs.ErrInvalid, env.Type)
}

func (h *Hub) Send(ctx context.Context, machineID model.ID, env protocol.Envelope) (protocol.Ack, error) {
	h.mu.RLock()
	c := h.conns[machineID]
	h.mu.RUnlock()
	if c == nil {
		return protocol.Ack{}, fmt.Errorf("machine %s: %w", machineID, errs.ErrUnavailable)
	}
	env.ID = "s" + strconv.FormatInt(c.next.Add(1), 10)
	ch := make(chan protocol.Ack, 1)
	c.pmu.Lock()
	c.pending[env.ID] = ch
	c.pmu.Unlock()
	defer func() {
		c.pmu.Lock()
		delete(c.pending, env.ID)
		c.pmu.Unlock()
	}()
	if err := c.write(ctx, env); err != nil {
		return protocol.Ack{}, fmt.Errorf("machine %s: %w: %v", machineID, errs.ErrUnavailable, err)
	}
	select {
	case ack, ok := <-ch:
		if !ok {
			return protocol.Ack{}, fmt.Errorf("machine %s: %w: connection closed", machineID, errs.ErrUnavailable)
		}
		return ack, nil
	case <-ctx.Done():
		return protocol.Ack{}, ctx.Err()
	}
}

func (h *Hub) Online(machineID model.ID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.conns[machineID]
	return ok
}

func (h *Hub) Disconnect(machineID model.ID) {
	h.mu.RLock()
	c := h.conns[machineID]
	h.mu.RUnlock()
	if c != nil {
		c.close(websocket.ClosePolicyViolation, "machine revoked")
	}
}

func (c *conn) write(_ context.Context, env protocol.Envelope) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return c.ws.WriteJSON(env)
}

func (c *conn) close(code int, reason string) {
	c.wmu.Lock()
	_ = c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
	c.wmu.Unlock()
	_ = c.ws.Close()
}

func (c *conn) resolve(env protocol.Envelope) {
	var ack protocol.Ack
	if err := json.Unmarshal(env.Payload, &ack); err != nil {
		ack = protocol.Ack{Error: "bad ack: " + err.Error()}
	}
	c.pmu.Lock()
	ch, ok := c.pending[env.ID]
	delete(c.pending, env.ID)
	c.pmu.Unlock()
	if ok {
		ch <- ack
	}
}

func (c *conn) failPending() {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return b
}
