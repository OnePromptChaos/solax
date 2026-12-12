package session

import (
	"sync"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/ir"
)

type Machine struct {
	mu    sync.Mutex
	state ir.SessionState
	turn  string
	open  map[string]struct{}
}

func NewMachine() *Machine {
	return &Machine{state: ir.SessionStarting, open: map[string]struct{}{}}
}

func (m *Machine) State() ir.SessionState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Machine) Apply(e ir.Event) (ir.SessionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == ir.SessionExited {
		return m.state, errs.ErrConflict
	}
	switch e.Type() {
	case ir.SessionStarted:
		if m.state != ir.SessionStarting {
			return m.state, errs.ErrConflict
		}
		m.state = ir.SessionIdle
	case ir.SessionUpdated, ir.SessionReset, ir.CommandCompleted:
	case ir.TurnStarted:
		if m.state != ir.SessionIdle {
			return m.state, errs.ErrConflict
		}
		m.state, m.turn = ir.SessionBusy, e.TurnID
	case ir.TurnCompleted:
		if m.state != ir.SessionBusy && m.state != ir.SessionWaiting {
			return m.state, errs.ErrConflict
		}
		m.state, m.turn, m.open = ir.SessionIdle, "", map[string]struct{}{}
	case ir.RequestOpened:
		req := e.Request()
		if m.state != ir.SessionBusy || req == nil || req.ID == "" {
			return m.state, errs.ErrConflict
		}
		m.open[req.ID] = struct{}{}
		m.state = ir.SessionWaiting
	case ir.RequestResolved:
		req := e.Request()
		if m.state != ir.SessionWaiting || req == nil {
			return m.state, errs.ErrConflict
		}
		delete(m.open, req.ID)
		if len(m.open) == 0 {
			m.state = ir.SessionBusy
		}
	case ir.SessionExitedEvent:
		m.state, m.open = ir.SessionExited, map[string]struct{}{}
	}
	return m.state, nil
}
