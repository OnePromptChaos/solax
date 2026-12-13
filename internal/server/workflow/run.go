package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"syscall"
	"time"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/workflowrpc"
)

const maxReplacements = 3

type run struct {
	id     string
	r      *Runner
	cancel context.CancelCauseFunc
	w      model.Workflow

	mu    sync.Mutex
	wake  chan struct{}
	child *childProcess
}

func (rn *run) exec(ctx context.Context) {
	defer rn.r.done(rn.id)
	w, err := model.Read.GetWorkflow(ctx, rn.id)
	if err != nil {
		if ctx.Err() == nil {
			rn.r.log.Error("workflow: load", "workflow", rn.id, "err", err)
		}
		return
	}
	if !w.State.Active() {
		return
	}
	if !rn.begin(ctx, w.Generation) {
		return
	}
	deadline := w.CreatedAt.Add(maxWall)
	ctx, cancel := context.WithDeadlineCause(ctx, deadline, service.ErrWorkflowTimeout)
	defer cancel()

	select {
	case rn.r.slots <- struct{}{}:
		defer func() { <-rn.r.slots }()
	case <-ctx.Done():
		rn.finish(ctx, nil, context.Cause(ctx))
		return
	}
	unknown, err := model.Read.HasUnknownReleaseOrder(ctx, rn.id)
	if unknown {
		err = fmt.Errorf("workflow %s: cannot recover result order from a database before version 26", rn.id)
	}
	if err != nil {
		rn.finish(ctx, nil, err)
		return
	}

	program := workflowrpc.Program{
		RunID: w.ID, Source: w.Source, Args: json.RawMessage(w.ArgsJSON), Deadline: deadline,
	}
	for attempt := 0; ; attempt++ {
		child, err := startChild(ctx, rn)
		if err != nil {
			rn.finish(ctx, nil, err)
			return
		}
		result, err := child.run(ctx, rn, program)
		retry := ctx.Err() == nil && !child.finished && lostRunner(err)
		if retry && attempt == maxReplacements {
			retry = false
			err = fmt.Errorf("workflow runner failed after %d replacements: %w", maxReplacements, err)
		}
		if !retry {
			rn.finish(ctx, result, err)
		}
		child.close()
		if !retry {
			return
		}

		rn.r.log.Warn("workflow runner disconnected", "workflow", rn.id, "generation", rn.w.Generation, "err", err)
		select {
		case <-ctx.Done():
			rn.finish(ctx, nil, context.Cause(ctx))
			return
		case <-time.After((100 * time.Millisecond) << attempt):
		}
		if !rn.begin(ctx, rn.w.Generation) {
			return
		}
	}
}

func lostRunner(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, syscall.EPIPE)
}

func (rn *run) begin(ctx context.Context, expected int64) bool {
	w, err := service.BeginExecution(ctx, rn.id, expected)
	if err != nil {
		if !errors.Is(err, service.ErrStaleExecution) {
			if rn.w.Generation > 0 {
				rn.finish(ctx, nil, err)
			} else if ctx.Err() == nil {
				rn.r.log.Error("workflow: claim execution", "workflow", rn.id, "err", err)
			}
		}
		return false
	}
	rn.mu.Lock()
	rn.w = w
	rn.mu.Unlock()
	return true
}

func (rn *run) finish(ctx context.Context, result json.RawMessage, err error) {
	if errors.Is(context.Cause(ctx), errStopped) || rn.r.ctx.Err() != nil {
		return
	}
	if cause := context.Cause(ctx); cause != nil {
		err = cause
		result = nil
	}
	if errors.Is(err, service.ErrStaleExecution) {
		return
	}
	err = service.FinishWorkflow(context.WithoutCancel(ctx), rn.w.Generation, rn.id, result, err)
	if err != nil && !errors.Is(err, service.ErrStaleExecution) {
		rn.r.log.Error("workflow: finish", "workflow", rn.id, "err", err)
	}
}

func (rn *run) sessionID() string {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.child == nil {
		return ""
	}
	return string(rn.child.session)
}

func (rn *run) notify() {
	rn.mu.Lock()
	close(rn.wake)
	rn.wake = make(chan struct{})
	rn.mu.Unlock()
}

func (rn *run) waitFor(ctx context.Context, done func() (bool, error)) error {
	for {
		rn.mu.Lock()
		ch := rn.wake
		rn.mu.Unlock()
		if ok, err := done(); ok || err != nil {
			return err
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}
