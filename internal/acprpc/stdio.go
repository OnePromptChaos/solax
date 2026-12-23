package acprpc

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

const (
	maxFrameSize   = 8 << 20
	maxRequests    = 256
	writeQueueSize = 4096
)

type Peer struct {
	readFrame  func(context.Context) ([]byte, error)
	writeFrame func(context.Context, []byte) error

	started atomic.Bool
	next    atomic.Int64
	life    context.Context
	stop    context.CancelCauseFunc
	writes  chan frame
	workers sync.WaitGroup

	mu       sync.Mutex
	pending  map[string]*pendingCall
	handlers map[string]activeRequest
}

type frame struct {
	data []byte
	sent chan struct{}
}

type pendingCall struct {
	ready chan struct{}
	reply Message
}

type activeRequest struct {
	cancel context.CancelFunc
	prompt acp.SessionID
}

func NewPeer(r io.Reader, w io.Writer) *Peer {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, maxFrameSize+1)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, frame, err := bufio.ScanLines(data, false)
		if atEOF && len(data) > 0 && advance == 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return advance, frame, err
	})
	return newPeer(func(context.Context) ([]byte, error) {
		if scanner.Scan() {
			return scanner.Bytes(), nil
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
		return nil, io.EOF
	}, func(_ context.Context, data []byte) error {
		data = append(data, '\n')
		n, err := w.Write(data)
		if err == nil && n != len(data) {
			return io.ErrShortWrite
		}
		return err
	})
}

func newPeer(read func(context.Context) ([]byte, error), write func(context.Context, []byte) error) *Peer {
	life, stop := context.WithCancelCause(context.Background())
	return &Peer{
		readFrame: read, writeFrame: write, life: life, stop: stop,
		writes:   make(chan frame, writeQueueSize),
		pending:  make(map[string]*pendingCall),
		handlers: make(map[string]activeRequest),
	}
}

func (p *Peer) Serve(ctx context.Context, handle func(context.Context, Message) (any, *Error), notify func(Message) error) error {
	if p.started.Swap(true) {
		return errors.New("peer already started")
	}
	if err := ctx.Err(); err != nil {
		p.stop(err)
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer p.workers.Wait()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { p.stop(ctx.Err()) })
	defer stop()
	in := make(chan Message)
	end := make(chan error, 1)
	go func() { end <- p.read(in) }()
	go p.write()
	for p.life.Err() == nil {
		select {
		case <-p.life.Done():
		case err := <-end:
			p.stop(err)
		case m := <-in:
			switch {
			case m.Method == "":
				p.mu.Lock()
				key := string(m.ID)
				if call := p.pending[key]; call != nil {
					call.reply = m
					close(call.ready)
					delete(p.pending, key)
				}
				p.mu.Unlock()
			case m.ID != nil:
				p.dispatch(ctx, m, handle)
			case m.Method == acp.ProtocolMethodsCancelRequest:
				c, err := acp.Decode[acp.CancelRequestNotification](m.Params)
				if err != nil {
					p.stop(err)
					continue
				}
				key := requestKey(c.RequestID.RawJSON())
				p.mu.Lock()
				if cancel := p.handlers[key].cancel; cancel != nil {
					cancel()
				}
				p.mu.Unlock()
			default:
				if m.Method == acp.AgentMethodsSessionCancel {
					p.mu.Lock()
					p.cancelPromptsLocked(m)
					p.mu.Unlock()
				}
				if notify != nil {
					if err := notify(m); err != nil {
						p.stop(err)
					}
				}
			}
		}
	}
	return context.Cause(p.life)
}

func (p *Peer) read(in chan<- Message) error {
	for p.life.Err() == nil {
		data, err := p.readFrame(p.life)
		if err != nil {
			return err
		}
		m, bad := Decode(data)
		if bad != nil {
			if m.ID == nil {
				return bad
			}
			p.enqueue(Reply(m.ID, nil, bad))
			continue
		}
		select {
		case in <- m:
		case <-p.life.Done():
			return context.Cause(p.life)
		}
	}
	return context.Cause(p.life)
}

func (p *Peer) write() {
	for p.life.Err() == nil {
		select {
		case <-p.life.Done():
			return
		case f := <-p.writes:
			if err := p.writeFrame(p.life, f.data); err != nil {
				p.stop(err)
				return
			}
			if f.sent != nil {
				close(f.sent)
			}
		}
	}
}

func (p *Peer) send(data []byte, sent chan struct{}) error {
	if err := context.Cause(p.life); err != nil {
		return err
	}
	if len(data) > maxFrameSize {
		return errors.New("ACP frame exceeds 8 MiB")
	}
	select {
	case p.writes <- frame{data: data, sent: sent}:
		return nil
	default:
		return errors.New("ACP write queue full")
	}
}

func requestKey(id jsontext.Value) string {
	if id.Kind() == '"' {
		id = id.Clone()
		_ = id.Format()
	}
	return string(id)
}

func requestSession(m Message) acp.SessionID {
	var req struct {
		ID acp.SessionID `json:"sessionId"`
	}
	if json.Unmarshal(m.Params, &req) != nil {
		return ""
	}
	return req.ID
}

func (p *Peer) cancelPromptsLocked(m Message) {
	session := requestSession(m)
	for _, req := range p.handlers {
		if session != "" && req.prompt == session {
			req.cancel()
		}
	}
}

type AfterReply struct {
	Result any
	After  func()
}

func (p *Peer) dispatch(ctx context.Context, m Message, handle func(context.Context, Message) (any, *Error)) {
	id := requestKey(m.ID)
	var prompt acp.SessionID
	if m.Method == acp.AgentMethodsSessionPrompt {
		prompt = requestSession(m)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.handlers[id].cancel != nil {
		p.stop(&Error{Code: acp.ErrorCodeInvalidRequest, Message: "Duplicate request ID"})
		return
	}
	if len(p.handlers) >= maxRequests {
		p.enqueue(Reply(m.ID, nil, &Error{Code: AgentBusy, Message: "Too many active requests"}))
		return
	}
	if m.Method == acp.AgentMethodsSessionClose {
		p.cancelPromptsLocked(m)
	}
	ctx, cancel := context.WithCancel(ctx)
	p.handlers[id] = activeRequest{cancel: cancel, prompt: prompt}
	p.workers.Go(func() {
		defer cancel()
		var result any
		var failure *Error
		if handle == nil {
			failure = &Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		} else {
			result, failure = handle(ctx, m)
		}
		if reply, ok := result.(AfterReply); ok {
			defer reply.After()
			result = reply.Result
		}
		accepted := m.Method == acp.AgentMethodsSessionPrompt && result != nil && failure == nil
		if ctx.Err() != nil && !accepted {
			failure = &Error{Code: acp.ErrorCodeRequestCancelled, Message: "Request cancelled"}
		}
		if result == nil {
			result = struct{}{}
		}
		data, err := Reply(m.ID, result, failure)
		if err != nil || len(data) > maxFrameSize {
			data, err = Reply(m.ID, nil, &Error{Code: acp.ErrorCodeInternalError, Message: "Cannot encode response within the frame limit"})
		}
		p.mu.Lock()
		delete(p.handlers, id)
		p.mu.Unlock()
		p.enqueue(data, err)
	})
}

func (p *Peer) enqueue(data []byte, err error) {
	if err == nil {
		err = p.send(data, nil)
	}
	if err != nil {
		p.stop(err)
	}
}

func (p *Peer) Call(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if params == nil {
		params = struct{}{}
	}
	id := p.next.Add(1)
	m, err := Request(id, method, params)
	if err != nil {
		return err
	}
	data, err := m.Marshal()
	if err != nil {
		return err
	}
	call := &pendingCall{ready: make(chan struct{})}
	key := string(m.ID)
	p.mu.Lock()
	if len(p.pending) >= maxRequests {
		p.mu.Unlock()
		return &Error{Code: AgentBusy, Message: "Too many active calls"}
	}
	p.pending[key] = call
	p.mu.Unlock()
	if err = p.send(data, nil); err == nil {
		select {
		case <-call.ready:
		case <-ctx.Done():
		case <-p.life.Done():
		}
	}
	p.mu.Lock()
	delete(p.pending, key)
	p.mu.Unlock()
	if err != nil {
		return err
	}
	if call.reply.ID != nil {
		if result == nil {
			result = &struct{}{}
		}
		return call.reply.ReadResult(m.ID, result)
	}
	if err := context.Cause(p.life); err != nil {
		return err
	}
	requestID, _ := acp.NewRequestID(id)
	p.enqueue(Notify(acp.ProtocolMethodsCancelRequest, acp.CancelRequestNotification{RequestID: requestID}))
	return ctx.Err()
}

func (p *Peer) Notify(method string, params any) error {
	if params == nil {
		params = struct{}{}
	}
	data, err := Notify(method, params)
	if err != nil {
		return err
	}
	return p.SendRaw(data)
}

// NotifyAsync queues a notification on the FIFO write channel without waiting
// for the underlying socket write to complete.
func (p *Peer) NotifyAsync(method string, params any) error {
	if params == nil {
		params = struct{}{}
	}
	data, err := Notify(method, params)
	if err != nil {
		return err
	}
	return p.sendBlocking(data)
}

func (p *Peer) sendBlocking(data []byte) error {
	if err := context.Cause(p.life); err != nil {
		return err
	}
	if len(data) > maxFrameSize {
		return errors.New("ACP frame exceeds 8 MiB")
	}
	select {
	case p.writes <- frame{data: data}:
		return nil
	case <-p.life.Done():
		return context.Cause(p.life)
	}
}

func (p *Peer) SendRaw(data []byte) error {
	sent := make(chan struct{})
	if err := p.send(data, sent); err != nil {
		return err
	}
	select {
	case <-sent:
		return nil
	case <-p.life.Done():
		return context.Cause(p.life)
	}
}
