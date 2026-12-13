package workflowrunner

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestReplayTaskRace(t *testing.T) {
	for _, tc := range []struct {
		state protocol.TaskState
		want  string
	}{
		{protocol.TaskDone, "B"},
		{protocol.TaskFailed, "task B (agent worker) failed: failed"},
		{protocol.TaskCancelled, "task B (agent worker) cancelled: cancelled"},
	} {
		for _, first := range []string{"B", "A"} {
			t.Run(string(tc.state)+"/"+first+"-first", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					runTaskRace(t, tc.state, first, tc.want)
				})
			})
		}
	}
}

func runTaskRace(t *testing.T, bState protocol.TaskState, first, want string) {
	gates := map[string]chan struct{}{"A": make(chan struct{}), "B": make(chan struct{})}
	follow := make(chan workflowrpc.DispatchRequest, 2)
	c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
		switch m.Method {
		case workflowrpc.Dispatch:
			var req workflowrpc.DispatchRequest
			if err := json.Unmarshal(m.Params, &req); err != nil {
				t.Error(err)
			}
			if req.Key == "C" {
				follow <- req
			}
			return workflowrpc.Receipt{TaskID: req.Key, TaskSessionID: "task/" + req.Key}, nil
		case workflowrpc.Await:
			var req workflowrpc.AwaitRequest
			if err := json.Unmarshal(m.Params, &req); err != nil {
				t.Error(err)
			}
			if gate := gates[req.StepKey]; gate != nil {
				select {
				case <-gate:
				case <-ctx.Done():
					return nil, nil
				}
			}
			state := protocol.TaskDone
			if req.StepKey == "B" {
				state = bState
			}
			order := map[string]int64{"A": 2, "B": 1, "C": 3}
			return workflowrpc.AwaitResult{
				Order:   order[req.StepKey],
				Outcome: workflowrpc.TaskOutcome{ID: req.StepKey, Agent: "worker", State: state},
			}, nil
		default:
			t.Errorf("unexpected method %s", m.Method)
			return nil, nil
		}
	})
	c.open(`export async function run(wf) {
  const a = wf.task("worker", "A", {stepKey: "A"}).then(out => out.id);
  const b = wf.task("worker", "B", {stepKey: "B"})
    .then(out => out.id, err => err.message)
    .then(value => Promise.resolve(value));
  const winner = await Promise.race([a, b]);
  return (await wf.task("worker", winner, {stepKey: "C"})).id;
}`)
	c.prompt()
	close(gates[first])
	synctest.Wait()
	if first == "A" {
		if len(follow) != 0 {
			t.Fatal("cached A started C before B")
		}
		close(gates["B"])
	} else {
		if len(follow) != 1 {
			t.Fatal("B did not start C while A was pending")
		}
		close(gates["A"])
	}
	c.result(`"C"`)
	if len(follow) != 1 {
		t.Fatalf("got %d calls to C", len(follow))
	}
	if req := <-follow; req.Prompt != want || req.Seq != 3 {
		t.Fatalf("C = %+v, want %q at seq 3", req, want)
	}
}

func TestRecordedErrorAndUnrecordedValidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		data, err := acp.NewErrorData(jsontext.Value(`{"order":2}`))
		if err != nil {
			t.Fatal(err)
		}
		c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
			switch m.Method {
			case workflowrpc.Dispatch:
				return nil, &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "missing agent", Data: data}
			case workflowrpc.Reply:
				return workflowrpc.Receipt{TaskID: "t", TaskSessionID: "task/t"}, nil
			case workflowrpc.Await:
				return workflowrpc.AwaitResult{Order: 3, Outcome: workflowrpc.TaskOutcome{ID: "t", State: protocol.TaskCancelled}}, nil
			case workflowrpc.Recall:
				return workflowrpc.RecallResult{Order: 4, Object: protocol.Object{ID: "m", Type: "machine"}}, nil
			case workflowrpc.Agents:
				return workflowrpc.AgentsResult{Order: 5, Agents: []workflowrpc.AgentInfo{{Name: "worker"}}}, nil
			case workflowrpc.Sleep:
				var req workflowrpc.SleepRequest
				if err := json.Unmarshal(m.Params, &req); err != nil {
					t.Error(err)
				}
				if req.MS == 0 {
					select {
					case <-gate:
					case <-ctx.Done():
						return nil, nil
					}
					return nil, invalid("invalid input")
				}
				return workflowrpc.SleepResult{Order: 1}, nil
			default:
				t.Errorf("unexpected method %s", m.Method)
				return nil, nil
			}
		})
		c.open(`export async function run(wf) {
  const seen = [];
  await Promise.all([
    wf.agents().then(agents => seen.push(agents[0].name)),
    wf.recall("machine", "m").then(obj => seen.push(obj.id)),
    wf.reply("t", "again", {failOnError: false}).then(out => seen.push(out.state)),
    wf.task("missing", "run").catch(e => seen.push(e.message)),
    wf.sleep(0).catch(async e => {
      seen.push(e.message);
      await wf.sleep(1);
      seen.push("ready");
    })
  ]);
  return seen;
}`)
		c.prompt()
		synctest.Wait()
		close(gate)
		c.result(`["invalid input","ready","missing agent","cancelled","m","worker"]`)
	})
}

func TestCancelWithBufferedResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelled := make(chan struct{})
		c := connect(t, func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
			if m.Method == workflowrpc.Sleep {
				<-ctx.Done()
				close(cancelled)
				return nil, nil
			}
			return workflowrpc.AgentsResult{Order: 2}, nil
		})
		c.open(`export async function run(wf) {
  await Promise.race([wf.agents(), wf.sleep(10)]);
  wf.log("unexpected settlement");
}`)
		c.prompt()
		synctest.Wait()
		if err := c.peer.Notify(acp.AgentMethodsSessionCancel, acp.CancelSessionNotification{SessionID: c.id}); err != nil {
			t.Fatal(err)
		}
		if idle := c.state("idle").(acp.StateUpdateIdle); idle.Value.Tag() != "cancelled" {
			t.Fatalf("got %+v", idle)
		}
		synctest.Wait()
		select {
		case <-cancelled:
		default:
			t.Fatal("pending RPC was not cancelled")
		}
	})
}

func TestInvalidStepOrder(t *testing.T) {
	for _, tc := range []struct {
		name, call, response, want string
	}{
		{"missing", "wf.sleep(1)", `{}`, "order"},
		{"zero", "wf.sleep(1)", `{"order":0}`, "order"},
		{"negative", "wf.sleep(1)", `{"order":-1}`, "order"},
		{"too large", "wf.sleep(1)", `{"order":201}`, "order"},
		{"wrong type", "wf.sleep(1)", `{"order":"1"}`, "order"},
		{"gap", "wf.sleep(1)", `{"order":2}`, "missing settlement order 1"},
		{"duplicate", "Promise.all([wf.sleep(1), wf.sleep(2)])", `{"order":1}`, "duplicate settlement order 1"},
		{"duplicate buffered", "Promise.all([wf.sleep(1), wf.sleep(2)])", `{"order":2}`, "duplicate settlement order 2"},
		{"extra field", "wf.sleep(1)", `{"order":1,"extra":2}`, "extra"},
		{"receipt", `wf.task("a", "b")`, `{"taskId":"a","taskSessionId":"task/a","order":1}`, "order"},
		{"answer", `wf.ask("text")`, `{"action":"accept","content":{"text":"yes"}}`, "answer order"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := connect(t, func(context.Context, acprpc.Message) (any, *acprpc.Error) {
				return jsontext.Value(tc.response), nil
			})
			c.open(fmt.Sprintf("export async function run(wf) { return await %s; }", tc.call))
			c.prompt()
			if tc.name == "answer" {
				c.state("requires_action")
				c.state("running")
			}
			end, ok := c.state("idle").(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateError)
			if !ok || end.Error == nil || !strings.Contains(end.Error.Message, tc.want) {
				t.Fatalf("got %+v, want %q", end.Error, tc.want)
			}
		})
	}
}

func TestInvalidFailureOrder(t *testing.T) {
	for _, raw := range []string{`{"order":0}`, `{"order":null}`, `{"order":"1"}`, `{"order":1,"extra":2}`} {
		data, err := acp.NewErrorData(jsontext.Value(raw))
		if err != nil {
			t.Fatal(err)
		}
		e := &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "invalid", Data: data}
		if _, err := failedStep(e); err == nil || err == e {
			t.Errorf("accepted failure data %s", raw)
		}
	}
}
