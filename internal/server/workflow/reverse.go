package workflow

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (rn *run) reverse(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
	if m.Method != acp.ClientMethodsElicitationCreate && !slices.Contains(workflowrpc.Methods, m.Method) {
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
	}
	var scope struct {
		SessionID string   `json:"sessionId"`
		MS        *float64 `json:"ms"`
	}
	if err := json.Unmarshal(m.Params, &scope); err != nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
	}
	if scope.SessionID == "" || rn.sessionID() != scope.SessionID {
		data, _ := acp.NewErrorData(acp.SessionNotFoundErrorData{SessionID: acp.SessionID(scope.SessionID)})
		return nil, &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "Session not found", Data: data}
	}
	if m.Method == workflowrpc.Sleep && (scope.MS == nil || *scope.MS < 0) {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Expected a nonnegative number for ms"}
	}
	out, err := rn.operation(ctx, m)
	if ctx.Err() != nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Request cancelled"}
	}
	if failure, ok := errors.AsType[*stepFailure](err); ok {
		order, releaseErr := rn.release(ctx, failure.key)
		if releaseErr == nil {
			raw, _ := json.Marshal(workflowrpc.Failure{Order: order})
			data, _ := acp.NewErrorData(jsontext.Value(raw))
			return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: failure.message, Data: data}
		}
		err = releaseErr
	}
	if err != nil {
		if errors.Is(err, service.ErrStaleExecution) || errors.Is(err, service.ErrStepDiverged) || errors.Is(err, service.ErrWorkflowTimeout) {
			rn.cancel(err)
		}
		code := acp.ErrorCodeInternalError
		switch {
		case errors.Is(err, errs.ErrInvalid), errors.Is(err, errs.ErrConflict), errors.Is(err, errs.ErrForbidden):
			code = acp.ErrorCodeInvalidParams
		case errors.Is(err, errs.ErrNotFound):
			code = acp.ErrorCodeResourceNotFound
		}
		return nil, &acprpc.Error{Code: code, Message: err.Error()}
	}
	return out, nil
}

func (rn *run) release(ctx context.Context, key string) (int64, error) {
	order, err := service.ReleaseStep(ctx, rn.w.Generation, rn.id, key)
	if err != nil && ctx.Err() == nil {
		rn.cancel(fmt.Errorf("workflow %s: release step %q: %w", rn.id, key, err))
	}
	return order, err
}

func (rn *run) operation(ctx context.Context, m acprpc.Message) (any, error) {
	decode := func(v any) error {
		if err := json.Unmarshal(m.Params, v, json.RejectUnknownMembers(true)); err != nil {
			return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
		}
		return nil
	}
	switch m.Method {
	case workflowrpc.Dispatch:
		var p workflowrpc.DispatchRequest
		if err := decode(&p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Agent) == "" || strings.TrimSpace(p.Prompt) == "" {
			return nil, fmt.Errorf("%w: expected agent and prompt", errs.ErrInvalid)
		}
		return rn.startTask(ctx, p.Step, "task", service.TaskCall{Agent: p.Agent, Project: p.Project, Text: p.Prompt, Schema: p.Schema})
	case workflowrpc.Reply:
		var p workflowrpc.ReplyRequest
		if err := decode(&p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.TaskID) == "" || strings.TrimSpace(p.Text) == "" {
			return nil, fmt.Errorf("%w: expected taskId and text", errs.ErrInvalid)
		}
		return rn.startTask(ctx, p.Step, "reply", service.TaskCall{TaskID: p.TaskID, Text: p.Text, Schema: p.Schema})
	case workflowrpc.Await:
		var p workflowrpc.AwaitRequest
		if err := decode(&p); err != nil {
			return nil, err
		}
		return rn.awaitTask(ctx, p.StepKey)
	case workflowrpc.Agents:
		var p workflowrpc.AgentsRequest
		if err := decode(&p); err != nil {
			return nil, err
		}
		var result workflowrpc.AgentsResult
		err := rn.readStep(ctx, p.Step, "agents", nil, &result.Agents, func() (any, error) {
			views, err := service.Agents(ctx, service.WorkflowActor(rn.w))
			if err != nil {
				return nil, err
			}
			agents := []workflowrpc.AgentInfo{}
			for _, v := range views {
				if v.Role != model.RoleSuper {
					agents = append(agents, workflowrpc.AgentInfo{
						ID: v.ID, Name: v.Name, MachineID: v.MachineID, Machine: v.MachineName,
						Runtime: string(v.Runtime), Online: v.Online, Description: v.Description,
					})
				}
			}
			return agents, nil
		})
		if err == nil {
			result.Order, err = rn.release(ctx, p.Key)
		}
		return result, err
	case workflowrpc.Recall:
		var p workflowrpc.RecallRequest
		if err := decode(&p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Type) == "" || strings.TrimSpace(p.ID) == "" {
			return nil, fmt.Errorf("%w: expected type and id", errs.ErrInvalid)
		}
		var result workflowrpc.RecallResult
		err := rn.readStep(ctx, p.Step, "recall", []any{p.Type, p.ID}, &result.Object, func() (any, error) {
			return service.Recall(ctx, service.WorkflowActor(rn.w), p.Type, p.ID)
		})
		if err == nil {
			result.Order, err = rn.release(ctx, p.Key)
		}
		return result, err
	case workflowrpc.Sleep:
		var p workflowrpc.SleepRequest
		if err := decode(&p); err != nil {
			return nil, err
		}
		if err := rn.sleepStep(ctx, p); err != nil {
			return nil, err
		}
		order, err := rn.release(ctx, p.Key)
		return workflowrpc.SleepResult{Order: order}, err
	case acp.ClientMethodsElicitationCreate:
		var p acp.CreateElicitationRequestFormSession
		if err := decode(&p); err != nil {
			return nil, err
		}
		return rn.askStep(ctx, p)
	}
	return nil, errs.ErrInvalid
}

func stepDigest(kind string, args ...any) string {
	b, _ := json.Marshal(args)
	return workflowrpc.Fingerprint(kind, string(b))
}

func (rn *run) claim(ctx context.Context, step workflowrpc.Step, kind, digest string, create func(model.WorkflowStep) error) (model.WorkflowStep, error) {
	if strings.TrimSpace(step.Key) == "" || step.Seq < 1 {
		return model.WorkflowStep{}, fmt.Errorf("%w: expected a stepKey and a positive seq", errs.ErrInvalid)
	}
	st, err := model.Read.GetStep(ctx, rn.id, step.Key)
	if errors.Is(err, sql.ErrNoRows) {
		want := model.WorkflowStep{
			WorkflowID: rn.id, Key: step.Key, Seq: step.Seq, Kind: kind, Fingerprint: digest,
			Phase: step.Phase, Label: step.Label,
		}
		if step.Loop != "" {
			want.Loop, want.Round, want.MaxRounds = step.Loop, max(step.Round, 1), max(step.MaxRounds, 0)
		}
		err = create(want)
		if errors.Is(err, service.ErrStaleExecution) || errors.Is(err, service.ErrStepDiverged) {
			return st, err
		}
		if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) || errors.Is(err, errs.ErrConflict) {
			msg, _ := json.Marshal(err.Error())
			want.State, want.OutputJSON = model.StepFailed, string(msg)
			err = service.RecordStep(ctx, rn.w.Generation, want)
		}
		if err != nil && !errors.Is(err, errs.ErrConflict) {
			return st, err
		}
		createErr := err
		st, err = model.Read.GetStep(ctx, rn.id, step.Key)
		if errors.Is(err, sql.ErrNoRows) && createErr != nil {
			return st, createErr
		}
	}
	if err != nil {
		return st, err
	}
	if st.Kind != kind || st.Fingerprint != digest || st.Seq != step.Seq {
		return st, rn.replayConflict(st, "cannot verify the original step arguments or position")
	}
	return st, stepError(st)
}

func (rn *run) replayConflict(st model.WorkflowStep, reason string) error {
	err := fmt.Errorf("%w: workflow %s step %q: %s", errs.ErrConflict, st.WorkflowID, st.Key, reason)
	rn.cancel(err)
	return err
}

type stepFailure struct {
	key     string
	message string
}

func (e *stepFailure) Error() string { return e.message }

func stepError(st model.WorkflowStep) error {
	if st.State != model.StepFailed {
		return nil
	}
	var msg string
	if err := json.Unmarshal([]byte(st.OutputJSON), &msg); err != nil {
		return err
	}
	return &stepFailure{key: st.Key, message: msg}
}

func (rn *run) readStep(ctx context.Context, step workflowrpc.Step, kind string, args []any, target any, read func() (any, error)) error {
	st, err := rn.claim(ctx, step, kind, stepDigest(kind, args...), func(st model.WorkflowStep) error {
		v, err := read()
		if err != nil {
			return err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		st.State, st.OutputJSON = model.StepDone, string(b)
		return service.RecordStep(ctx, rn.w.Generation, st)
	})
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(st.OutputJSON), target)
}

func (rn *run) startTask(ctx context.Context, step workflowrpc.Step, kind string, in service.TaskCall) (any, error) {
	fp, err := in.Fingerprint()
	if err != nil {
		return nil, fmt.Errorf("%w: schema: %v", errs.ErrInvalid, err)
	}
	st, err := rn.claim(ctx, step, kind, fp, func(st model.WorkflowStep) error {
		if rn.w.ResumeFrom != "" {
			reused, err := rn.reuseTask(ctx, st)
			if reused || err != nil {
				return err
			}
		}
		return rn.waitFor(ctx, func() (bool, error) {
			err := service.StartTaskStep(ctx, rn.w.Generation, st, in)
			if errors.Is(err, service.ErrTaskSlotsFull) {
				return false, nil
			}
			return true, err
		})
	})
	if err != nil {
		return nil, err
	}
	if err := rn.taskBinding(st); err != nil {
		return nil, err
	}
	return workflowrpc.Receipt{TaskID: st.TargetID, TaskSessionID: "task/" + st.TargetID}, nil
}

func (rn *run) reuseTask(ctx context.Context, st model.WorkflowStep) (bool, error) {
	old, err := model.Read.GetStep(ctx, rn.w.ResumeFrom, st.Key)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if old.Kind != st.Kind || old.State != model.StepDone {
		return false, nil
	}
	var out workflowrpc.TaskOutcome
	if json.Unmarshal([]byte(old.OutputJSON), &out) != nil || out.State != model.TaskDone {
		return false, nil
	}
	if old.Fingerprint != st.Fingerprint {
		if old.InputID == "" && st.Kind == "task" {
			return false, rn.replayConflict(old, "saved task has no project fingerprint, use a new step key")
		}
		return false, nil
	}
	if old.TargetID == "" || old.TargetID != out.ID {
		return false, rn.replayConflict(old, "invalid task outcome")
	}
	old.WorkflowID, old.Seq, old.ReleaseOrder = rn.id, st.Seq, 0
	old.Phase, old.Label, old.Loop, old.Round, old.MaxRounds = st.Phase, st.Label, st.Loop, st.Round, st.MaxRounds
	return true, service.RecordStep(ctx, rn.w.Generation, old)
}

func (rn *run) taskBinding(st model.WorkflowStep) error {
	if st.Kind != "task" && st.Kind != "reply" {
		return fmt.Errorf("%w: step %q is not a task or reply", errs.ErrInvalid, st.Key)
	}
	if st.State == model.StepFailed {
		return stepError(st)
	}
	if st.TargetID == "" || st.State == model.StepPending && st.InputID == "" {
		return rn.replayConflict(st, "missing original task input")
	}
	return nil
}

func (rn *run) awaitTask(ctx context.Context, key string) (any, error) {
	st, err := model.Read.GetStep(ctx, rn.id, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: unknown stepKey %q", errs.ErrInvalid, key)
	}
	if err != nil {
		return nil, err
	}
	if err := rn.taskBinding(st); err != nil {
		return nil, err
	}
	var result workflowrpc.AwaitResult
	if err := rn.waitOutput(ctx, st, &result.Outcome); err != nil {
		return nil, err
	}
	if result.Outcome.ID != st.TargetID || !result.Outcome.State.Terminal() {
		return nil, rn.replayConflict(st, "invalid task outcome")
	}
	result.Order, err = rn.release(ctx, key)
	return result, err
}

func (rn *run) waitOutput(ctx context.Context, st model.WorkflowStep, target any) error {
	if st.State == model.StepPending {
		err := rn.waitFor(ctx, func() (bool, error) {
			var err error
			st, err = model.Read.GetStep(ctx, rn.id, st.Key)
			return st.State != model.StepPending, err
		})
		if err != nil {
			return err
		}
	}
	if err := stepError(st); err != nil {
		return err
	}
	if st.State != model.StepDone {
		return rn.replayConflict(st, "missing step output")
	}
	return json.Unmarshal([]byte(st.OutputJSON), target)
}

func (rn *run) sleepStep(ctx context.Context, p workflowrpc.SleepRequest) error {
	st, err := rn.claim(ctx, p.Step, "sleep", stepDigest("sleep", p.MS), func(st model.WorkflowStep) error {
		d := time.Duration(min(p.MS, float64(maxWall.Milliseconds()))) * time.Millisecond
		st.State = model.StepPending
		st.WakeAt = sql.NullTime{Time: time.Now().UTC().Truncate(time.Millisecond).Add(d), Valid: true}
		return service.RecordStep(ctx, rn.w.Generation, st)
	})
	if err != nil || st.State == model.StepDone {
		return err
	}
	if !st.WakeAt.Valid {
		return fmt.Errorf("workflow %s step %q: missing wake time", rn.id, st.Key)
	}
	timer := time.NewTimer(time.Until(st.WakeAt.Time))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
	}
	err = service.CompleteSleep(ctx, rn.w.Generation, st)
	if errors.Is(err, errs.ErrConflict) {
		old, readErr := model.Read.GetStep(ctx, rn.id, st.Key)
		if readErr == nil && old.State == model.StepDone {
			return nil
		}
	}
	return err
}

func (rn *run) askStep(ctx context.Context, p acp.CreateElicitationRequestFormSession) (any, error) {
	var step workflowrpc.Step
	if err := json.Unmarshal(p.Meta[workflowrpc.StepKey], &step, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("%w: missing or invalid %s", errs.ErrInvalid, workflowrpc.StepKey)
	}
	s := p.RequestedSchema
	if p.Mode != "form" || strings.TrimSpace(p.Message) == "" || s.Type != acp.ElicitationSchemaTypeObject {
		return nil, fmt.Errorf("%w: expected a form with a message and an object schema", errs.ErrInvalid)
	}
	field := func(prop acp.ElicitationPropertySchema) (acp.ElicitationPropertySchemaString, bool) {
		v, ok := prop.(acp.ElicitationPropertySchemaString)
		return v, ok && v.OneOf == nil && v.MinLength == nil && v.MaxLength == nil && v.Format == nil && v.Default == nil
	}
	q := protocol.WorkflowQuestion{Prompt: p.Message}
	required, fields := "text", 1
	if prop, exists := s.Properties["choice"]; exists {
		choice, ok := field(prop)
		if !ok || len(choice.Enum) == 0 {
			return nil, fmt.Errorf("%w: expected a choice enum", errs.ErrInvalid)
		}
		q.Options = choice.Enum
		required, fields = "choice", 2
	}
	text, ok := field(s.Properties["text"])
	if !ok || text.Enum != nil || len(s.Properties) != fields || !slices.Equal(s.Required, []string{required}) {
		return nil, fmt.Errorf("%w: invalid text or required fields in requestedSchema", errs.ErrInvalid)
	}
	st, err := rn.claim(ctx, step, "ask", stepDigest("ask", q.Prompt, q.Options), func(st model.WorkflowStep) error {
		return service.StepAsk(ctx, rn.w.Generation, st, q)
	})
	if err != nil {
		return nil, err
	}
	var result acp.CreateElicitationResponseAccept
	if err := rn.waitOutput(ctx, st, &result.Content); err != nil {
		return nil, err
	}
	if len(q.Options) == 0 {
		delete(result.Content, "choice")
	}
	order, err := rn.release(ctx, step.Key)
	if err != nil {
		return nil, err
	}
	if err := result.Meta.Set(workflowrpc.OrderKey, order); err != nil {
		return nil, err
	}
	return result, nil
}
