package agent

import (
	"context"
	"fmt"

	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Runtime interface {
	Kind() protocol.Kind
	Probe(ctx context.Context) (Probe, error)
	Start(ctx context.Context, spec SessionSpec) (Session, error)
}

type Session interface {
	Ref() protocol.SessionRef
	Caps() protocol.Caps
	Send(ctx context.Context, in protocol.Input) (Accepted, error)
	Events() <-chan protocol.Event
	Emitted() uint64
	Close(ctx context.Context) error
}

// SessionConfig describes the effective model and effort of a live runtime session.
type SessionConfig struct {
	Model  string
	Effort string
}

// Configurable is an optional interface implemented by sessions that can apply
// per-session model or effort changes after startup.
type Configurable interface {
	SetConfig(ctx context.Context, configID, value string) (SessionConfig, error)
}

type SessionSpec struct {
	SessionID    string
	Resume       *protocol.SessionRef
	Dir          string
	Model        string
	Effort       string
	Instructions string
	Env          map[string]string
	Tools        ToolPolicy
	Extensions   []string
	Plugin       string
	Options      map[string]any
}

type ToolPolicy struct {
	Allow []string
	Deny  []string
}

type Probe struct {
	Version  string
	OK       bool
	Problem  string
	Caps     protocol.Caps
	Commands []command.Command
	Models   []protocol.ModelInfo
}

// Accepted tells how a session took an input. Handled means that the runtime
// ran the input itself, without the model, and that its turn ended before Send
// returned.
type Accepted struct {
	Emulated  bool
	Duplicate bool
	Handled   bool
}

func Find(ds []Runtime, k protocol.Kind) (Runtime, error) {
	for _, d := range ds {
		if d.Kind() == k {
			return d, nil
		}
	}
	return nil, fmt.Errorf("agent: no runtime %q", k)
}

func (s SessionSpec) Option(key, def string) string {
	if v, ok := s.Options[key].(string); ok && v != "" {
		return v
	}
	return def
}

func (s SessionSpec) EffortValue() string {
	if s.Effort != "" {
		return s.Effort
	}
	return s.Option("effort", "")
}
