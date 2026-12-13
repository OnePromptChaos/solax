package workflowrunner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type client struct {
	t       *testing.T
	ctx     context.Context
	peer    *acprpc.Peer
	id      acp.SessionID
	updates chan acp.UpdateSessionNotification
}

func connect(t *testing.T, handle func(context.Context, acprpc.Message) (any, *acprpc.Error)) *client {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	left, right := net.Pipe()
	c := &client{t: t, ctx: ctx, peer: acprpc.NewPeer(left, left), updates: make(chan acp.UpdateSessionNotification, 64)}
	var done sync.WaitGroup
	done.Go(func() {
		defer right.Close()
		_ = Serve(ctx, right, right)
	})
	done.Go(func() {
		_ = c.peer.Serve(ctx, handle, func(m acprpc.Message) error {
			if m.Method != acp.ClientMethodsSessionUpdate {
				return fmt.Errorf("unexpected notification %q", m.Method)
			}
			n, err := acp.Decode[acp.UpdateSessionNotification](m.Params)
			if err != nil {
				return err
			}
			select {
			case c.updates <- n:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	})
	t.Cleanup(func() {
		cancel()
		left.Close()
		done.Wait()
	})
	return c
}

func (c *client) call(method string, params, result any) {
	c.t.Helper()
	if err := c.peer.Call(c.ctx, method, params, result); err != nil {
		c.t.Fatalf("%s: %v", method, err)
	}
}

func (c *client) reject(method string, params any, code acp.ErrorCode, want string) {
	c.t.Helper()
	err := c.peer.Call(c.ctx, method, params, nil)
	var rpcErr *acprpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != code || !strings.Contains(rpcErr.Message, want) {
		c.t.Fatalf("%s: got %v, want %d with %q", method, err, code, want)
	}
}

func (c *client) update(tag string) acp.SessionUpdate {
	c.t.Helper()
	select {
	case n := <-c.updates:
		if n.SessionID != c.id || n.Update.Tag() != tag {
			c.t.Fatalf("got %+v, want %s for session %s", n, tag, c.id)
		}
		return n.Update
	case <-c.ctx.Done():
		c.t.Fatalf("waiting for %s: %v", tag, c.ctx.Err())
		return nil
	}
}

func (c *client) state(tag string) acp.StateUpdate {
	c.t.Helper()
	state := c.update("state_update").(acp.SessionUpdateStateUpdate).Value
	if state.Tag() != tag {
		c.t.Fatalf("got %+v, want %s", state, tag)
	}
	return state
}

func initializeRequest(t *testing.T) acp.InitializeRequest {
	t.Helper()
	req := acp.InitializeRequest{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "test", Version: "dev"},
		Capabilities:    &acp.ClientCapabilities{Elicitation: &acp.ElicitationCapabilities{Form: &acp.ElicitationFormCapabilities{}}},
	}
	ext := workflowrpc.Capabilities{Version: workflowrpc.Version, Methods: workflowrpc.Methods}
	if err := req.Capabilities.Meta.Set(workflowrpc.WorkflowKey, ext); err != nil {
		t.Fatal(err)
	}
	return req
}

func sessionRequest(t *testing.T, p workflowrpc.Program) acp.NewSessionRequest {
	t.Helper()
	req := acp.NewSessionRequest{Cwd: "/runner"}
	if err := req.Meta.Set(workflowrpc.WorkflowKey, p); err != nil {
		t.Fatal(err)
	}
	return req
}

func (c *client) open(source string) {
	c.t.Helper()
	c.call(acp.AgentMethodsInitialize, initializeRequest(c.t), nil)
	req := sessionRequest(c.t, workflowrpc.Program{RunID: "run", Source: source, Args: []byte("null"), Deadline: time.Now().UTC().Add(time.Minute)})
	var res acp.NewSessionResponse
	c.call(acp.AgentMethodsSessionNew, req, &res)
	c.id = res.SessionID
}

func (c *client) prompt() acp.PromptRequest {
	c.t.Helper()
	req := protocol.Prompt("Start the workflow.", "start")
	req.SessionID = c.id
	var res acp.PromptResponse
	c.call(acp.AgentMethodsSessionPrompt, req, &res)
	msg := c.update("user_message").(acp.SessionUpdateUserMessage)
	if res.MessageID != "start" || msg.MessageID != res.MessageID {
		c.t.Fatalf("prompt response %+v, message %+v", res, msg)
	}
	c.state("running")
	return req
}

func TestInitializeRequiresWorkflow(t *testing.T) {
	c := connect(t, nil)
	c.reject(acp.AgentMethodsSessionList, nil, acp.ErrorCodeInvalidRequest, "initialize")
	req := initializeRequest(t)
	req.ProtocolVersion = 1
	c.reject(acp.AgentMethodsInitialize, req, acp.ErrorCodeValue32022, "version")
	req = initializeRequest(t)
	req.Capabilities.Elicitation.Form = nil
	c.reject(acp.AgentMethodsInitialize, req, acp.ErrorCodeInvalidParams, "form")
	req = initializeRequest(t)
	req.Capabilities.Meta = nil
	c.reject(acp.AgentMethodsInitialize, req, acp.ErrorCodeInvalidParams, workflowrpc.WorkflowKey)
	if err := req.Capabilities.Meta.Set(workflowrpc.WorkflowKey, workflowrpc.Capabilities{Version: 1, Methods: workflowrpc.Methods}); err != nil {
		t.Fatal(err)
	}
	c.reject(acp.AgentMethodsInitialize, req, acp.ErrorCodeInvalidParams, "incompatible")
	if err := req.Capabilities.Meta.Set(workflowrpc.WorkflowKey, workflowrpc.Capabilities{Version: workflowrpc.Version}); err != nil {
		t.Fatal(err)
	}
	c.reject(acp.AgentMethodsInitialize, req, acp.ErrorCodeInvalidParams, workflowrpc.Dispatch)
	var result acp.InitializeResponse
	c.call(acp.AgentMethodsInitialize, initializeRequest(t), &result)
	ext, ok, err := result.Capabilities.Meta.Get[workflowrpc.Capabilities](workflowrpc.WorkflowKey)
	if err != nil || !ok || ext.Version != workflowrpc.Version || result.Capabilities.Session.Status == nil {
		t.Fatalf("capabilities = %+v, %v", result.Capabilities, err)
	}
	c.reject(acp.AgentMethodsInitialize, req, acp.ErrorCodeInvalidRequest, "initialized")
	c.reject("unknown", nil, acp.ErrorCodeMethodNotFound, "")
}

func TestCheckOnly(t *testing.T) {
	c := connect(t, nil)
	c.call(acp.AgentMethodsInitialize, initializeRequest(t), nil)
	for source, want := range map[string]string{
		"export const x = ;":                           "script.ts:1",
		"export const meta = 42":                       "meta:",
		"export const x = Date.now()":                  "not allowed",
		"import { x } from 'x'; export const meta = x": "imports are not allowed",
	} {
		req := sessionRequest(t, workflowrpc.Program{Source: source})
		c.reject(acp.AgentMethodsSessionNew, req, acp.ErrorCodeInvalidParams, want)
	}
	req := sessionRequest(t, workflowrpc.Program{Source: `
export const meta = {name: "verify", description: "Check", phases: [{title: "Build"}]};
export async function run(wf) { return await wf.agents(); }`})
	var res acp.NewSessionResponse
	c.call(acp.AgentMethodsSessionNew, req, &res)
	meta, ok, err := res.Meta.Get[protocol.WorkflowMeta](workflowrpc.WorkflowKey)
	if !ok || err != nil || meta.Name != "verify" || len(meta.Phases) != 1 || meta.Phases[0].Title != "Build" {
		t.Fatalf("meta = %+v, %v", meta, err)
	}
	prompt := protocol.Prompt("check", "check")
	prompt.SessionID = res.SessionID
	c.reject(acp.AgentMethodsSessionPrompt, prompt, acp.ErrorCodeInvalidParams, "check")
	c.call(acp.AgentMethodsSessionClose, acp.CloseSessionRequest{SessionID: res.SessionID}, nil)
}

func TestSessionLifecycle(t *testing.T) {
	c := connect(t, nil)
	c.open(`export async function run(wf) { wf.log("one"); return null; }`)
	var list acp.ListSessionsResponse
	c.call(acp.AgentMethodsSessionList, nil, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].SessionID != c.id || list.Sessions[0].Cwd != "/runner" {
		t.Fatalf("sessions = %+v", list)
	}
	c.reject(acp.AgentMethodsSessionNew, nil, acprpc.AgentBusy, "already")
	status := acp.SessionStatusRequest{SessionID: c.id}
	var snapshot acp.SessionStatusResponse
	c.call(acp.AgentMethodsSessionStatus, status, &snapshot)
	if snapshot.Status != acp.SessionStatusOpen || snapshot.State.Tag() != "idle" {
		t.Fatalf("status = %+v", snapshot)
	}
	req := c.prompt()
	c.update("notice")
	c.result("null")
	var ack acp.PromptResponse
	c.call(acp.AgentMethodsSessionPrompt, req, &ack)
	if ack.MessageID != "start" {
		t.Fatalf("duplicate prompt: %+v", ack)
	}
	req.IdempotencyKey = new(acp.IdempotencyKey("again"))
	c.reject(acp.AgentMethodsSessionPrompt, req, acp.ErrorCodeInvalidParams, "already started")
	resume := acp.ResumeSessionRequest{SessionID: c.id, Cwd: "/runner"}
	c.call(acp.AgentMethodsSessionResume, resume, nil)
	c.state("idle")
	resume.ReplayFrom = acp.ReplayFromStart{}
	c.call(acp.AgentMethodsSessionResume, resume, nil)
	if got := c.update("user_message").(acp.SessionUpdateUserMessage); got.MessageID != ack.MessageID {
		t.Fatalf("replay = %+v", got)
	}
	c.update("replay_complete")
	c.state("idle")
	c.call(acp.AgentMethodsSessionClose, acp.CloseSessionRequest{SessionID: c.id}, nil)
	c.reject(acp.AgentMethodsSessionStatus, status, acp.ErrorCodeResourceNotFound, "")
	c.call(acp.AgentMethodsSessionList, nil, &list)
	if len(list.Sessions) != 0 {
		t.Fatal("listed a closed session")
	}
}

func TestCancelBlockedWait(t *testing.T) {
	for _, method := range []string{acp.AgentMethodsSessionCancel, acp.AgentMethodsSessionClose} {
		t.Run(method, func(t *testing.T) {
			waiting, stopped := make(chan struct{}), make(chan struct{})
			c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
				switch m.Method {
				case workflowrpc.Dispatch:
					return workflowrpc.Receipt{TaskID: "task", TaskSessionID: "task/task"}, nil
				case workflowrpc.Await:
					close(waiting)
					<-ctx.Done()
					close(stopped)
					return nil, nil
				default:
					t.Errorf("unexpected method %s", m.Method)
					return nil, nil
				}
			})
			c.open(`export async function run(wf) {
  try { return await wf.task("agent", "work"); } finally { wf.log("late"); }
}`)
			c.prompt()
			select {
			case <-waiting:
			case <-c.ctx.Done():
				t.Fatal("the runner did not await the task")
			}
			var status acp.SessionStatusResponse
			c.call(acp.AgentMethodsSessionStatus, acp.SessionStatusRequest{SessionID: c.id}, &status)
			if status.State.Tag() != "running" {
				t.Fatalf("status = %+v", status)
			}
			if method == acp.AgentMethodsSessionCancel {
				if err := c.peer.Notify(method, acp.CancelSessionNotification{SessionID: c.id}); err != nil {
					t.Fatal(err)
				}
			} else {
				c.call(method, acp.CloseSessionRequest{SessionID: c.id}, nil)
			}
			if idle := c.state("idle").(acp.StateUpdateIdle); idle.Value.Tag() != "cancelled" {
				t.Fatalf("got %+v", idle)
			}
			select {
			case <-stopped:
			case <-c.ctx.Done():
				t.Fatal("the wait was not cancelled")
			}
		})
	}
}
