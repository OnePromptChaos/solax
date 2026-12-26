package workflow

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/workflowrpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	maxWall      = service.WorkflowTimeout
	maxRuns      = 16
	maxChecks    = 4
	setupTimeout = 10 * time.Second
)

var errStopped = errors.New("workflow: stopped")

type Runner struct {
	svc    *service.Service
	store  *model.Store
	ctx    context.Context
	cancel context.CancelFunc
	log    *slog.Logger
	slots  chan struct{}
	checks chan struct{}
	wg     sync.WaitGroup

	mu   sync.Mutex
	runs map[string]*run
}

func New(svc *service.Service, store *model.Store, log *slog.Logger) *Runner {
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{
		svc: svc, store: store, ctx: ctx, cancel: cancel, log: log, runs: make(map[string]*run),
		slots: make(chan struct{}, maxRuns), checks: make(chan struct{}, maxChecks),
	}
}

func (r *Runner) Close() {
	r.mu.Lock()
	r.cancel()
	r.mu.Unlock()
	r.wg.Wait()
}

func (r *Runner) Check(ctx context.Context, source string) (protocol.WorkflowMeta, error) {
	r.mu.Lock()
	if err := r.ctx.Err(); err != nil {
		r.mu.Unlock()
		return protocol.WorkflowMeta{}, err
	}
	r.wg.Add(1)
	r.mu.Unlock()
	defer r.wg.Done()

	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	select {
	case r.checks <- struct{}{}:
		defer func() { <-r.checks }()
	case <-ctx.Done():
		return protocol.WorkflowMeta{}, ctx.Err()
	}
	child, err := startChild(ctx, nil)
	if err != nil {
		return protocol.WorkflowMeta{}, err
	}
	defer child.close()
	deadline, _ := ctx.Deadline()
	return child.setup(ctx, workflowrpc.Program{Source: source, Args: []byte("null"), Deadline: deadline.UTC()})
}

func (r *Runner) Start(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.runs[id]; ok || r.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancelCause(r.ctx)
	rn := &run{id: id, r: r, cancel: cancel, wake: make(chan struct{})}
	r.runs[id] = rn
	r.wg.Go(func() {
		defer cancel(nil)
		rn.exec(ctx)
	})
}

func (r *Runner) Stop(id string) {
	r.mu.Lock()
	rn := r.runs[id]
	r.mu.Unlock()
	if rn != nil {
		rn.cancel(errStopped)
	}
}

func (r *Runner) Wake(id string) {
	r.mu.Lock()
	rn := r.runs[id]
	r.mu.Unlock()
	if rn != nil {
		rn.notify()
	}
}

func (r *Runner) Resume(ctx context.Context) error {
	ws, err := r.svc.ActiveWorkflows(ctx)
	if err != nil {
		return err
	}
	for _, w := range ws {
		r.Start(w.ID)
	}
	return nil
}

func (r *Runner) done(id string) {
	r.mu.Lock()
	delete(r.runs, id)
	r.mu.Unlock()
}
