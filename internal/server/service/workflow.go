package service

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

var (
	ErrStaleExecution  = errors.New("workflow execution is no longer current")
	ErrWorkflowTimeout = fmt.Errorf("workflow: ran longer than %s", WorkflowTimeout)
)

const (
	WorkflowTimeout = 6 * time.Hour
	logLines        = 200
	resultClip      = 16 << 10
)

var savedName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func resolveWorkflow(ctx context.Context, db *model.Queries, a model.Actor, r *protocol.StartWorkflowRequest) error {
	if r.Resume != "" {
		prev, err := writableWorkflow(ctx, db, a, r.Resume)
		if err != nil {
			return err
		}
		if r.Source == "" {
			r.Source = prev.Source
		}
		if len(r.Args) == 0 {
			r.Args = json.RawMessage(prev.ArgsJSON)
		}
	}
	if r.Name != "" {
		sw, err := db.GetSavedWorkflow(ctx, a.OwnerID, r.Name)
		if err != nil {
			return fmt.Errorf("saved workflow %q: %w", r.Name, model.DBError(err))
		}
		r.Source = sw.Source
	}
	if strings.TrimSpace(r.Source) == "" {
		return fmt.Errorf("%w: no script", errs.ErrInvalid)
	}
	return nil
}

func (s *Service) prepareWorkflow(ctx context.Context, a model.Actor, r protocol.StartWorkflowRequest, id string) (model.Workflow, error) {
	meta, err := s.checkWorkflow(ctx, r.Source)
	if err != nil {
		return model.Workflow{}, scriptError(err)
	}
	if r.Name == "" {
		r.Name = meta.Name
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return model.Workflow{}, err
	}
	args := "null"
	if len(r.Args) > 0 {
		if !json.Valid(r.Args) {
			return model.Workflow{}, fmt.Errorf("%w: args are not JSON", errs.ErrInvalid)
		}
		args = string(r.Args)
	}
	now := s.clock()
	state := model.WorkflowRunning
	if a.Kind.CanDelegate() || r.Preview {
		state = model.WorkflowPending
	}
	w := model.Workflow{
		ID: id, OwnerID: a.OwnerID, RequestedBy: a.Kind, Name: r.Name, Title: r.Name,
		Source: r.Source, ArgsJSON: args, MetaJSON: string(metaJSON), ResumeFrom: r.Resume, State: state,
		CreatedAt: now, UpdatedAt: now,
	}
	if w.Title == "" {
		w.Title = "untitled"
	}
	return w, nil
}

func (s *Service) startWorkflow(ctx context.Context, tx *model.Queries, a model.Actor, w *model.Workflow, post *afterCommit) error {
	parent, err := parentForDispatch(ctx, tx, a)
	if err != nil {
		return err
	}
	w.ParentSessionID = parent
	if err := tx.SaveWorkflow(ctx, model.SaveWorkflowParams(*w)); err != nil {
		return err
	}
	if w.State == model.WorkflowPending {
		if err := s.workflowReport(ctx, tx, *w, "Waiting for approval", "", "", "", post); err != nil {
			return err
		}
		post.add(func() {
			s.publishWorkflow(context.WithoutCancel(ctx), *w)
		})
		return nil
	}
	post.add(func() {
		s.publishWorkflow(context.WithoutCancel(ctx), *w)
		s.runWorkflow(w.ID)
	})
	return nil
}

func (s *Service) ApproveWorkflow(ctx context.Context, a model.Actor, id string, r protocol.ApproveWorkflowRequest) (model.Workflow, error) {
	if err := requireHuman(a); err != nil {
		return model.Workflow{}, err
	}
	if len(r.Args) > 0 && !json.Valid(r.Args) {
		return model.Workflow{}, fmt.Errorf("%w: args are not JSON", errs.ErrInvalid)
	}
	var w model.Workflow
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if w, err = writableWorkflow(ctx, tx, a, id); err != nil {
			return err
		}
		if w.State != model.WorkflowPending {
			return fmt.Errorf("%w: workflow is not waiting for approval", errs.ErrConflict)
		}
		args := w.ArgsJSON
		if len(r.Args) > 0 {
			args = string(r.Args)
		}
		now := s.clock()
		n, err := tx.ApproveWorkflow(ctx, args, now, w.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: workflow is not waiting for approval", errs.ErrConflict)
		}
		w.State, w.ArgsJSON, w.UpdatedAt = model.WorkflowRunning, args, now
		return nil
	})
	if err != nil {
		return model.Workflow{}, err
	}
	s.publishWorkflow(context.WithoutCancel(ctx), w)
	s.runWorkflow(w.ID)
	return w, nil
}

func (s *Service) SaveWorkflowScript(ctx context.Context, a model.Actor, source string) (model.SavedWorkflow, error) {
	if err := requireHuman(a); err != nil {
		return model.SavedWorkflow{}, err
	}
	meta, err := s.checkWorkflow(ctx, source)
	if err != nil {
		return model.SavedWorkflow{}, scriptError(err)
	}
	switch {
	case meta.Name == "" || meta.Description == "":
		return model.SavedWorkflow{}, fmt.Errorf("%w: a saved workflow needs meta.name and meta.description", errs.ErrInvalid)
	case strings.HasPrefix(meta.Name, model.PrefixWorkflow+"_"):
		return model.SavedWorkflow{}, fmt.Errorf("%w: meta.name must not start with %q", errs.ErrInvalid, "wfl_")
	case !savedName.MatchString(meta.Name):
		return model.SavedWorkflow{}, fmt.Errorf("%w: meta.name %q: use up to 64 letters, digits, '.', '_' and '-'", errs.ErrInvalid, meta.Name)
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return model.SavedWorkflow{}, err
	}
	now := s.clock()
	sw := model.SavedWorkflow{OwnerID: a.OwnerID, Name: meta.Name, Description: meta.Description, MetaJSON: string(b),
		Source: source, CreatedAt: now, UpdatedAt: now}
	err = s.store.Atomic(ctx, func(tx *model.Queries) error { return tx.SaveSavedWorkflow(ctx, model.SaveSavedWorkflowParams(sw)) })
	return sw, err
}

func (s *Service) Workflows(ctx context.Context, a model.Actor, limit int) ([]model.Workflow, []model.SavedWorkflow, error) {
	if err := requireCaller(a); err != nil {
		return nil, nil, err
	}
	var runs []model.Workflow
	var err error
	if a.Kind == model.AuthorDelegate {
		var parent string
		parent, err = delegationParent(ctx, s.store.Read, a)
		if err != nil {
			return nil, nil, err
		}
		runs, err = s.store.Read.ListChildWorkflows(ctx, a.OwnerID, parent, model.Limit(limit))
	} else {
		runs, err = s.store.Read.ListWorkflows(ctx, a.OwnerID, model.Limit(limit))
	}
	if err != nil {
		return nil, nil, err
	}
	saved, err := s.store.Read.ListSavedWorkflows(ctx, a.OwnerID)
	return runs, saved, err
}

func (s *Service) WorkflowRun(ctx context.Context, a model.Actor, id string) (model.Workflow, []model.WorkflowStep, error) {
	if err := requireCaller(a); err != nil {
		return model.Workflow{}, nil, err
	}
	var w model.Workflow
	var steps []model.WorkflowStep
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		var err error
		if w, err = ownedWorkflow(ctx, tx, a, id); err != nil {
			return err
		}
		steps, err = tx.ListSteps(ctx, id)
		return err
	})
	return w, steps, err
}

func (s *Service) SavedWorkflow(ctx context.Context, a model.Actor, name string) (model.SavedWorkflow, []model.Workflow, error) {
	if err := requireCaller(a); err != nil {
		return model.SavedWorkflow{}, nil, err
	}
	sw, err := s.store.Read.GetSavedWorkflow(ctx, a.OwnerID, name)
	if err != nil {
		return sw, nil, fmt.Errorf("saved workflow %q: %w", name, model.DBError(err))
	}
	if a.Kind == model.AuthorDelegate {
		parent, err := delegationParent(ctx, s.store.Read, a)
		if err != nil {
			return sw, nil, err
		}
		runs, err := s.store.Read.RecentChildWorkflowRuns(ctx, a.OwnerID, parent, name)
		return sw, runs, model.DBError(err)
	}
	runs, err := s.store.Read.RecentWorkflowRuns(ctx, a.OwnerID, name)
	return sw, runs, model.DBError(err)
}

func (s *Service) CancelWorkflow(ctx context.Context, a model.Actor, id string) (model.Workflow, error) {
	if err := requireCaller(a); err != nil {
		return model.Workflow{}, err
	}
	var (
		w    model.Workflow
		post afterCommit
	)
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		var err error
		if w, err = writableWorkflow(ctx, tx, a, id); err != nil || w.State.Terminal() {
			return err
		}
		wasPending := w.State == model.WorkflowPending
		tasks, err := tx.ListWorkflowTasks(ctx, w.ID)
		if err != nil {
			return err
		}
		for _, j := range tasks {
			if !j.State.Terminal() {
				if _, err := s.cancelTask(ctx, tx, a, j, &post); err != nil {
					return err
				}
			}
		}
		w.State, w.UpdatedAt = model.WorkflowCancelled, s.clock()
		if err := tx.FailPendingSteps(ctx, w.UpdatedAt, w.ID); err != nil {
			return err
		}
		if err := tx.SaveWorkflow(ctx, model.SaveWorkflowParams(w)); err != nil {
			return err
		}
		if !a.Kind.CanDelegate() && w.RequestedBy.CanDelegate() {
			msg, what := "Cancelled by the user", "cancelled by the user"
			if wasPending {
				msg, what = "Rejected by the user", "rejected by the user"
			}
			return s.workflowReport(ctx, tx, w, msg, "", workflowHead(w, what), protocol.ModeNote, &post)
		}
		return nil
	})
	if err != nil {
		return model.Workflow{}, err
	}
	post.run()
	s.stopWorkflow(w.ID)
	s.publishWorkflow(ctx, w)
	return w, nil
}

func WorkflowActor(w model.Workflow) model.Actor {
	return model.Actor{Kind: model.AuthorWorkflow, ID: w.ID, OwnerID: w.OwnerID}
}

func (s *Service) Workflow(ctx context.Context, id string) (model.Workflow, error) {
	return s.store.Read.GetWorkflow(ctx, id)
}

func (s *Service) ActiveWorkflows(ctx context.Context) ([]model.Workflow, error) {
	return s.store.Read.ListActiveWorkflows(ctx)
}

func (s *Service) BeginExecution(ctx context.Context, id string, expected int64) (model.Workflow, error) {
	var w model.Workflow
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		w, err = tx.BeginExecution(ctx, id, expected)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStaleExecution
		}
		return err
	})
	return w, err
}

func currentExecution(ctx context.Context, tx *model.Queries, generation int64, id string) (model.Workflow, error) {
	w, err := tx.GetWorkflow(ctx, id)
	if err != nil {
		return w, err
	}
	if generation < 1 || w.Generation != generation || !w.State.Active() {
		return w, ErrStaleExecution
	}
	return w, nil
}

func (s *Service) activeExecution(ctx context.Context, tx *model.Queries, generation int64, id string) (model.Workflow, error) {
	w, err := currentExecution(ctx, tx, generation, id)
	if err == nil && !s.clock().Before(w.CreatedAt.Add(WorkflowTimeout)) {
		return w, ErrWorkflowTimeout
	}
	return w, err
}

func (s *Service) WorkflowLog(ctx context.Context, generation int64, id string, seq int, line string) error {
	var w model.Workflow
	changed := false
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if w, err = s.activeExecution(ctx, tx, generation, id); err != nil {
			return err
		}
		if seq <= w.LogSeq {
			return nil
		}
		lines := strings.Split(w.Logs, "\n")
		if w.Logs == "" {
			lines = nil
		}
		lines = append(lines, clip(strings.ReplaceAll(line, "\n", " "), 500))
		if len(lines) > logLines {
			lines = lines[len(lines)-logLines:]
		}
		w.Logs, w.LogSeq, w.UpdatedAt = strings.Join(lines, "\n"), seq, s.clock()
		changed = true
		return tx.SaveWorkflow(ctx, model.SaveWorkflowParams(w))
	})
	if err == nil && changed {
		s.publishWorkflow(ctx, w)
	}
	return err
}

func (s *Service) FinishWorkflow(ctx context.Context, generation int64, id string, result json.RawMessage, failure error) error {
	var (
		w    model.Workflow
		post afterCommit
	)
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		var err error
		if w, err = currentExecution(ctx, tx, generation, id); err != nil {
			return err
		}
		w.State, w.UpdatedAt = model.WorkflowDone, s.clock()
		w.Result = string(result)
		if !w.UpdatedAt.Before(w.CreatedAt.Add(WorkflowTimeout)) {
			failure = ErrWorkflowTimeout
		}
		if failure != nil {
			w.State, w.Error, w.Result = model.WorkflowFailed, failure.Error(), ""
		}
		if err := tx.FailPendingSteps(ctx, w.UpdatedAt, w.ID); err != nil {
			return err
		}
		if err := tx.SaveWorkflow(ctx, model.SaveWorkflowParams(w)); err != nil {
			return err
		}
		head := workflowHead(w, string(w.State))
		var b strings.Builder
		b.WriteString(head)
		if w.Error != "" {
			b.WriteString("\nerror: ")
			b.WriteString(w.Error)
		}
		if w.Result != "" && w.Result != "null" {
			b.WriteString("\nresult:\n")
			b.WriteString(clip(w.Result, resultClip))
		}
		fmt.Fprintf(&b, "\ndetails: solax workflow list %s", w.ID)
		return s.workflowReport(ctx, tx, w, cmp.Or(w.Error, w.Result, head), "", b.String(), protocol.ModeFollowUp, &post)
	})
	if err == nil {
		post.run()
		s.publishWorkflow(ctx, w)
		s.wake()
	}
	return err
}

func (s *Service) workflowReport(ctx context.Context, tx *model.Queries, w model.Workflow, content, question, reminder string, mode protocol.InputMode, post *afterCommit) error {
	if !w.RequestedBy.CanDelegate() {
		return nil
	}
	child := protocol.Child{Kind: protocol.ChildWorkflow, State: string(w.State), Question: question}
	return s.deliverChildReport(ctx, tx, childReport{
		owner: w.OwnerID, parent: w.ParentSessionID, sender: protocol.PublicSessionID("workflow", w.ID),
		child: child, content: content, reminder: reminder, mode: mode,
	}, post)
}

func workflowHead(w model.Workflow, what string) string {
	return fmt.Sprintf("[workflow %s] %s: %s", w.ID, w.Title, what)
}

func writableWorkflow(ctx context.Context, db *model.Queries, a model.Actor, id string) (model.Workflow, error) {
	w, err := ownedWorkflow(ctx, db, a, id)
	if err != nil {
		return w, err
	}
	session, err := db.GetPublicSession(ctx, a.OwnerID, protocol.PublicSessionID("workflow", w.ID))
	if err != nil {
		return model.Workflow{}, err
	}
	if session.ReadOnly {
		return model.Workflow{}, errs.ErrForbidden
	}
	return w, nil
}

func ownedWorkflow(ctx context.Context, db *model.Queries, a model.Actor, id string) (model.Workflow, error) {
	w, err := db.GetWorkflow(ctx, id)
	if err != nil {
		return w, fmt.Errorf("workflow %s: %w", id, model.DBError(err))
	}
	if err := owned(a, w.OwnerID); err != nil {
		return w, fmt.Errorf("workflow %s: %w", id, err)
	}
	if a.Kind == model.AuthorDelegate {
		parent, err := delegationParent(ctx, db, a)
		if err != nil {
			return model.Workflow{}, err
		}
		if w.ParentSessionID != parent {
			return model.Workflow{}, errs.ErrNotFound
		}
	}
	return w, nil
}

func (s *Service) publishWorkflow(ctx context.Context, w model.Workflow) {
	wf := model.WireWorkflow(w, nil, false)
	s.publish(ctx, w.OwnerID, Event{Name: PushWorkflow, Workflow: &wf})
}

func scriptError(err error) error {
	if errors.Is(err, errs.ErrUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
}
