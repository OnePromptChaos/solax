package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/austiecodes/solax/internal/agent/framing"
)

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

var errPeerClosed = errors.New("framing: rpc peer closed")

type peer struct {
	r *framing.Reader
	w *framing.Writer

	next    atomic.Int64
	mu      sync.Mutex
	pending map[string]chan rpcMessage
	closed  bool
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

func newPeer(r io.Reader, w io.Writer) *peer {
	return &peer{r: framing.NewReader(r), w: framing.NewWriter(w), pending: map[string]chan rpcMessage{}}
}

func (s *session) readMessages() error {
	p := s.peer
	defer p.closeAll()
	for {
		rec, err := p.r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var m rpcMessage
		if json.Unmarshal(rec, &m) != nil {
			continue
		}
		switch {
		case m.Method != "" && len(m.ID) > 0:
			s.answer(m)
		case m.Method != "":
			s.handleNotification(m.Method, m.Params)
		case len(m.ID) > 0:
			id := idKey(m.ID)
			p.mu.Lock()
			ch, ok := p.pending[id]
			delete(p.pending, id)
			p.mu.Unlock()
			if ok {
				ch <- m
			}
		}
	}
}

func (s *session) answer(m rpcMessage) {
	res, err := s.handleRequest(m.Method, m.Params)
	out := map[string]any{"id": m.ID}
	if err != nil {
		out["error"] = err
	} else {
		out["result"] = res
	}
	_ = s.peer.w.Write(out)
}

func (p *peer) call(ctx context.Context, method string, params, out any) error {
	n := p.next.Add(1)
	id := strconv.FormatInt(n, 10)
	ch := make(chan rpcMessage, 1)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errPeerClosed
	}
	p.pending[id] = ch
	p.mu.Unlock()

	if err := p.w.Write(map[string]any{"id": n, "method": method, "params": params}); err != nil {
		p.drop(id)
		return err
	}
	select {
	case <-ctx.Done():
		p.drop(id)
		return ctx.Err()
	case m, ok := <-ch:
		if !ok {
			return errPeerClosed
		}
		if m.Error != nil {
			return m.Error
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	}
}

func (p *peer) notify(method string, params any) error {
	return p.w.Write(map[string]any{"method": method, "params": params})
}

func (p *peer) drop(id string) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *peer) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for id, ch := range p.pending {
		close(ch)
		delete(p.pending, id)
	}
}

func idKey(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}
