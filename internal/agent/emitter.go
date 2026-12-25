package agent

import (
	"sync"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Emitter struct {
	sessionID string
	now       func() time.Time

	mu     sync.Mutex
	seq    uint64
	queue  []protocol.Event
	closed bool
	wake   chan struct{}
	out    chan protocol.Event
}

func NewEmitter(sessionID string) *Emitter {
	e := &Emitter{sessionID: sessionID, now: time.Now, wake: make(chan struct{}, 1), out: make(chan protocol.Event, 64)}
	go e.forward()
	return e
}

func (e *Emitter) Events() <-chan protocol.Event { return e.out }

func (e *Emitter) Emitted() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seq
}

func (e *Emitter) Emit(evs ...protocol.Event) {
	if len(evs) == 0 {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	for _, ev := range evs {
		e.seq++
		ev.Seq, ev.SessionID = e.seq, acp.SessionID(e.sessionID)
		if ev.At.IsZero() {
			ev.At = e.now().UTC()
		}
		e.queue = append(e.queue, ev)
	}
	e.mu.Unlock()
	e.signal()
}

func (e *Emitter) Close() {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.signal()
}

func (e *Emitter) signal() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Emitter) forward() {
	defer close(e.out)
	for {
		e.mu.Lock()
		batch, closed := e.queue, e.closed
		e.queue = nil
		e.mu.Unlock()
		for _, ev := range batch {
			e.out <- ev
		}
		if closed && len(batch) == 0 {
			return
		}
		if len(batch) == 0 {
			<-e.wake
		}
	}
}
