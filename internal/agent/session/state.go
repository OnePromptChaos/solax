package session

import (
	"sync"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Machine struct {
	mu    sync.Mutex
	state protocol.SessionState
	turn  string
	open  map[string]struct{}
}

func NewMachine() *Machine {
	return &Machine{state: protocol.SessionStarting, open: map[string]struct{}{}}
}

func (m *Machine) State() protocol.SessionState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Machine) Apply(e protocol.Event) (protocol.SessionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == protocol.SessionExited {
		return m.state, errs.ErrConflict
	}
	switch e.Type() {
	case protocol.SessionStarted:
		if m.state != protocol.SessionStarting {
			return m.state, errs.ErrConflict
		}
		m.state = protocol.SessionIdle
	case protocol.SessionUpdated, protocol.SessionReset, protocol.CommandCompleted:
	case protocol.TurnStarted:
		if m.state != protocol.SessionIdle {
			return m.state, errs.ErrConflict
		}
		m.state, m.turn = protocol.SessionBusy, e.TurnID
	case protocol.TurnCompleted:
		if m.state != protocol.SessionBusy && m.state != protocol.SessionWaiting {
			return m.state, errs.ErrConflict
		}
		m.state, m.turn, m.open = protocol.SessionIdle, "", map[string]struct{}{}
	case protocol.RequestOpened:
		req := e.Request()
		if m.state != protocol.SessionBusy || req == nil || req.ID == "" {
			return m.state, errs.ErrConflict
		}
		m.open[req.ID] = struct{}{}
		m.state = protocol.SessionWaiting
	case protocol.RequestResolved:
		req := e.Request()
		if m.state != protocol.SessionWaiting || req == nil {
			return m.state, errs.ErrConflict
		}
		delete(m.open, req.ID)
		if len(m.open) == 0 {
			m.state = protocol.SessionBusy
		}
	case protocol.SessionExitedEvent:
		m.state, m.open = protocol.SessionExited, map[string]struct{}{}
	}
	return m.state, nil
}
