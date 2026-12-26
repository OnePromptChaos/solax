package service

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/hub"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Event struct {
	Name          string
	Task          *protocol.Task
	Workflow      *protocol.Workflow
	SessionInputs *protocol.SessionInputsNote
	Runtime       *RuntimeEvent
	SessionConfig *SessionConfigNote
}

type Hooks struct {
	Publish       func(ctx context.Context, ownerID string, ev Event)
	Wake          func()
	CheckWorkflow func(ctx context.Context, source string) (protocol.WorkflowMeta, error)
	RunWorkflow   func(id string)
	StopWorkflow  func(id string)
	WakeWorkflow  func(id string)
}

type Service struct {
	store *model.Store
	auth  *auth.Auth
	hub   *hub.Hub

	mu    sync.RWMutex
	now   func() time.Time
	hooks Hooks
}

func New(store *model.Store, authenticator *auth.Auth, h *hub.Hub) *Service {
	return &Service{
		store: store,
		auth:  authenticator,
		hub:   h,
		now:   time.Now,
	}
}

func (s *Service) SetHooks(h Hooks) {
	s.mu.Lock()
	s.hooks = h
	s.mu.Unlock()
}

func (s *Service) Hooks() Hooks {
	s.mu.RLock()
	h := s.hooks
	s.mu.RUnlock()
	return h
}

func (s *Service) SetClock(now func() time.Time) {
	if now == nil {
		now = time.Now
	}
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

func (s *Service) Now() time.Time {
	s.mu.RLock()
	fn := s.now
	s.mu.RUnlock()
	return fn()
}

func (s *Service) clock() time.Time { return s.Now().UTC().Truncate(time.Millisecond) }

func (s *Service) publish(ctx context.Context, ownerID string, ev Event) {
	if fn := s.Hooks().Publish; fn != nil {
		fn(ctx, ownerID, ev)
	}
}

func (s *Service) wake() {
	if fn := s.Hooks().Wake; fn != nil {
		fn()
	}
}

func (s *Service) checkWorkflow(ctx context.Context, source string) (protocol.WorkflowMeta, error) {
	if fn := s.Hooks().CheckWorkflow; fn != nil {
		return fn(ctx, source)
	}
	return protocol.WorkflowMeta{}, errs.ErrUnavailable
}

func (s *Service) runWorkflow(id string) {
	if fn := s.Hooks().RunWorkflow; fn != nil {
		fn(id)
	}
}

func (s *Service) stopWorkflow(id string) {
	if fn := s.Hooks().StopWorkflow; fn != nil {
		fn(id)
	}
}

func (s *Service) wakeWorkflow(id string) {
	if fn := s.Hooks().WakeWorkflow; fn != nil {
		fn(id)
	}
}

func (s *Service) issueToken(ctx context.Context, r model.TokenRequest) (string, error) {
	if s.auth == nil {
		return "", nil
	}
	return s.auth.IssueToken(ctx, r)
}

func (s *Service) online(machineID string) bool {
	return s.hub != nil && s.hub.Online(machineID)
}

func (s *Service) disconnect(machineID string) {
	if s.hub != nil {
		s.hub.Disconnect(machineID)
	}
}

func (s *Service) sendInterrupt(ctx context.Context, machineID, sessionID string) error {
	if s.hub == nil {
		return errs.ErrUnavailable
	}
	return s.hub.Cancel(ctx, machineID, sessionID)
}

func (s *Service) closeSession(ctx context.Context, machineID, sessionID string) error {
	if s.hub == nil {
		return errs.ErrUnavailable
	}
	return s.hub.CloseSession(ctx, machineID, sessionID)
}

func (s *Service) setSessionConfig(ctx context.Context, machineID, sessionID, configID, value string) ([]acp.SessionConfigOption, error) {
	if s.hub == nil {
		return nil, errs.ErrUnavailable
	}
	return s.hub.SetConfigOption(ctx, machineID, sessionID, configID, value)
}

func requireActor(a model.Actor) error {
	if a.OwnerID == "" {
		return errs.ErrForbidden
	}
	switch a.Kind {
	case model.AuthorHuman, model.AuthorDelegate, model.AuthorWorkflow, model.AuthorAgent:
		return nil
	default:
		return errs.ErrForbidden
	}
}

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
