package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	desktopUpdateQueue = 4096
	desktopPingEvery   = 20 * time.Second
	desktopPingTimeout = 10 * time.Second
)

var acceptOptions = &websocket.AcceptOptions{
	InsecureSkipVerify: true,
	CompressionMode:    websocket.CompressionContextTakeover,
}

type Server struct {
	svc   *service.Service
	store *model.Store

	mu    sync.RWMutex
	conns map[*connection]struct{}
	wg    sync.WaitGroup
}

func New(svc *service.Service, store *model.Store) *Server {
	return &Server{svc: svc, store: store, conns: make(map[*connection]struct{})}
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
	event service.Event
}

func (s *Server) Publish(_ context.Context, owner string, ev service.Event) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.conns) == 0 {
		return
	}
	ch := change{Push: protocol.Push{Event: ev.Name}, event: ev}
	var payload any
	switch {
	case ev.Task != nil:
		payload = *ev.Task
	case ev.Workflow != nil:
		payload = *ev.Workflow
	case ev.SessionInputs != nil:
		payload = *ev.SessionInputs
	}
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		ch.Payload = b
	}
	isLiveChunk := ev.Runtime != nil && protocol.ChannelOf(ev.Runtime.Event.Update) == protocol.ChannelLive
	for c := range s.conns {
		if c.actor.OwnerID != owner {
			continue
		}
		select {
		case c.updates <- ch:
		default:
			if !isLiveChunk {
				c.stop()
			}
		}
	}
}

func (s *Server) Serve(w http.ResponseWriter, r *http.Request, actor model.Actor) {
	var parent string
	if actor.Kind.CanDelegate() {
		var err error
		parent, err = s.svc.DelegationParent(r.Context(), actor)
		if err != nil {
			http.Error(w, "Invalid parent session", http.StatusForbidden)
			return
		}
	}
	ws, err := websocket.Accept(w, r, acceptOptions)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	c := &connection{
		svc: s.svc, store: s.store,
		ctx: ctx, stop: stop, actor: actor, parent: parent, peer: acprpc.NewWebSocket(ws),
		updates: make(chan change, desktopUpdateQueue), roots: make(map[string]*tree), runtimes: make(map[string]route),
	}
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

	c.work.Go(func() {
		t := time.NewTicker(desktopPingEvery)
		defer t.Stop()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pingCtx, cancel := context.WithTimeout(ctx, desktopPingTimeout)
				err := ws.Ping(pingCtx)
				cancel()
				if err != nil {
					return
				}
			}
		}
	})
	c.work.Go(func() {
		defer stop()
		batch := make([]change, 0, 64)
		for {
			select {
			case <-ctx.Done():
				return
			case ch := <-c.updates:
				batch = append(batch[:0], ch)
			drain:
				for len(batch) < 256 {
					select {
					case next := <-c.updates:
						batch = append(batch, next)
					default:
						break drain
					}
				}
				if c.actor.Kind == model.AuthorDelegate {
					if _, err := c.svc.DelegationParent(ctx, c.actor); err != nil {
						return
					}
				}
				if err := c.publishBatch(batch); err != nil {
					return
				}
			}
		}
	})
	_ = c.peer.Serve(ctx, c.handle, c.notify)
	stop()
	c.work.Wait()
}

func (c *connection) publishBatch(batch []change) error {
	for i := 0; i < len(batch); i++ {
		ch := batch[i]
		if note := ch.event.Runtime; note != nil && protocol.ChannelOf(note.Event.Update) != protocol.ChannelLive {
			for i+1 < len(batch) {
				next := batch[i+1].event.Runtime
				if next == nil || protocol.ChannelOf(next.Event.Update) == protocol.ChannelLive || next.SessionID != note.SessionID {
					break
				}
				i++
				ch = batch[i]
			}
		}
		if err := c.publish(ch); err != nil {
			return err
		}
	}
	return nil
}
