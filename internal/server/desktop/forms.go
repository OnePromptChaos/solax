package desktop

import (
	"context"
	"encoding/json/jsontext"
	"errors"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type question struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (t *tree) cancelForms() {
	for _, q := range t.questions {
		q.cancel()
	}
	for _, q := range t.questions {
		<-q.done
	}
	t.questions = nil
}

func (c *connection) syncForms(t *tree) error {
	if !c.forms {
		return nil
	}
	pending := make(map[protocol.ACPQuestion]*question)
	for _, n := range t.nodes {
		if n.Kind != "workflow" || n.ReadOnly || n.State.Tag() != "requires_action" {
			continue
		}
		w, steps, err := service.WorkflowRun(c.ctx, c.actor, n.ObjectID)
		if err != nil {
			return err
		}
		if w.State != model.WorkflowWaiting {
			continue
		}
		for _, step := range steps {
			if step.State != model.StepPending || step.Kind != "ask" || step.Question.WorkflowQuestion == nil {
				continue
			}
			key := protocol.ACPQuestion{WorkflowID: w.ID, StepKey: step.Key}
			if q := t.questions[key]; q != nil {
				pending[key] = q
				continue
			}
			ctx, cancel := context.WithCancel(c.ctx)
			q := &question{cancel: cancel, done: make(chan struct{})}
			pending[key] = q
			req := step.Question.Form(acp.SessionID(n.ID))
			_ = req.Meta.Set(protocol.ACPQuestionKey, key)
			c.work.Go(func() {
				defer cancel()
				defer close(q.done)
				c.ask(ctx, key, req)
			})
		}
	}
	for key, q := range t.questions {
		if pending[key] == nil {
			q.cancel()
			<-q.done
		}
	}
	t.questions = pending
	return nil
}

func (c *connection) ask(ctx context.Context, key protocol.ACPQuestion, req acp.CreateElicitationRequestFormSession) {
	for ctx.Err() == nil {
		var raw jsontext.Value
		if err := c.peer.Call(ctx, acp.ClientMethodsElicitationCreate, req, &raw); err != nil || ctx.Err() != nil {
			return
		}
		res, err := acp.Decode[acp.CreateElicitationResponse](raw)
		accept, ok := res.(acp.CreateElicitationResponseAccept)
		if !ok && err == nil {
			return
		}
		if !ok {
			err = errs.ErrInvalid
		} else {
			answer := protocol.AnswerRequest{StepKey: key.StepKey}
			for field, v := range accept.Content {
				s, e := v.As[string]()
				if e != nil {
					err = errs.ErrInvalid
					break
				}
				switch field {
				case "choice":
					answer.Choice = s
				case "text":
					answer.Text = s
				default:
					err = errs.ErrInvalid
				}
			}
			if err == nil {
				_, err = service.AnswerWorkflow(ctx, c.actor, key.WorkflowID, answer)
			}
		}
		if c.extensions {
			out := protocol.ACPAnswerResult{WorkflowID: key.WorkflowID, StepKey: key.StepKey}
			if err != nil {
				out.Error = rpcError(string(req.SessionID), err).Message
			}
			if e := c.peer.Notify(protocol.ACPAnswerMethod, out); e != nil {
				return
			}
		}
		if !errors.Is(err, errs.ErrInvalid) {
			return
		}
	}
}
