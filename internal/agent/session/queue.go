package session

import (
	"sync"

	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Queue struct {
	mu      sync.Mutex
	pending []protocol.Input
	seen    map[string]struct{}
}

func NewQueue() *Queue { return &Queue{seen: map[string]struct{}{}} }

func (q *Queue) Seen(ref string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.seen[ref]
	return ok
}

func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending)
}

func (q *Queue) Remember(ref string) {
	if ref == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.seen[ref] = struct{}{}
}

func (q *Queue) Push(in protocol.Input) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if in.Ref() != "" {
		if _, ok := q.seen[in.Ref()]; ok {
			return nil
		}
		q.seen[in.Ref()] = struct{}{}
	}
	q.pending = append(q.pending, in)
	return nil
}

func (q *Queue) Next() []protocol.Input {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil
	}
	n := 1
	if !alone(q.pending[0]) {
		for n < len(q.pending) && !alone(q.pending[n]) {
			n++
		}
	}
	out := q.pending[:n:n]
	q.pending = q.pending[n:]
	return out
}

func alone(in protocol.Input) bool {
	if in.Mode == protocol.ModeCommand {
		return true
	}
	_, _, ok := command.Parse(in.Text())
	return ok
}
