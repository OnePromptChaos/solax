package conn

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var (
	heartbeatEvery = 15 * time.Second
	readTimeout    = 60 * time.Second
)

const (
	writeTimeout = 15 * time.Second
	maxQueue     = 20000
	maxBackoff   = 30 * time.Second
)

type Conn struct {
	server string
	token  string
	hello  func(ctx context.Context) protocol.MachineInfo
	log    *slog.Logger

	connected atomic.Bool

	mu    sync.Mutex
	queue [][]byte
	wake  chan struct{}
}

func New(server, token string, hello func(ctx context.Context) protocol.MachineInfo, log *slog.Logger) *Conn {
	if log == nil {
		log = slog.Default()
	}
	return &Conn{server: server, token: token, hello: hello, log: log, wake: make(chan struct{}, 1)}
}

func (c *Conn) Run(ctx context.Context, sup *supervisor.Supervisor) error {
	backoff := time.Second
	for {
		start := time.Now()
		err := c.session(ctx, sup)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		c.log.Warn("server connection lost", "err", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func URL(server string) string {
	u := strings.TrimRight(server, "/")
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + protocol.DaemonPath
}

func (c *Conn) session(ctx context.Context, sup *supervisor.Supervisor) error {
	ws, resp, err := websocket.DefaultDialer.DialContext(ctx, URL(c.server), http.Header{"Authorization": {"Bearer " + c.token}})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("machine is not approved yet (solax machine approve <code>): %w", err)
		}
		return err
	}
	ws.SetReadLimit(16 << 20)
	_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readTimeout)) })
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(time.Second))
		ws.Close()
	}()

	var wmu sync.Mutex
	write := func(data []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(writeTimeout))
		return ws.WriteMessage(websocket.TextMessage, data)
	}
	if err := c.initialize(ctx, ws, write); err != nil {
		return err
	}
	c.connected.Store(true)
	defer c.connected.Store(false)
	c.log.Info("connected to server", "server", c.server)
	errc := make(chan error, 3)
	go func() { errc <- c.writeLoop(ctx, write) }()
	go func() { errc <- heartbeatLoop(ctx, ws) }()
	go func() { errc <- c.readLoop(ctx, ws, write, sup) }()
	err = <-errc
	cancel()
	<-errc
	<-errc
	return err
}

func (c *Conn) initialize(ctx context.Context, ws *websocket.Conn, write func([]byte) error) error {
	_, data, err := ws.ReadMessage()
	if err != nil {
		return err
	}
	msg, rpcErr := acprpc.Decode(data)
	var req acp.InitializeRequest
	if rpcErr == nil {
		switch {
		case msg.Method != acp.AgentMethodsInitialize || msg.ID == nil:
			rpcErr = &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Expected initialize"}
		case json.Unmarshal(msg.Params, &req) != nil || req.ProtocolVersion == 0 || req.Info.Name == "":
			rpcErr = &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Invalid initialize parameters"}
		case req.ProtocolVersion != acp.CurrentProtocolVersion:
			detail, _ := acp.NewErrorData(acp.UnsupportedProtocolVersionErrorData{Requested: req.ProtocolVersion, Supported: []acp.ProtocolVersion{acp.CurrentProtocolVersion}})
			rpcErr = &acprpc.Error{Code: acp.ErrorCodeValue32022, Message: "Unsupported protocol version", Data: detail}
		}
	}
	if rpcErr != nil {
		if msg.ID != nil || msg.Method == "" {
			b, _ := acprpc.Reply(msg.ID, nil, rpcErr)
			_ = write(b)
		}
		return rpcErr
	}
	hello := c.hello(ctx)
	if hello.DaemonVersion == "" {
		hello.DaemonVersion = "dev"
	}
	result := acp.InitializeResponse{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "solax-daemon", Version: hello.DaemonVersion},
		Capabilities: &acp.AgentCapabilities{Session: &acp.SessionCapabilities{
			Prompt:       &acp.PromptCapabilities{Image: &acp.PromptImageCapabilities{}},
			Status:       &acp.SessionStatusCapabilities{},
			SystemPrompt: &acp.SessionSystemPromptCapabilities{},
			Options:      &acp.SessionOptionsCapabilities{},
		}},
	}
	if err := result.Meta.Set(acprpc.MachineKey, hello); err != nil {
		return err
	}
	b, err := acprpc.Reply(msg.ID, result, nil)
	if err != nil {
		return err
	}
	_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
	return write(b)
}

func (c *Conn) readLoop(ctx context.Context, ws *websocket.Conn, write func([]byte) error, sup *supervisor.Supervisor) error {
	notify := func(n acp.UpdateSessionNotification) error {
		data, err := acprpc.Notify(acp.ClientMethodsSessionUpdate, n)
		if err != nil {
			return err
		}
		return write(data)
	}
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
		msg, rpcErr := acprpc.Decode(data)
		if rpcErr != nil {
			if msg.Method != "" && msg.ID == nil {
				continue
			}
			b, _ := acprpc.Reply(msg.ID, nil, rpcErr)
			if err := write(b); err != nil {
				return err
			}
			continue
		}
		if msg.Method == "" {
			continue
		}
		go func() {
			result, failure := sup.Handle(ctx, msg, notify)
			if msg.ID == nil {
				if failure != nil {
					c.log.Warn("daemon notification failed", "method", msg.Method, "err", failure)
				}
				return
			}
			b, err := acprpc.Reply(msg.ID, result, failure)
			if err != nil {
				b, _ = acprpc.Reply(msg.ID, nil, &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: "Cannot encode response"})
			}
			if err := write(b); err != nil {
				_ = ws.Close()
			}
		}()
	}
}

func (c *Conn) writeLoop(ctx context.Context, write func([]byte) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		var next []byte
		if len(c.queue) > 0 {
			next = c.queue[0]
		}
		c.mu.Unlock()
		if next == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-c.wake:
				continue
			}
		}
		if err := write(next); err != nil {
			return err
		}
		c.mu.Lock()
		c.queue[0] = nil
		c.queue = c.queue[1:]
		c.mu.Unlock()
	}
}

func heartbeatLoop(ctx context.Context, ws *websocket.Conn) error {
	t := time.NewTicker(heartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				return err
			}
		}
	}
}

var ErrQueueFull = errors.New("conn: send queue full")

func (c *Conn) Send(ctx context.Context, event protocol.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.connected.Load() && protocol.ChannelOf(event.Update) == protocol.ChannelLive {
		return nil
	}
	return c.enqueue(acp.ClientMethodsSessionUpdate, event)
}

func (c *Conn) Refresh(ctx context.Context) error {
	return c.enqueue(acprpc.RuntimesChanged, protocol.MachineInfo{Runtimes: c.hello(ctx).Runtimes})
}

func (c *Conn) enqueue(method string, params any) error {
	b, err := acprpc.Notify(method, params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if len(c.queue) >= maxQueue {
		c.mu.Unlock()
		return ErrQueueFull
	}
	c.queue = append(c.queue, b)
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func (c *Conn) Connected() bool { return c.connected.Load() }
