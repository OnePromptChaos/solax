package session

import (
	"sync"

	"github.com/austiecodes/solax/pkg/ir"
)

type Queue struct {
	mu      sync.Mutex
	pending []ir.Input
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

func (q *Queue) Push(in ir.Input) error {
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

func (q *Queue) Next() []ir.Input {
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

func alone(in ir.Input) bool {
	if in.Mode == ir.ModeCommand {
		return true
	}
	_, _, ok := ir.ParseSlash(in.Text())
	return ok
}
