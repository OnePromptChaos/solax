package workflowrunner

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"sync"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/js"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

type session struct {
	agent   *agent
	id      acp.SessionID
	cwd     acp.AbsolutePath
	vm      *js.VM
	program workflowrpc.Program
	message acp.SessionUpdateUserMessage
	cancel  context.CancelFunc
	done    chan struct{}

	mu        sync.Mutex
	state     acp.StateUpdate
	stopping  bool
	pending   int
	questions int
	calls     sync.WaitGroup
}

func (s *session) start(ctx context.Context, req acp.PromptRequest) (any, *acprpc.Error) {
	if s.program.RunID == "" {
		return nil, invalid("A script check cannot start a workflow")
	}
	id := acp.MessageID(*req.IdempotencyKey)
	if s.message.MessageID != "" {
		if id != s.message.MessageID {
			return nil, invalid("The workflow has already started")
		}
		return acp.PromptResponse{MessageID: id}, nil
	}
	if ctx.Err() != nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Request cancelled"}
	}
	s.message = acp.SessionUpdateUserMessage{MessageID: id, Content: optional.Of(req.Prompt)}
	runCtx, cancel := context.WithDeadline(s.agent.ctx, s.program.Deadline)
	s.cancel, s.done = cancel, make(chan struct{})
	s.update(s.message)
	s.setState(acp.StateUpdateRunning{})
	go s.run(runCtx)
	return acp.PromptResponse{MessageID: id}, nil
}

func (s *session) update(update acp.SessionUpdate) {
	msg := acp.UpdateSessionNotification{SessionID: s.id, Update: update}
	if err := s.agent.peer.Notify(acp.ClientMethodsSessionUpdate, msg); err != nil {
		s.agent.stop(err)
	}
}

func (s *session) setState(state acp.StateUpdate) {
	s.state = state
	s.update(acp.SessionUpdateStateUpdate{Value: state})
}

func (s *session) resume(replay bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if replay {
		if s.message.MessageID != "" {
			s.update(s.message)
		}
		s.update(acp.SessionUpdateReplayComplete{})
	}
	s.update(acp.SessionUpdateStateUpdate{Value: s.state})
}

func (s *session) close() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
	s.vm.Close()
}

func (s *session) run(ctx context.Context) {
	defer close(s.done)
	defer s.cancel()
	var out json.RawMessage
	var err error
	if ctx.Err() == nil {
		out, err = s.vm.Call(ctx, "main", s.host(ctx), s.program.Args)
	}
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	s.calls.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	var idle acp.IdleStateUpdate
	switch {
	case err == context.Canceled:
		idle = acp.IdleStateUpdateCancelled{}
	case err != nil:
		idle = acp.IdleStateUpdateError{Error: &acp.Error{Code: acp.ErrorCodeInternalError, Message: scriptError(err)}}
	default:
		idle = acp.IdleStateUpdateEndTurn{Meta: acp.Meta{workflowrpc.ResultKey: jsontext.Value(out)}}
	}
	s.setState(acp.StateUpdateIdle{Value: idle})
}

func (s *session) beginStep(ctx context.Context, kind string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.stopping {
		return false
	}
	s.calls.Add(1)
	s.progress(kind, 1)
	return true
}

func (s *session) endStep(ctx context.Context, kind string) {
	defer s.calls.Done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() == nil && !s.stopping {
		s.progress(kind, -1)
	}
}

func (s *session) progress(kind string, delta int) {
	s.pending += delta
	if kind == "ask" {
		s.questions += delta
	}
	blocked := s.pending > 0 && s.questions == s.pending
	if _, waiting := s.state.(acp.StateUpdateRequiresAction); blocked != waiting {
		if blocked {
			s.setState(acp.StateUpdateRequiresAction{})
		} else {
			s.setState(acp.StateUpdateRunning{})
		}
	}
}
