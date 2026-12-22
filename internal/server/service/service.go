package service

import (
	"context"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

var (
	Now              = time.Now
	SendInterrupt    = func(ctx context.Context, machineID, sessionID string) error { return errs.ErrUnavailable }
	CloseSession     = func(ctx context.Context, machineID, sessionID string) error { return errs.ErrUnavailable }
	SetSessionConfig = func(ctx context.Context, machineID, sessionID, configID, value string) ([]acp.SessionConfigOption, error) {
		return nil, errs.ErrUnavailable
	}
	Online     = func(machineID string) bool { return false }
	Disconnect = func(machineID string) {}
	Publish    = func(ctx context.Context, ownerID, event string, payload any) {}
	IssueToken = func(ctx context.Context, r model.TokenRequest) (string, error) { return "", nil }
	Wake       = func() {}
)

func requireManager(a model.Actor) error {
	if a.Kind != model.AuthorHuman && !a.Kind.CanDelegate() && a.Kind != model.AuthorWorkflow {
		return errs.ErrForbidden
	}
	return nil
}

func requireCaller(a model.Actor) error {
	if a.Kind != model.AuthorHuman && !a.Kind.CanDelegate() {
		return errs.ErrForbidden
	}
	return nil
}

func requireHuman(a model.Actor) error {
	if a.Kind != model.AuthorHuman {
		return errs.ErrForbidden
	}
	return nil
}

func owned(a model.Actor, owner string) error {
	if a.OwnerID == "" || a.OwnerID != owner {
		return errs.ErrNotFound
	}
	return nil
}

func clock() time.Time { return Now().UTC().Truncate(time.Millisecond) }

const (
	PushBots            = "bots.changed"
	PushProjects        = "projects.changed"
	PushMachines        = "machines.changed"
	PushTask            = "task"
	RuntimeUpdate       = "runtime.update"
	SessionConfigUpdate = "session.config"
	PushSessionInputs   = "session.inputs"
	PushWorkflow        = "workflow"
)

// SessionConfigNote carries an updated session config option list to open
// desktop connections watching the session.
type SessionConfigNote struct {
	SessionID     string
	RootID        string
	ConfigOptions []acp.SessionConfigOption
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

type afterCommit []func()

func (p *afterCommit) add(fn func()) { *p = append(*p, fn) }

func (p *afterCommit) run() {
	for _, fn := range *p {
		fn()
	}
}
