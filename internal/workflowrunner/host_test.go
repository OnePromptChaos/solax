package workflowrunner

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *client) result(want string) {
	c.t.Helper()
	idle := c.state("idle").(acp.StateUpdateIdle)
	res, ok := idle.Value.(acp.IdleStateUpdateEndTurn)
	if !ok || string(res.Meta[workflowrpc.ResultKey]) != want {
		c.t.Fatalf("result %+v, want %s", idle.Value, want)
	}
}

func TestTaskKeysAndProgress(t *testing.T) {
	var order atomic.Int64
	c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
		switch m.Method {
		case workflowrpc.Dispatch:
			var req workflowrpc.DispatchRequest
			if err := json.Unmarshal(m.Params, &req); err != nil {
				t.Error(err)
			}
			want := fmt.Sprintf("task_057f2eee0730_%d", req.Seq)
			if req.Bot != "coder" || req.Key != want || req.Project != "repo" || req.Phase != "Test" || req.Loop != "fix" || req.Round != 2 || req.MaxRounds != 3 {
				t.Errorf("dispatch = %+v, want key %s and progress", req, want)
			}
			return workflowrpc.Receipt{TaskID: req.Key, TaskSessionID: "task/" + req.Key}, nil
		case workflowrpc.Await:
			var req workflowrpc.AwaitRequest
			if err := json.Unmarshal(m.Params, &req); err != nil {
				t.Error(err)
			}
			return workflowrpc.AwaitResult{Order: order.Add(1), Outcome: workflowrpc.TaskOutcome{
				ID: req.StepKey, SessionID: "task/" + req.StepKey, Bot: "coder", State: protocol.TaskFailed, Error: "bad",
			}}, nil
		default:
			t.Errorf("unexpected method %s", m.Method)
			return nil, nil
		}
	})
	c.open(`export async function run(wf) {
  wf.phase("Test");
  wf.round("fix", 2, 3);
  const first = await wf.task("coder", "run", {project: "repo", failOnError: false});
  try { await wf.task({ bot: "coder" }, "run", {project: "repo"}); }
  catch (e) { return [first.id, first.state, e.message]; }
}`)
	c.prompt()
	for _, want := range []workflowrpc.Log{
		{Seq: 1, Text: "phase: Test", Phase: "Test"},
		{Seq: 2, Text: "round: fix 2/3", Loop: "fix", Round: 2, MaxRounds: 3},
	} {
		notice := c.update("notice").(acp.SessionUpdateNotice)
		got, ok, err := notice.Meta.Get[workflowrpc.Log](workflowrpc.LogKey)
		if !ok || err != nil || got != want {
			t.Fatalf("log = %+v, %v, want %+v", got, err, want)
		}
	}
	c.result(`["task_057f2eee0730_1","failed","task task_057f2eee0730_2 (coder) failed: bad"]`)
}

func TestAskForms(t *testing.T) {
	c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
		form, err := acp.Decode[acp.CreateElicitationRequest](m.Params)
		if err != nil || m.Method != acp.ClientMethodsElicitationCreate {
			t.Errorf("form = %s, %v", m.Params, err)
			return nil, nil
		}
		req, err := form.As[acp.CreateElicitationRequestFormSession]()
		if err != nil {
			t.Error(err)
			return nil, nil
		}
		step, ok, err := req.Meta.Get[workflowrpc.Step](workflowrpc.StepKey)
		if !ok || err != nil || !strings.HasPrefix(step.Key, "ask_") {
			t.Errorf("step = %+v, %v", step, err)
		}
		schema := req.RequestedSchema
		choice, present := schema.Properties["choice"].(acp.ElicitationPropertySchemaString)
		field, value := "text", "today"
		if step.Seq == 1 {
			if !present || !slices.Equal(choice.Enum, []string{"yes", "no"}) {
				t.Errorf("form choices = %+v", choice)
			}
			field, value = "choice", "yes"
		} else if present || step.Seq != 2 {
			t.Errorf("expected a text question, got %+v", req)
		}
		if schema.Properties["text"].Tag() != "string" || !slices.Equal(schema.Required, []string{field}) {
			t.Errorf("schema = %+v", schema)
		}
		v, err := acp.NewElicitationContentValue(value)
		if err != nil {
			t.Error(err)
		}
		res := acp.CreateElicitationResponseAccept{Content: map[string]acp.ElicitationContentValue{field: v}}
		if err := res.Meta.Set(workflowrpc.OrderKey, step.Seq); err != nil {
			t.Error(err)
		}
		return res, nil
	})
	c.open(`export async function run(wf) {
  const a = await wf.ask("Publish?", ["yes", "no"]);
  const b = await wf.ask("When?");
  return [a.choice, a.text, b.choice, b.text];
}`)
	c.prompt()
	for range 2 {
		c.state("requires_action")
		c.state("running")
	}
	c.result(`["yes","","","today"]`)
}

func TestStepLimit(t *testing.T) {
	c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
		var req workflowrpc.SleepRequest
		if err := json.Unmarshal(m.Params, &req); err != nil || m.Method != workflowrpc.Sleep || req.MS != 0 || req.Seq > workflowrpc.MaxSteps {
			t.Errorf("unexpected call %s %s, %v", m.Method, m.Params, err)
		}
		return workflowrpc.SleepResult{Order: int64(req.Seq)}, nil
	})
	c.open(`export async function run(wf) {
  for (let i = 0; i < 201; i++) await wf.sleep(-1);
}`)
	c.prompt()
	end, ok := c.state("idle").(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateError)
	if !ok || end.Error == nil || !strings.Contains(end.Error.Message, "more than 200 steps") {
		t.Fatalf("want step limit, got %+v", end.Error)
	}
}

func TestExecutionFailures(t *testing.T) {
	for _, tc := range []struct {
		source, want string
		deadline     time.Time
	}{
		{"export async function run() {\n  throw new Error('stop');\n}", "script.ts:2", time.Now().UTC().Add(time.Minute)},
		{"export const other = true", "must export", time.Now().UTC().Add(time.Minute)},
		{"export async function run(wf) { return await wf.bots(); }", "deadline", time.Now().UTC().Add(-time.Second)},
	} {
		t.Run(tc.want, func(t *testing.T) {
			c := connect(t, nil)
			c.call(acp.AgentMethodsInitialize, initializeRequest(t), nil)
			var res acp.NewSessionResponse
			req := sessionRequest(t, workflowrpc.Program{RunID: "run", Source: tc.source, Deadline: tc.deadline})
			c.call(acp.AgentMethodsSessionNew, req, &res)
			c.id = res.SessionID
			c.prompt()
			end, ok := c.state("idle").(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateError)
			if !ok || end.Error == nil || !strings.Contains(end.Error.Message, tc.want) {
				t.Fatalf("got %+v, want %s", end.Error, tc.want)
			}
		})
	}
}

func TestDirectTaskKeys(t *testing.T) {
	var order atomic.Int64
	c := connect(t, func(_ context.Context, m acprpc.Message) (any, *acprpc.Error) {
		switch m.Method {
		case workflowrpc.Dispatch:
			var req workflowrpc.DispatchRequest
			if err := json.Unmarshal(m.Params, &req); err != nil {
				t.Error(err)
			}
			if req.Bot != "" || req.Runtime != "claude" || req.Machine == "" {
				t.Errorf("dispatch = %+v", req)
			}
			return workflowrpc.Receipt{TaskID: req.Key, TaskSessionID: "task/" + req.Key}, nil
		case workflowrpc.Await:
			var req workflowrpc.AwaitRequest
			if err := json.Unmarshal(m.Params, &req); err != nil {
				t.Error(err)
			}
			return workflowrpc.AwaitResult{Order: order.Add(1), Outcome: workflowrpc.TaskOutcome{
				ID: req.StepKey, SessionID: "task/" + req.StepKey, TargetKind: protocol.TargetDirect, Runtime: "claude", State: protocol.TaskDone,
			}}, nil
		default:
			t.Errorf("unexpected method %s", m.Method)
			return nil, nil
		}
	})
	c.open(`export async function run(wf) {
  const a = await wf.task({ machine: "mac", runtime: "claude" }, "run");
  const b = await wf.task({ runtime: "claude", machine: "mac" }, "run");
  const c = await wf.task({ runtime: "claude", machine: "dev" }, "run");
  return [a.id.slice(0, -1) === b.id.slice(0, -1), b.id.endsWith("_2"),
          a.id !== c.id, c.id.endsWith("_1"), a.targetKind, b.runtime];
}`)
	c.prompt()
	c.result(`[true,true,true,true,"direct","claude"]`)
}
