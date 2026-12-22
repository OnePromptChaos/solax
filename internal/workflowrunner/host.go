package workflowrunner

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/js"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type taskOpts struct {
	Schema      json.RawMessage `json:"schema"`
	Project     string          `json:"project"`
	Phase       string          `json:"phase"`
	Label       string          `json:"label"`
	Loop        string          `json:"loop"`
	Round       int             `json:"round"`
	MaxRounds   int             `json:"maxRounds"`
	StepKey     string          `json:"stepKey"`
	FailOnError *bool           `json:"failOnError"`
}

func (s *session) host(ctx context.Context) js.Host {
	h := js.Host{"log": js.Func(func(c js.Call) (any, error) { return s.log(ctx, c) })}
	for _, kind := range []string{"bots", "recall", "task", "reply", "ask", "sleep"} {
		h[kind] = js.AsyncFunc(func(ctx context.Context, c js.Call) (any, error) {
			v, err := s.step(ctx, kind, c)
			if e, ok := errors.AsType[*acprpc.Error](err); ok && !e.Data.IsZero() {
				return failedStep(e)
			}
			return v, err
		})
	}
	return h
}

func ordered(order int64, value any, err error) (any, error) {
	if order < 1 || order > workflowrpc.MaxSteps {
		return nil, fmt.Errorf("missing or invalid workflow step order %d", order)
	}
	return js.OrderedResult{Order: order, Value: value}, err
}

func failedStep(e *acprpc.Error) (any, error) {
	raw := e.Data.RawJSON()
	var fields map[string]jsontext.Value
	if jsonv2.Unmarshal(raw, &fields) != nil || fields["order"] == nil {
		return nil, e
	}
	var failure workflowrpc.Failure
	if err := jsonv2.Unmarshal(raw, &failure, jsonv2.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("invalid workflow failure: %w", err)
	}
	return ordered(failure.Order, nil, e)
}

func (s *session) call(ctx context.Context, method string, params, result any) error {
	var raw jsontext.Value
	if err := s.agent.peer.Call(ctx, method, params, &raw); err != nil {
		return err
	}
	return jsonv2.Unmarshal(raw, result, jsonv2.RejectUnknownMembers(true))
}

func (s *session) step(ctx context.Context, kind string, c js.Call) (any, error) {
	if c.Seq > workflowrpc.MaxSteps {
		return nil, fmt.Errorf("the workflow has more than %d steps", workflowrpc.MaxSteps)
	}
	var opts taskOpts
	var ident string
	var n int
	offset := len(c.Args) - 3
	if offset < 0 {
		return nil, fmt.Errorf("missing %s step arguments", kind)
	}
	if err := args(c.Args[offset:], &opts, &ident, &n); err != nil {
		return nil, err
	}
	st := workflowrpc.Step{Key: opts.StepKey, Seq: c.Seq, Phase: opts.Phase, Label: opts.Label}
	if st.Key == "" {
		st.Key = fmt.Sprintf("%s_%s_%d", kind, workflowrpc.Fingerprint(kind, ident)[:12], n)
	}
	if opts.Loop != "" {
		st.Loop, st.Round, st.MaxRounds = opts.Loop, max(opts.Round, 1), max(opts.MaxRounds, 0)
	}

	if !s.beginStep(ctx, kind) {
		return nil, context.Canceled
	}
	defer s.endStep(ctx, kind)

	id := string(s.id)
	input := c.Args[:offset]
	switch kind {
	case "task", "reply":
		var target json.RawMessage
		var text string
		if err := args(input, &target, &text); err != nil {
			return nil, err
		}
		return s.task(ctx, st, kind, target, text, opts)
	case "ask":
		var prompt string
		var choices []string
		if err := args(input, &prompt, &choices); err != nil {
			return nil, err
		}
		return s.ask(ctx, st, prompt, choices)
	case "bots":
		req := workflowrpc.BotsRequest{Step: st, SessionID: id}
		var res workflowrpc.BotsResult
		if err := s.call(ctx, workflowrpc.Bots, req, &res); err != nil {
			return nil, err
		}
		if res.Bots == nil {
			return nil, errors.New("missing bots")
		}
		return ordered(res.Order, res.Bots, nil)
	case "recall":
		req := workflowrpc.RecallRequest{Step: st, SessionID: id}
		if err := args(input, &req.Type, &req.ID); err != nil {
			return nil, err
		}
		var res workflowrpc.RecallResult
		if err := s.call(ctx, workflowrpc.Recall, req, &res); err != nil {
			return nil, err
		}
		if res.Object.ID != req.ID || res.Object.Type != req.Type {
			return nil, errors.New("invalid recalled object")
		}
		return ordered(res.Order, res.Object, nil)
	case "sleep":
		req := workflowrpc.SleepRequest{Step: st, SessionID: id}
		if err := args(input, &req.MS); err != nil {
			return nil, err
		}
		req.MS = max(req.MS, 0)
		var res workflowrpc.SleepResult
		if err := s.call(ctx, workflowrpc.Sleep, req, &res); err != nil {
			return nil, err
		}
		return ordered(res.Order, nil, nil)
	default:
		return nil, fmt.Errorf("unknown step %q", kind)
	}
}

func (s *session) task(ctx context.Context, st workflowrpc.Step, kind string, target json.RawMessage, text string, opts taskOpts) (any, error) {
	var receipt workflowrpc.Receipt
	var taskID string
	var err error
	if kind == "reply" {
		if err := jsonv2.Unmarshal(target, &taskID); err != nil {
			return nil, err
		}
		req := workflowrpc.ReplyRequest{Step: st, SessionID: string(s.id), TaskID: taskID, Text: text, Schema: opts.Schema}
		err = s.call(ctx, workflowrpc.Reply, req, &receipt)
	} else {
		var t struct {
			Bot     string        `json:"bot"`
			Machine string        `json:"machine"`
			Runtime protocol.Kind `json:"runtime"`
		}
		if jsontext.Value(target).Kind() == '"' {
			err = jsonv2.Unmarshal(target, &t.Bot)
		} else {
			err = jsonv2.Unmarshal(target, &t, jsonv2.RejectUnknownMembers(true))
		}
		if err != nil {
			return nil, fmt.Errorf("invalid task target: %w", err)
		}
		req := workflowrpc.DispatchRequest{
			Step: st, SessionID: string(s.id), Bot: t.Bot, Machine: t.Machine, Runtime: t.Runtime, Prompt: text, Project: opts.Project, Schema: opts.Schema,
		}
		err = s.call(ctx, workflowrpc.Dispatch, req, &receipt)
	}
	if err != nil {
		return nil, err
	}
	if receipt.TaskID == "" || receipt.TaskSessionID == "" || kind == "reply" && receipt.TaskID != taskID {
		return nil, fmt.Errorf("step %q: invalid task receipt", st.Key)
	}

	req := workflowrpc.AwaitRequest{SessionID: string(s.id), StepKey: st.Key}
	var res workflowrpc.AwaitResult
	if err := s.call(ctx, workflowrpc.Await, req, &res); err != nil {
		return nil, err
	}
	out := res.Outcome
	if out.ID != receipt.TaskID || !out.State.Terminal() {
		return nil, fmt.Errorf("step %q: invalid task outcome", st.Key)
	}
	if out.State != protocol.TaskDone && (opts.FailOnError == nil || *opts.FailOnError) {
		msg := out.Error
		if msg == "" {
			msg = string(out.State)
		}
		label := out.Bot
		if label == "" {
			label = string(out.Runtime)
		}
		return ordered(res.Order, nil, fmt.Errorf("task %s (%s) %s: %s", out.ID, label, out.State, msg))
	}
	return ordered(res.Order, out, nil)
}

func (s *session) ask(ctx context.Context, st workflowrpc.Step, prompt string, choices []string) (any, error) {
	req := protocol.WorkflowQuestion{Prompt: prompt, Options: choices}.Form(s.id)
	if err := req.Meta.Set(workflowrpc.StepKey, st); err != nil {
		return nil, err
	}
	var raw jsontext.Value
	if err := s.agent.peer.Call(ctx, acp.ClientMethodsElicitationCreate, req, &raw); err != nil {
		return nil, err
	}
	res, err := acp.Decode[acp.CreateElicitationResponse](raw)
	if err != nil {
		return nil, err
	}
	accepted, ok := res.(acp.CreateElicitationResponseAccept)
	if !ok {
		return nil, errors.New("the question was not answered")
	}
	order, ok, err := accepted.Meta.Get[int64](workflowrpc.OrderKey)
	if err != nil || !ok {
		return nil, errors.New("missing or invalid workflow answer order")
	}
	answer := map[string]string{"choice": "", "text": ""}
	for field := range answer {
		v, ok := accepted.Content[field]
		if !ok {
			continue
		}
		answer[field], err = v.As[string]()
		if err != nil {
			return nil, err
		}
	}
	if len(choices) > 0 {
		if _, ok := accepted.Content["choice"]; !ok || !slices.Contains(choices, answer["choice"]) {
			return nil, errors.New("invalid choice")
		}
	} else if answer["choice"] != "" || strings.TrimSpace(answer["text"]) == "" {
		return nil, errors.New("expected a text answer")
	}
	return ordered(order, answer, nil)
}

func (s *session) log(ctx context.Context, c js.Call) (any, error) {
	var text string
	var log workflowrpc.Log
	if err := args(c.Args, &text, &log); err != nil {
		return nil, err
	}
	log.Text, log.Seq = text, c.Seq
	notice := acp.SessionUpdateNotice{Severity: acp.NoticeSeverityInfo, Title: "Workflow log", Description: &text}
	if err := notice.Meta.Set(workflowrpc.LogKey, log); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() == nil && !s.stopping {
		s.update(notice)
	}
	return nil, nil
}

func args(raw []json.RawMessage, dst ...any) error {
	for i, p := range dst {
		if i >= len(raw) || string(raw[i]) == "null" {
			continue
		}
		if err := json.Unmarshal(raw[i], p); err != nil {
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	return nil
}
