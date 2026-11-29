package stream

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	queueSize = 1024
	pingEvery = 30 * time.Second
	pongWait  = 75 * time.Second
)

type Stream struct {
	mu   sync.RWMutex
	subs map[model.ID]map[*sub]struct{}
}

type sub struct {
	ch   chan []byte
	lag  chan struct{}
	once sync.Once
}

func newSub() *sub { return &sub{ch: make(chan []byte, queueSize), lag: make(chan struct{})} }

func (sb *sub) lost() { sb.once.Do(func() { close(sb.lag) }) }

func New() *Stream { return &Stream{subs: map[model.ID]map[*sub]struct{}{}} }

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

func (s *Stream) Serve(w http.ResponseWriter, r *http.Request, owner model.ID) {
	sb := newSub()
	s.add(owner, sb)
	defer s.remove(owner, sb)
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()

	gone := make(chan struct{})
	ws.SetReadLimit(4 << 10)
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(pongWait)) })
	go func() {
		defer close(gone)
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()

	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-gone:
			return
		case <-r.Context().Done():
			return
		case <-sb.lag:
			_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "client too slow"), time.Now().Add(time.Second))
			return
		case b := <-sb.ch:
			_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := ws.WriteMessage(websocket.TextMessage, b); err != nil {
				return
			}
		case <-ping.C:
			if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
				return
			}
		}
	}
}

func (s *Stream) Publish(ctx context.Context, ownerID model.ID, event string, payload any) {
	push := protocol.Push{Event: event}
	if payload != nil {
		p, err := json.Marshal(payload)
		if err != nil {
			return
		}
		push.Payload = p
	}
	b, err := json.Marshal(push)
	if err != nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for sb := range s.subs[ownerID] {
		select {
		case sb.ch <- b:
		default:
			sb.lost()
		}
	}
}

func (s *Stream) add(owner model.ID, sb *sub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs[owner] == nil {
		s.subs[owner] = map[*sub]struct{}{}
	}
	s.subs[owner][sb] = struct{}{}
}

func (s *Stream) remove(owner model.ID, sb *sub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subs[owner], sb)
}
