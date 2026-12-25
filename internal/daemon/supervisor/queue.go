package supervisor

import (
	"sync"

	"github.com/austiecodes/solax/pkg/protocol"
)

type inputQueue struct {
	mu      sync.Mutex
	pending []protocol.Input
	seen    map[string]struct{}
}

func newInputQueue() *inputQueue { return &inputQueue{seen: map[string]struct{}{}} }

func (q *inputQueue) Seen(ref string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.seen[ref]
	return ok
}

func (q *inputQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending)
}

func (q *inputQueue) Remember(ref string) {
	if ref == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.seen[ref] = struct{}{}
}

func (q *inputQueue) Push(in protocol.Input) {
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

func (q *inputQueue) Next() (protocol.Input, bool) {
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
