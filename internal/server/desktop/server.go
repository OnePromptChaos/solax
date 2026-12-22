package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Server struct {
	mu    sync.RWMutex
	conns map[*connection]struct{}
	wg    sync.WaitGroup
}

func New() *Server {
	return &Server{conns: make(map[*connection]struct{})}
}

func (s *Server) Close() {
	s.mu.Lock()
	for c := range s.conns {
		c.stop()
	}
	s.conns = nil
	s.mu.Unlock()
	s.wg.Wait()
}

type change struct {
	protocol.Push
	value any
}

func (s *Server) Publish(_ context.Context, owner, event string, value any) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.conns) == 0 {
		return
	}
	ch := change{Push: protocol.Push{Event: event}, value: value}
	if value != nil && event != service.RuntimeUpdate && event != service.SessionConfigUpdate {
		b, err := json.Marshal(value)
		if err != nil {
			return
		}
		ch.Payload = b
	}
	for c := range s.conns {
		if c.actor.OwnerID != owner {
			continue
		}
		select {
		case c.updates <- ch:
		default:
			c.stop()
		}
	}
}

func (s *Server) Serve(w http.ResponseWriter, r *http.Request, actor model.Actor) {
	var parent string
	if actor.Kind.CanDelegate() {
		var err error
		parent, err = service.DelegationParent(r.Context(), model.Read, actor)
		if err != nil {
			http.Error(w, "Invalid parent session", http.StatusForbidden)
			return
		}
	}
	var upgrader websocket.Upgrader
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	c := &connection{ctx: ctx, stop: stop, actor: actor, parent: parent, peer: acprpc.NewWebSocket(ws),
		updates: make(chan change, 1024), roots: make(map[string]*tree), runtimes: make(map[string]route)}
	s.mu.Lock()
	if s.conns == nil {
		s.mu.Unlock()
		return
	}
	s.conns[c] = struct{}{}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()

	const timeout = 75 * time.Second
	_ = ws.SetReadDeadline(time.Now().Add(timeout))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(timeout)) })
	c.work.Go(func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
					return
				}
			}
		}
	})
	c.work.Go(func() {
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case ch := <-c.updates:
				if c.actor.Kind == model.AuthorDelegate {
					if _, err := service.DelegationParent(ctx, model.Read, c.actor); err != nil {
						return
					}
				}
				if err := c.publish(ch); err != nil {
					return
				}
			}
		}
	})
	_ = c.peer.Serve(ctx, c.handle, c.notify)
	stop()
	c.work.Wait()
}
