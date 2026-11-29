package framing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
)

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

var ErrClosed = errors.New("framing: rpc peer closed")

type Handler interface {
	HandleRequest(ctx context.Context, method string, params json.RawMessage) (any, error)
	HandleNotification(ctx context.Context, method string, params json.RawMessage, raw []byte)
}

type Peer struct {
	r *Reader
	w *Writer
	h Handler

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
	Error  *RPCError       `json:"error,omitempty"`
}

func NewPeer(r io.Reader, w io.Writer, h Handler) *Peer {
	return &Peer{r: NewReader(r), w: NewWriter(w), h: h, pending: map[string]chan rpcMessage{}}
}

func (p *Peer) Run(ctx context.Context) error {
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
			p.answer(ctx, m)
		case m.Method != "":
			p.h.HandleNotification(ctx, m.Method, m.Params, rec)
		case len(m.ID) > 0:
			p.mu.Lock()
			ch, ok := p.pending[idKey(m.ID)]
			delete(p.pending, idKey(m.ID))
			p.mu.Unlock()
			if ok {
				ch <- m
			}
		}
	}
}

func (p *Peer) answer(ctx context.Context, m rpcMessage) {
	res, err := p.h.HandleRequest(ctx, m.Method, m.Params)
	out := map[string]any{"id": m.ID}
	if err != nil {
		var re *RPCError
		if !errors.As(err, &re) {
			re = &RPCError{Code: -32603, Message: err.Error()}
		}
		out["error"] = re
	} else {
		out["result"] = res
	}
	_ = p.w.Write(out)
}

func (p *Peer) Call(ctx context.Context, method string, params, out any) error {
	id := strconv.FormatInt(p.next.Add(1), 10)
	ch := make(chan rpcMessage, 1)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrClosed
	}
	p.pending[id] = ch
	p.mu.Unlock()

	n, _ := strconv.ParseInt(id, 10, 64)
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
			return ErrClosed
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

func (p *Peer) Notify(ctx context.Context, method string, params any) error {
	return p.w.Write(map[string]any{"method": method, "params": params})
}

func (p *Peer) drop(id string) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *Peer) closeAll() {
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
