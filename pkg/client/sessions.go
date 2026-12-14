package client

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/gorilla/websocket"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func Retryable(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	return websocket.IsCloseError(err, websocket.CloseAbnormalClosure, websocket.CloseGoingAway, websocket.CloseTryAgainLater, websocket.CloseServiceRestart)
}

func (a *ACP) create(ctx context.Context, setup protocol.ACPSetup) (acp.NewSessionResponse, error) {
	req := acp.NewSessionRequest{Cwd: "/"}
	if err := req.Meta.Set(protocol.ACPSetupKey, setup); err != nil {
		return acp.NewSessionResponse{}, err
	}
	return a.New(ctx, req)
}

func (a *ACP) DefaultChat(ctx context.Context) (protocol.Chat, error) {
	res, err := a.create(ctx, protocol.ACPSetup{Kind: "chat", Default: true})
	if err != nil {
		return protocol.Chat{}, err
	}
	out, _, err := res.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	if err != nil || out.Chat == nil {
		return protocol.Chat{}, errors.New("missing default chat in session/new response")
	}
	return *out.Chat, nil
}

func (a *ACP) attach(ctx context.Context, id acp.SessionID) (protocol.ACPObject, error) {
	status, err := a.Status(ctx, id)
	if err != nil {
		return protocol.ACPObject{}, err
	}
	obj, ok, err := status.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || obj.RootID == "" || obj.ReadOnly {
		return obj, errors.New("session has no writable root")
	}
	_, err = a.Resume(ctx, acp.ResumeSessionRequest{Cwd: "/", SessionID: acp.SessionID(obj.RootID)})
	return obj, err
}

func (c *Client) submit(ctx context.Context, id acp.SessionID, setup protocol.ACPSetup, text string, target protocol.ACPTarget) (protocol.ACPResult, error) {
	var result protocol.ACPResult
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	key := acp.IdempotencyKey(rand.Text())
	for attempt := 0; ; attempt++ {
		a, err := c.DialACP(ctx, ACPHandlers{Name: "solax-cli"})
		if err != nil {
			return result, err
		}
		root := id
		if id == "" {
			res, err := a.create(ctx, setup)
			if err != nil {
				a.Close()
				return result, err
			}
			id, root = res.SessionID, res.SessionID
		} else {
			obj, err := a.attach(ctx, id)
			if err != nil {
				a.Close()
				return result, err
			}
			root = acp.SessionID(obj.RootID)
			if root != id {
				target.SessionID = string(id)
			}
		}
		req := acp.PromptRequest{SessionID: root, Prompt: []acp.ContentBlock{acp.ContentBlockText{Text: text}}, IdempotencyKey: &key}
		if err := req.Meta.Set(protocol.ACPTargetKey, target); err != nil {
			a.Close()
			return result, err
		}
		res, err := a.Prompt(ctx, req)
		a.Close()
		if err != nil {
			if attempt == 0 && Retryable(err) {
				continue
			}
			return result, err
		}
		result, _, err = res.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
		return result, err
	}
}

func (c *Client) Dispatch(ctx context.Context, r protocol.DispatchRequest) (protocol.Task, error) {
	res, err := c.submit(ctx, "", protocol.ACPSetup{Kind: "task", Agent: r.Agent, Project: r.Project}, r.Prompt, protocol.ACPTarget{})
	if err != nil {
		return protocol.Task{}, err
	}
	if res.Task == nil {
		return protocol.Task{}, errors.New("missing dispatched task")
	}
	return *res.Task, nil
}

func (c *Client) FollowUp(ctx context.Context, id, text string) (protocol.Task, error) {
	return c.sendTask(ctx, id, text, protocol.ModeFollowUp)
}

func (c *Client) Steer(ctx context.Context, id, text string) (protocol.Task, error) {
	return c.sendTask(ctx, id, text, protocol.ModeSteer)
}

func (c *Client) sendTask(ctx context.Context, ref, text string, mode protocol.InputMode) (protocol.Task, error) {
	j, err := c.Task(ctx, ref)
	if err != nil {
		return j, err
	}
	if j.WorkflowID != "" {
		return j, errors.New("only the workflow can send input to this task")
	}
	id := acp.SessionID(protocol.PublicSessionID("task", j.ID))
	out, err := c.submit(ctx, id, protocol.ACPSetup{}, text, protocol.ACPTarget{Mode: mode})
	if err != nil {
		return j, err
	}
	if out.Task != nil {
		return *out.Task, nil
	}
	return c.Task(ctx, j.ID)
}

func (c *Client) stop(ctx context.Context, id acp.SessionID, closeTask bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	a, err := c.DialACP(ctx, ACPHandlers{Name: "solax-cli"})
	if err != nil {
		return err
	}
	defer a.Close()
	obj, err := a.attach(ctx, id)
	if err != nil {
		return err
	}
	if closeTask && obj.RootID == string(id) {
		return a.CloseSession(ctx, id)
	}
	req := acp.CancelSessionNotification{SessionID: id}
	if closeTask {
		_ = req.Meta.Set(protocol.ACPStopTaskKey, true)
	}
	if err := a.peer.Notify(acp.AgentMethodsSessionCancel, req); err != nil {
		return err
	}
	_, err = a.Status(ctx, id)
	return err
}

func (c *Client) CancelTask(ctx context.Context, ref string) (protocol.Task, error) {
	j, err := c.Task(ctx, ref)
	if err != nil {
		return j, err
	}
	if err = c.stop(ctx, acp.SessionID(protocol.PublicSessionID("task", j.ID)), true); err != nil {
		return j, err
	}
	return c.Task(ctx, j.ID)
}

func (c *Client) StartWorkflow(ctx context.Context, r protocol.StartWorkflowRequest) (protocol.Workflow, error) {
	setup := protocol.ACPSetup{Kind: "workflow", WorkflowName: r.Name, Source: r.Source, Resume: r.Resume}
	out, err := c.submit(ctx, "", setup, "Run workflow", protocol.ACPTarget{Args: r.Args, Preview: r.Preview})
	if err != nil {
		return protocol.Workflow{}, err
	}
	if out.Workflow == nil {
		return protocol.Workflow{}, errors.New("missing workflow result")
	}
	return *out.Workflow, nil
}

func (c *Client) run(ctx context.Context, id string) (protocol.Workflow, error) {
	item, err := c.Workflow(ctx, id)
	if err != nil {
		return protocol.Workflow{}, err
	}
	if item.Run == nil {
		return protocol.Workflow{}, fmt.Errorf("missing workflow %q", id)
	}
	return *item.Run, nil
}

func (c *Client) CancelWorkflow(ctx context.Context, id string) (protocol.Workflow, error) {
	if err := c.stop(ctx, acp.SessionID(protocol.PublicSessionID("workflow", id)), false); err != nil {
		return protocol.Workflow{}, err
	}
	w, err := c.run(ctx, id)
	if err == nil && w.State.Active() {
		err = errors.New("workflow is still active")
	}
	return w, err
}

func (c *Client) AnswerWorkflow(ctx context.Context, id string, answer protocol.AnswerRequest) (protocol.Workflow, error) {
	if answer.StepKey == "" {
		return protocol.Workflow{}, errors.New("missing workflow step key")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	session := acp.SessionID(protocol.PublicSessionID("workflow", id))
	ack := make(chan protocol.ACPAnswerResult, 1)
	matched := make(chan struct{}, 1)
	a, err := c.DialACP(ctx, ACPHandlers{
		Name: "solax-cli",
		Form: func(ctx context.Context, req acp.CreateElicitationRequestFormSession) (acp.CreateElicitationResponse, error) {
			key, ok, err := req.Meta.Get[protocol.ACPQuestion](protocol.ACPQuestionKey)
			if err != nil || !ok || req.SessionID != session || key.WorkflowID != id || key.StepKey != answer.StepKey {
				return acp.CreateElicitationResponseCancel{}, nil
			}
			select {
			case matched <- struct{}{}:
			default:
				return acp.CreateElicitationResponseCancel{}, nil
			}
			res := acp.CreateElicitationResponseAccept{Content: map[string]acp.ElicitationContentValue{}}
			for k, v := range map[string]string{"choice": answer.Choice, "text": answer.Text} {
				if v != "" {
					res.Content[k], err = acp.NewElicitationContentValue(v)
					if err != nil {
						return nil, err
					}
				}
			}
			return res, nil
		},
		Answer: func(res protocol.ACPAnswerResult) {
			if res.WorkflowID == id && res.StepKey == answer.StepKey {
				select {
				case ack <- res:
				default:
				}
			}
		},
	})
	if err != nil {
		return protocol.Workflow{}, err
	}
	defer a.Close()
	if _, err = a.attach(ctx, session); err != nil {
		return protocol.Workflow{}, err
	}
	w, err := c.run(ctx, id)
	if err != nil {
		return w, err
	}
	pending := false
	for _, step := range w.Steps {
		if step.Key == answer.StepKey && step.State == protocol.StepPending && step.Question != nil {
			pending = true
			break
		}
	}
	if !pending && len(matched) == 0 {
		return w, fmt.Errorf("step %q is not an open question", answer.StepKey)
	}
	select {
	case out := <-ack:
		if out.Error != "" {
			return w, errors.New(out.Error)
		}
		return c.run(ctx, id)
	case <-a.Done():
		return w, a.Wait()
	case <-ctx.Done():
		return w, ctx.Err()
	}
}
