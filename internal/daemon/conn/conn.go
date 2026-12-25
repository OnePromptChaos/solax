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

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/buildinfo"
	"github.com/austiecodes/solax/internal/daemonrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Handler func(ctx context.Context, msg acprpc.Message, notify func(acp.UpdateSessionNotification) error) (any, *acprpc.Error)

var (
	heartbeatEvery = 15 * time.Second
	readTimeout    = 60 * time.Second
)

const (
	writeTimeout = 15 * time.Second
	maxQueue     = 20000
	maxBackoff   = 30 * time.Second
)

type queuedItem struct {
	method string
	event  *protocol.Event
	raw    []byte
}

type Conn struct {
	server string
	token  string
	hello  func(ctx context.Context) protocol.MachineInfo
	log    *slog.Logger

	connected atomic.Bool

	mu      sync.Mutex
	queue   []queuedItem
	sending bool
	wake    chan struct{}
}

func New(server, token string, hello func(ctx context.Context) protocol.MachineInfo, log *slog.Logger) *Conn {
	if log == nil {
		log = slog.Default()
	}
	return &Conn{server: server, token: token, hello: hello, log: log, wake: make(chan struct{}, 1)}
}

func (c *Conn) Run(ctx context.Context, dispatch Handler) error {
	backoff := time.Second
	for {
		start := time.Now()
		err := c.session(ctx, dispatch)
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

func (c *Conn) session(ctx context.Context, dispatch Handler) error {
	dialCtx, dialCancel := context.WithTimeout(ctx, 30*time.Second)
	ws, resp, err := websocket.Dial(dialCtx, URL(c.server), &websocket.DialOptions{
		HTTPHeader:      http.Header{"Authorization": {"Bearer " + c.token}},
		CompressionMode: websocket.CompressionContextTakeover,
	})
	dialCancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("machine is not approved yet (solax machine approve <code>): %w", err)
		}
		return err
	}
	defer ws.CloseNow()

	sessCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	var initialized atomic.Bool
	peer := acprpc.NewWebSocket(ws)
	notify := func(n acp.UpdateSessionNotification) error {
		return peer.NotifyAsync(acp.ClientMethodsSessionUpdate, n)
	}

	var initMu sync.Mutex
	ready := make(chan struct{})
	defer c.connected.Store(false)

	initTimer := time.AfterFunc(readTimeout, cancel)
	defer initTimer.Stop()

	handle := func(reqCtx context.Context, msg acprpc.Message) (any, *acprpc.Error) {
		if msg.Method == acp.AgentMethodsInitialize {
			initMu.Lock()
			defer initMu.Unlock()
			if initialized.Load() {
				return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Already initialized"}
			}
			result, rpcErr := c.initializeResult(reqCtx, msg)
			if rpcErr != nil {
				return nil, rpcErr
			}
			initialized.Store(true)
			return acprpc.AfterReply{Result: result, After: func() {
				initTimer.Stop()
				c.connected.Store(true)
				c.log.Info("connected to server", "server", c.server)
				close(ready)
			}}, nil
		}
		if !initialized.Load() {
			return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Expected initialize"}
		}
		if dispatch == nil {
			return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		}
		return dispatch(reqCtx, msg, notify)
	}

	onNotify := func(msg acprpc.Message) error {
		if !initialized.Load() || dispatch == nil {
			return nil
		}
		if msg.Method != acp.AgentMethodsSessionCancel {
			return nil
		}
		if _, failure := dispatch(sessCtx, msg, notify); failure != nil {
			c.log.Warn("daemon notification failed", "method", msg.Method, "err", failure)
		}
		return nil
	}

	errc := make(chan error, 3)
	go func() { errc <- peer.Serve(sessCtx, handle, onNotify) }()
	go func() {
		select {
		case <-ready:
		case <-sessCtx.Done():
			errc <- sessCtx.Err()
			return
		}
		errc <- c.writeLoop(sessCtx, peer)
	}()
	go func() {
		select {
		case <-ready:
		case <-sessCtx.Done():
			errc <- sessCtx.Err()
			return
		}
		errc <- heartbeatLoop(sessCtx, ws)
	}()
	select {
	case err = <-errc:
	case <-ctx.Done():
		_ = ws.Close(websocket.StatusGoingAway, "")
		cancel()
		err = <-errc
	}
	cancel()
	<-errc
	<-errc
	return err
}

func (c *Conn) initializeResult(ctx context.Context, msg acprpc.Message) (acp.InitializeResponse, *acprpc.Error) {
	var req acp.InitializeRequest
	if json.Unmarshal(msg.Params, &req) != nil || req.ProtocolVersion == 0 || req.Info.Name == "" {
		return acp.InitializeResponse{}, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Invalid initialize parameters"}
	}
	if req.ProtocolVersion != acp.CurrentProtocolVersion {
		detail, _ := acp.NewErrorData(acp.UnsupportedProtocolVersionErrorData{Requested: req.ProtocolVersion, Supported: []acp.ProtocolVersion{acp.CurrentProtocolVersion}})
		return acp.InitializeResponse{}, &acprpc.Error{Code: acp.ErrorCodeValue32022, Message: "Unsupported protocol version", Data: detail}
	}
	hello := c.hello(ctx)
	if hello.DaemonVersion == "" {
		hello.DaemonVersion = buildinfo.Effective()
	}
	result := acp.InitializeResponse{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "solax-daemon", Version: hello.DaemonVersion},
		Capabilities: &acp.AgentCapabilities{Session: &acp.SessionCapabilities{
			Prompt:       &acp.PromptCapabilities{Image: &acp.PromptImageCapabilities{}},
			Status:       &acp.SessionStatusCapabilities{},
			SystemPrompt: &acp.SessionSystemPromptCapabilities{},
		}},
	}
	if err := result.Meta.Set(daemonrpc.MachineKey, hello); err != nil {
		return acp.InitializeResponse{}, &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: err.Error()}
	}
	return result, nil
}

func (c *Conn) writeLoop(ctx context.Context, peer *acprpc.Peer) error {
	defer func() {
		c.mu.Lock()
		c.sending = false
		c.mu.Unlock()
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		var item queuedItem
		var has bool
		if len(c.queue) > 0 {
			item = c.queue[0]
			c.sending = true
			has = true
		}
		c.mu.Unlock()
		if !has {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-c.wake:
				continue
			}
		}
		raw := item.raw
		if raw == nil && item.event != nil {
			var err error
			raw, err = acprpc.Notify(item.method, *item.event)
			if err != nil {
				return err
			}
		}
		if err := peer.SendRaw(raw); err != nil {
			return err
		}
		c.mu.Lock()
		c.sending = false
		c.queue[0] = queuedItem{}
		c.queue = c.queue[1:]
		if len(c.queue) == 0 {
			c.queue = nil
		}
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
			pingTimeout := min(readTimeout, writeTimeout)
			pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
			err := ws.Ping(pingCtx)
			cancel()
			if err != nil {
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
	c.mu.Lock()
	if n := len(c.queue); (n > 1 || (n == 1 && !c.sending)) && protocol.ChannelOf(event.Update) == protocol.ChannelLive {
		if merged, ok := mergeLiveEvent(c.queue[n-1].event, event); ok {
			c.queue[n-1].event = &merged
			c.mu.Unlock()
			return nil
		}
	}
	if len(c.queue) >= maxQueue {
		c.mu.Unlock()
		if protocol.ChannelOf(event.Update) == protocol.ChannelLive {
			return nil
		}
		return ErrQueueFull
	}
	ev := event
	c.queue = append(c.queue, queuedItem{method: acp.ClientMethodsSessionUpdate, event: &ev})
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func mergeLiveEvent(prev *protocol.Event, next protocol.Event) (protocol.Event, bool) {
	if prev == nil || prev.SessionID != next.SessionID || prev.TurnID != next.TurnID {
		return protocol.Event{}, false
	}
	merged := *prev
	switch a := prev.Update.(type) {
	case acp.SessionUpdateAgentMessageChunk:
		b, ok := next.Update.(acp.SessionUpdateAgentMessageChunk)
		if !ok || a.MessageID != b.MessageID {
			return protocol.Event{}, false
		}
		text, ok := mergeChunkText(a.Content, b.Content)
		if !ok {
			return protocol.Event{}, false
		}
		a.Content = text
		merged.Update = a
	case acp.SessionUpdateAgentThoughtChunk:
		b, ok := next.Update.(acp.SessionUpdateAgentThoughtChunk)
		if !ok || a.MessageID != b.MessageID {
			return protocol.Event{}, false
		}
		text, ok := mergeChunkText(a.Content, b.Content)
		if !ok {
			return protocol.Event{}, false
		}
		a.Content = text
		merged.Update = a
	default:
		return protocol.Event{}, false
	}
	merged.Seq = next.Seq
	merged.At = next.At
	return merged, true
}

func mergeChunkText(a, b acp.ContentBlock) (acp.ContentBlockText, bool) {
	ta, okA := a.(acp.ContentBlockText)
	tb, okB := b.(acp.ContentBlockText)
	if !okA || !okB {
		return acp.ContentBlockText{}, false
	}
	return acp.ContentBlockText{Text: ta.Text + tb.Text}, true
}

func (c *Conn) Refresh(ctx context.Context) error {
	return c.RefreshRuntimes(c.hello(ctx).Runtimes)
}

func (c *Conn) RefreshRuntimes(runtimes []protocol.RuntimeProbe) error {
	return c.enqueueRaw(daemonrpc.RuntimesChanged, protocol.MachineInfo{Runtimes: runtimes})
}

func (c *Conn) enqueueRaw(method string, params any) error {
	b, err := acprpc.Notify(method, params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if len(c.queue) >= maxQueue {
		c.mu.Unlock()
		return ErrQueueFull
	}
	c.queue = append(c.queue, queuedItem{raw: b})
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func (c *Conn) Connected() bool { return c.connected.Load() }
