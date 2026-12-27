package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/jsonschema"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var (
	ErrTaskSlotsFull = errors.New("all workflow task slots are in use")
	ErrStepDiverged  = fmt.Errorf("%w: workflow step sequence changed", errs.ErrConflict)
)

func (s *Service) activeRun(w model.Workflow) error {
	if !w.State.Active() || !s.clock().Before(w.CreatedAt.Add(WorkflowTimeout)) {
		return fmt.Errorf("%w: workflow %s is no longer active", errs.ErrConflict, w.ID)
	}
	return nil
}

func (s *Service) claimStep(ctx context.Context, tx *model.Queries, generation int64, st model.WorkflowStep) (model.Workflow, bool, error) {
	w, err := s.activeExecution(ctx, tx, generation, st.WorkflowID)
	if err != nil {
		return w, false, err
	}
	if st.Seq < 1 || strings.TrimSpace(st.Key) == "" {
		return w, false, fmt.Errorf("%w: expected a step key and a positive sequence", errs.ErrInvalid)
	}
	taken, err := tx.HasOtherStepAtSequence(ctx, w.ID, st.Seq, st.Key)
	if err != nil {
		return w, false, err
	}
	if taken {
		return w, false, fmt.Errorf("%w: workflow %s step %q cannot reuse sequence %d", ErrStepDiverged, w.ID, st.Key, st.Seq)
	}
	st.ReleaseOrder = 0
	st.CreatedAt = s.clock()
	st.UpdatedAt = st.CreatedAt
	n, err := tx.ClaimStep(ctx, model.ClaimStepParams(st))
	if err != nil {
		return w, false, err
	}
	if n == 1 {
		count, err := tx.StepCounts(ctx, w.ID)
		if err != nil {
			return w, false, err
		}
		if count.Steps > workflowrpc.MaxSteps {
			return w, false, fmt.Errorf("%w: the workflow has more than %d steps", errs.ErrInvalid, workflowrpc.MaxSteps)
		}
		if count.Tasks > workflowrpc.MaxTasks {
			return w, false, ErrTaskSlotsFull
		}
		return w, true, nil
	}
	old, err := tx.GetStep(ctx, st.WorkflowID, st.Key)
	if err != nil {
		return w, false, err
	}
	if old.Kind != st.Kind || old.Fingerprint != st.Fingerprint || old.Seq != st.Seq {
		return w, false, fmt.Errorf("%w: workflow step %q already exists with different arguments or position", errs.ErrConflict, st.Key)
	}
	if st.Kind == "ask" && (old.Question.WorkflowQuestion == nil || st.Question.WorkflowQuestion == nil ||
		old.Question.Prompt != st.Question.Prompt || !slices.Equal(old.Question.Options, st.Question.Options)) {
		return w, false, fmt.Errorf("%w: question changed for step %q", errs.ErrConflict, st.Key)
	}
	return w, false, nil
}

func (s *Service) RecordStep(ctx context.Context, generation int64, st model.WorkflowStep) error {
	var w model.Workflow
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var created bool
		var err error
		w, created, err = s.claimStep(ctx, tx, generation, st)
		if err == nil && !created {
			return fmt.Errorf("%w: workflow step %q already exists", errs.ErrConflict, st.Key)
		}
		return err
	})
	if err == nil {
		s.publishWorkflow(ctx, w)
	}
	return err
}

func (s *Service) ReleaseStep(ctx context.Context, generation int64, workflowID, key string) (int64, error) {
	var order int64
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		if _, err := s.activeExecution(ctx, tx, generation, workflowID); err != nil {
			return err
		}
		var err error
		order, err = tx.ReleaseStep(ctx, workflowID, key)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: workflow %s step %q cannot be released", errs.ErrConflict, workflowID, key)
		}
		return err
	})
	return order, err
}

func (s *Service) completeStep(ctx context.Context, tx *model.Queries, st model.WorkflowStep, out any) error {
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	n, err := tx.CompleteStep(ctx, model.CompleteStepParams{
		WorkflowID: st.WorkflowID, Key: st.Key, Kind: st.Kind, Fingerprint: st.Fingerprint,
		OutputJSON: string(b), UpdatedAt: s.clock(),
	})
	if err == nil && n == 0 {
		return fmt.Errorf("%w: workflow step %q is no longer pending", errs.ErrConflict, st.Key)
	}
	return err
}

func (s *Service) CompleteSleep(ctx context.Context, generation int64, st model.WorkflowStep) error {
	var w model.Workflow
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if w, err = s.activeExecution(ctx, tx, generation, st.WorkflowID); err != nil {
			return err
		}
		saved, err := tx.GetStep(ctx, st.WorkflowID, st.Key)
		if err != nil {
			return err
		}
		if st.Kind != "sleep" || !saved.WakeAt.Valid || s.clock().Before(saved.WakeAt.Time) {
			return fmt.Errorf("%w: invalid wake time for step %q", errs.ErrInvalid, st.Key)
		}
		return s.completeStep(ctx, tx, st, nil)
	})
	if err == nil {
		s.publishWorkflow(ctx, w)
	}
	return err
}

func (s *Service) StepAsk(ctx context.Context, generation int64, st model.WorkflowStep, q protocol.WorkflowQuestion) error {
	st.State, st.Question = model.StepPending, model.Question{WorkflowQuestion: &q}
	var post afterCommit
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		cur, created, err := s.claimStep(ctx, tx, generation, st)
		if err != nil || !created {
			return err
		}
		cur.State, cur.UpdatedAt = model.WorkflowWaiting, s.clock()
		if err := tx.SaveWorkflow(ctx, model.SaveWorkflowParams(cur)); err != nil {
			return err
		}
		post.add(func() { s.publishWorkflow(context.WithoutCancel(ctx), cur) })
		var b strings.Builder
		head := workflowHead(cur, "asks: "+clip(q.Prompt, 200))
		fmt.Fprintf(&b, "%s\n\n%s\n", head, q.Prompt)
		if len(q.Options) > 0 {
			fmt.Fprintf(&b, "options: %s\n", strings.Join(q.Options, " | "))
		}
		fmt.Fprintf(&b, "answer with: solax workflow answer %s --step %s", cur.ID, st.Key)
		if len(q.Options) > 0 {
			b.WriteString(" \"<choice>\" [--text \"<note>\"]")
		} else {
			b.WriteString(" --text \"<answer>\"")
		}
		return s.workflowReport(ctx, tx, cur, q.Prompt, q.Prompt, b.String(), protocol.ModeFollowUp, &post)
	})
	if err == nil && len(post) > 0 {
		post.run()
		s.wake()
	}
	return err
}

func (s *Service) AnswerWorkflow(ctx context.Context, a model.Actor, id string, r protocol.AnswerRequest) (model.Workflow, error) {
	if err := requireCaller(a); err != nil {
		return model.Workflow{}, err
	}
	if r.StepKey == "" {
		return model.Workflow{}, fmt.Errorf("%w: missing step_key", errs.ErrInvalid)
	}
	var w model.Workflow
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if w, err = writableWorkflow(ctx, tx, a, id); err != nil {
			return err
		}
		if err := s.activeRun(w); err != nil {
			return err
		}
		st, err := tx.GetStep(ctx, id, r.StepKey)
		if err != nil {
			return err
		}
		if st.Kind != "ask" || st.State != model.StepPending || st.Question.WorkflowQuestion == nil {
			return fmt.Errorf("%w: step %q is not an open question", errs.ErrConflict, st.Key)
		}
		r.Text = strings.TrimSpace(r.Text)
		if options := st.Question.Options; len(options) > 0 {
			if !slices.Contains(options, r.Choice) {
				return fmt.Errorf("%w: choice %q: want one of %s", errs.ErrInvalid, r.Choice, strings.Join(options, ", "))
			}
		} else if r.Choice != "" || r.Text == "" {
			return fmt.Errorf("%w: step %q requires a text answer", errs.ErrInvalid, st.Key)
		}
		if err := s.completeStep(ctx, tx, st, map[string]string{"choice": r.Choice, "text": r.Text}); err != nil {
			return err
		}
		pending, err := tx.HasOpenQuestion(ctx, id)
		if err != nil {
			return err
		}
		if !pending {
			w.State = model.WorkflowRunning
		}
		w.UpdatedAt = s.clock()
		return tx.SaveWorkflow(ctx, model.SaveWorkflowParams(w))
	})
	if err != nil {
		return model.Workflow{}, err
	}
	s.publishWorkflow(ctx, w)
	s.wakeWorkflow(w.ID)
	return w, nil
}

type TaskCall struct {
	Target  TaskTarget
	Project string
	TaskID  string
	Text    string
	Schema  json.RawMessage
}

func (in TaskCall) Fingerprint() (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	v := jsontext.Value(b)
	if err := v.Canonicalize(); err != nil {
		return "", err
	}
	sum := sha256.Sum256(v)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Service) StartTaskStep(ctx context.Context, generation int64, st model.WorkflowStep, in TaskCall) error {
	fp, err := in.Fingerprint()
	if err != nil {
		return err
	}
	st.Fingerprint, st.SchemaJSON = fp, string(in.Schema)
	if in.Schema != nil {
		if err := jsonschema.CheckObjectRoot(in.Schema); err != nil {
			return fmt.Errorf("%w: schema: %v", errs.ErrInvalid, err)
		}
		in.Text += schemaPrompt(in.Schema)
	}
	switch {
	case st.Kind == "task" && in.TaskID == "":
		st.TargetID = model.NewID(model.PrefixTask)
	case st.Kind == "reply" && in.TaskID != "" && in.Target == (TaskTarget{}) && in.Project == "":
		st.TargetID = in.TaskID
	default:
		return fmt.Errorf("%w: invalid task step %q", errs.ErrInvalid, st.Key)
	}
	st.State, st.InputID = model.StepPending, model.NewID(model.PrefixInput)
	var post afterCommit
	err = s.store.Atomic(ctx, func(tx *model.Queries) error {
		w, created, err := s.claimStep(ctx, tx, generation, st)
		if err != nil || !created {
			return err
		}
		a := WorkflowActor(w)
		if st.Kind == "task" {
			j, launched, err := s.dispatch(ctx, tx, a, in.Target, in.Project, in.Text, nil, st.TargetID, st.InputID, "", "")
			if err != nil {
				return err
			}
			post.add(func() { s.dispatched(ctx, j, launched) })
			return nil
		}
		j, err := s.followUp(ctx, tx, a, st.TargetID, in.Text, nil, protocol.ModeFollowUp, st.InputID, &post)
		if err != nil {
			return err
		}
		post.add(func() {
			s.publishTask(ctx, j)
			s.wake()
		})
		return nil
	})
	if err == nil {
		post.run()
	}
	return err
}

func matchStepTurn(ctx context.Context, tx *model.Queries, taskID string, ev protocol.Event) (bool, error) {
	switch state := protocol.StateOf(ev.Update).(type) {
	case acp.StateUpdateRunning:
		if protocol.CauseOf(state) == protocol.CauseInput && ev.TurnID != "" {
			if err := tx.BindStepTurn(ctx, ev.TurnID, taskID); err != nil {
				return false, err
			}
		}
	case acp.StateUpdateIdle:
	default:
		if _, ok := ev.Update.(acp.SessionUpdateAgentMessage); !ok {
			return true, nil
		}
	}
	turnID, err := tx.PendingTurnID(ctx, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return turnID != "" && turnID == ev.TurnID, err
}

func (s *Service) finishTaskStep(ctx context.Context, tx *model.Queries, j *model.Task, target resolvedTarget, post *afterCommit) error {
	st, err := tx.PendingTaskStep(ctx, j.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := tx.GetProject(ctx, j.ProjectID)
	if err != nil {
		return err
	}
	out := workflowrpc.TaskOutcome{
		ID: j.ID, SessionID: protocol.PublicSessionID("task", j.ID),
		TargetKind: j.TargetKind, Bot: target.Bot.Name, Runtime: j.Runtime, Project: p.Name,
		State: j.State, Result: j.Result, Error: j.Error,
	}
	if len(out.Result) > resultClip {
		out.Result = strings.ToValidUTF8(out.Result[:resultClip], "") + "…"
	}
	if st.SchemaJSON != "" && j.State == model.TaskDone {
		data, err := answer(j.Result, json.RawMessage(st.SchemaJSON))
		if err == nil {
			out.Data = data
		} else if st.Attempts < 2 {
			return s.repairStep(ctx, tx, st, j, schemaRetry(err), post)
		} else {
			out.State, out.Error = model.TaskFailed, "the answer does not match the schema: "+err.Error()
		}
	}
	return s.completeStep(ctx, tx, st, out)
}

func (s *Service) repairStep(ctx context.Context, tx *model.Queries, st model.WorkflowStep, j *model.Task, prompt string, post *afterCommit) error {
	w, err := tx.GetWorkflow(ctx, st.WorkflowID)
	if err != nil {
		return err
	}
	if err := s.activeRun(w); err != nil {
		return nil
	}
	id := model.NewID(model.PrefixInput)
	n, err := tx.RetryStep(ctx, model.RetryStepParams{
		NextInput: id, UpdatedAt: s.clock(), WorkflowID: w.ID, Key: st.Key, InputID: st.InputID,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: stale repair for step %q", errs.ErrConflict, st.Key)
	}
	*j, err = s.followUp(ctx, tx, WorkflowActor(w), j.ID, prompt, nil, protocol.ModeFollowUp, id, post)
	return err
}

func (s *Service) WorkflowStep(ctx context.Context, workflowID, key string) (model.WorkflowStep, error) {
	return s.store.Read.GetStep(ctx, workflowID, key)
}

func schemaPrompt(schema json.RawMessage) string {
	return "\n\nEnd your answer with one JSON object in a ```json code block. It must match this JSON Schema:\n```json\n" +
		string(schema) + "\n```"
}

func schemaRetry(err error) string {
	return "Your answer did not match the JSON Schema: " + err.Error() +
		"\nAnswer again. End with one JSON object in a ```json code block that matches the schema."
}

func answer(text string, schema json.RawMessage) (json.RawMessage, error) {
	data, ok := jsonschema.ExtractObject(text)
	if !ok {
		return nil, errors.New("the answer has no JSON object")
	}
	return data, jsonschema.Validate(schema, data)
}
