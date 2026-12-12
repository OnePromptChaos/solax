package session

import (
	"sync"

	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Machine struct {
	mu    sync.Mutex
	state protocol.SessionState
}

func NewMachine() *Machine {
	return &Machine{state: protocol.SessionStarting}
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
	switch protocol.LifecycleKind(e.Update.Tag()) {
	case protocol.LifecycleStarted:
		if m.state != protocol.SessionStarting {
			return m.state, errs.ErrConflict
		}
		m.state = protocol.SessionIdle
	case protocol.LifecycleExited:
		m.state = protocol.SessionExited
	}
	switch protocol.StateOf(e.Update).(type) {
	case acp.StateUpdateRunning:
		if m.state != protocol.SessionIdle {
			return m.state, errs.ErrConflict
		}
		m.state = protocol.SessionBusy
	case acp.StateUpdateIdle:
		if m.state != protocol.SessionBusy {
			return m.state, errs.ErrConflict
		}
		m.state = protocol.SessionIdle
	}
	return m.state, nil
}
