package supervisor

import (
	"sync"

	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type stateMachine struct {
	mu         sync.Mutex
	state      protocol.SessionState
	foreground acp.StateUpdate
}

func newStateMachine() *stateMachine {
	return &stateMachine{state: protocol.SessionStarting}
}

func (m *stateMachine) State() protocol.SessionState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *stateMachine) Snapshot() (protocol.SessionState, acp.StateUpdate) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, m.foreground
}

func (m *stateMachine) Apply(e protocol.Event) (protocol.SessionState, error) {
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
		m.foreground = acp.StateUpdateIdle{Value: acp.IdleStateUpdateUntagged{}}
	case protocol.LifecycleExited:
		m.state = protocol.SessionExited
	}
	foreground := protocol.StateOf(e.Update)
	switch foreground.(type) {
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
	if foreground != nil {
		m.foreground = foreground
	}
	return m.state, nil
}
