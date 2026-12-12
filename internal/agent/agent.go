package agent

import (
	"context"
	"fmt"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/ir"
)

type Runtime interface {
	Kind() ir.Kind
	Probe(ctx context.Context) (Probe, error)
	Start(ctx context.Context, spec SessionSpec) (Session, error)
}

type Session interface {
	Ref() ir.SessionRef
	Caps() ir.Caps
	Send(ctx context.Context, in ir.Input) (Accepted, error)
	Resolve(ctx context.Context, requestID string, d acp.RequestPermissionResponse) error
	Events() <-chan ir.Event
	Emitted() uint64
	Close(ctx context.Context) error
}

type SessionSpec struct {
	SessionID    string
	Resume       *ir.SessionRef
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
	Caps     ir.Caps
	Commands []ir.Command
}

type Accepted struct {
	Emulated  bool
	Duplicate bool
	Handled   bool
}

func Find(ds []Runtime, k ir.Kind) (Runtime, error) {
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
