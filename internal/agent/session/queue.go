package session

import (
	"sync"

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

func (q *Queue) Push(in protocol.Input) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if in.Ref() != "" {
		if _, ok := q.seen[in.Ref()]; ok {
			return
		}
		q.seen[in.Ref()] = struct{}{}
	}
	q.pending = append(q.pending, in)
}

func (q *Queue) Next() (protocol.Input, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return protocol.Input{}, false
	}
	in := q.pending[0]
	q.pending[0] = protocol.Input{}
	q.pending = q.pending[1:]
	return in, true
}
