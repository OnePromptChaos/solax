package session

import (
	"strings"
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
	if in.Ref != "" {
		if _, ok := q.seen[in.Ref]; ok {
			return nil
		}
		q.seen[in.Ref] = struct{}{}
	}
	q.pending = append(q.pending, in)
	return nil
}

func (q *Queue) Drain(s ir.SessionState) ([]ir.Input, error) {
	if s != ir.SessionIdle && s != ir.SessionExited {
		return nil, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil, nil
	}

	var (
		notes []string
		out   []ir.Input
	)
	for _, in := range q.pending {
		if in.Mode == ir.ModeNote {
			if t := strings.TrimSpace(in.Text); t != "" {
				notes = append(notes, t)
			}
			continue
		}
		out = append(out, in)
	}
	if len(notes) > 0 {
		out = append([]ir.Input{{Mode: ir.ModeNote, Text: strings.Join(notes, "\n\n")}}, out...)
	}
	q.pending = nil
	return out, nil
}
