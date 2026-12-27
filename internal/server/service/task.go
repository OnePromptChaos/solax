package service

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *Service) dispatch(ctx context.Context, tx *model.Queries, a model.Actor, target TaskTarget, projectRef, prompt string,
	images []acp.ContentBlockImage, taskID, inputID, modelOverride, effortOverride string,
) (j model.Task, launched bool, err error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" && len(images) == 0 {
		return model.Task{}, false, fmt.Errorf("%w: empty prompt", errs.ErrInvalid)
	}
	t, p, err := resolveTaskTarget(ctx, tx, a, target, projectRef)
	if err != nil {
		return model.Task{}, false, err
	}
	if err := permitCommand(ctx, tx, t.Machine.ID, t.Runtime, "", prompt, command.ScopeAll); err != nil {
		return model.Task{}, false, err
	}
	label := promptLabel(prompt, images)
	title := clip(firstLine(label), 80)
	if p.ID == "" {
		if p, err = s.launchProject(ctx, tx, a, t.Machine.ID, title); err != nil {
			return model.Task{}, false, err
		}
		launched = true
	}
	num, err := tx.NextTaskNumber(ctx, a.OwnerID)
	if err != nil {
		return model.Task{}, false, err
	}
	parent, err := parentForDispatch(ctx, tx, a)
	if err != nil {
		return model.Task{}, false, err
	}
	now := s.clock()
	j = model.Task{
		ID: taskID, Number: int(num), OwnerID: a.OwnerID,
		TargetKind: t.Kind, BotID: t.botID(), MachineID: t.Machine.ID, Runtime: t.Runtime,
		ProjectID: p.ID, SessionID: model.NewIDAt(model.PrefixSession, now),
		RequestedBy: a.Kind, TurnBy: a.Kind, ParentSessionID: parent, Title: title, Prompt: label, State: model.TaskQueued,
		CreatedAt: now, UpdatedAt: now,
	}
	if a.Kind == model.AuthorWorkflow {
		j.WorkflowID = a.ID
	}
	if err := tx.SaveSession(ctx, model.SaveSessionParams{
		ID: j.SessionID, TargetKind: j.TargetKind, BotID: j.BotID, MachineID: j.MachineID, Runtime: j.Runtime,
		TaskID: j.ID, State: model.SessionStopped,
		UpdatedAt: now, Model: modelOverride, Effort: effortOverride,
	}); err != nil {
		return model.Task{}, false, err
	}
	if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
		return model.Task{}, false, err
	}
	return j, launched, tx.AddInput(ctx, model.AddInputParams{
		ID: inputID, SessionID: j.SessionID, Mode: protocol.ModePrompt, Author: a.Kind,
		Text: prompt, BlocksJSON: imageBlocks(images), CreatedAt: now,
	})
}

func (s *Service) dispatched(ctx context.Context, j model.Task, launched bool) {
	if launched {
		s.publish(ctx, j.OwnerID, Event{Name: PushProjects})
	}
	s.publishTask(ctx, j)
	s.wake()
}

func (s *Service) followUp(ctx context.Context, tx *model.Queries, a model.Actor, taskID, text string,
	images []acp.ContentBlockImage, mode protocol.InputMode, inputID string, post *afterCommit,
) (model.Task, error) {
	text = strings.TrimSpace(text)
	if text == "" && len(images) == 0 {
		return model.Task{}, fmt.Errorf("%w: empty text", errs.ErrInvalid)
	}
	switch mode {
	case "", protocol.ModeFollowUp, protocol.ModeSteer:
	default:
		return model.Task{}, fmt.Errorf("%w: mode %q: want follow_up or steer", errs.ErrInvalid, mode)
	}
	j, err := ownedTask(ctx, tx, a, taskID)
	if err != nil {
		return model.Task{}, err
	}
	if a.Kind == model.AuthorWorkflow {
		if j.ID != taskID || j.WorkflowID != a.ID || a.ID == "" {
			return model.Task{}, fmt.Errorf("%w: task %s does not belong to workflow %s", errs.ErrForbidden, taskID, a.ID)
		}
		if !j.State.Terminal() {
			return model.Task{}, fmt.Errorf("%w: task %s has a pending turn", errs.ErrConflict, j.ID)
		}
	} else if j.WorkflowID != "" || j.RequestedBy == model.AuthorWorkflow {
		return model.Task{}, fmt.Errorf("%w: only the workflow can send input to task %s", errs.ErrConflict, j.ID)
	} else if j.RequestedBy.CanDelegate() {
		if j.ParentSessionID == "" {
			return model.Task{}, errs.ErrForbidden
		}
		if a.Kind != model.AuthorHuman {
			parent, err := delegationParent(ctx, tx, a)
			if err != nil || parent != j.ParentSessionID {
				return model.Task{}, fmt.Errorf("%w: only the parent session can send input to task %s", errs.ErrForbidden, j.ID)
			}
		}
	}
	if j.State == model.TaskCancelled {
		return model.Task{}, fmt.Errorf("%w: task %s is cancelled", errs.ErrConflict, j.ID)
	}
	if err := permitCommand(ctx, tx, j.MachineID, j.Runtime, j.SessionID, text, command.ScopeAll); err != nil {
		return model.Task{}, err
	}
	hasActive, err := tx.HasActiveInput(ctx, j.SessionID)
	if err != nil {
		return model.Task{}, err
	}
	mode = inputMode(j.State, mode, hasActive)
	turnBy, note := turnAfterInput(j, a.Kind, mode)
	if note {
		t, err := loadTaskTarget(ctx, tx, j.TargetKind, j.BotID, j.MachineID, j.Runtime)
		if err != nil {
			return model.Task{}, err
		}
		if err := s.queueParentInput(ctx, tx, j.OwnerID, j.ParentSessionID, protocol.ModeNote, inputNote(j, t.label(), mode, promptLabel(text, images)), post); err != nil {
			return model.Task{}, err
		}
	}
	now := s.clock()
	if j.State.Terminal() {
		j.State, j.Error = model.TaskQueued, ""
	}
	j.TurnBy, j.UpdatedAt = turnBy, now
	if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
		return model.Task{}, err
	}
	if err := tx.AddInput(ctx, model.AddInputParams{
		ID: inputID, SessionID: j.SessionID, Mode: mode, Author: a.Kind,
		MessageID: inputID, Text: text, BlocksJSON: imageBlocks(images), CreatedAt: now,
	}); err != nil {
		return model.Task{}, err
	}
	ses, err := tx.GetSession(ctx, j.SessionID)
	if err != nil {
		return model.Task{}, err
	}
	if ses.Closed {
		if a.Kind != model.AuthorHuman {
			return model.Task{}, errs.ErrForbidden
		}
		ses.Closed = false
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return model.Task{}, err
		}
	}
	if err := s.queueSessionInputsFor(ctx, tx, j.OwnerID, ses, post); err != nil {
		return model.Task{}, err
	}
	if a.Kind != model.AuthorWorkflow {
		post.add(func() {
			s.publishTask(context.WithoutCancel(ctx), j)
			s.wake()
		})
	}
	return j, nil
}

func permitCommand(ctx context.Context, db *model.Queries, machineID string, runtime protocol.Kind, sessionID, text string, scope command.Scope) error {
	if _, _, ok := command.Parse(text); !ok {
		return nil
	}
	cmds, err := commandsFor(ctx, db, machineID, runtime, sessionID)
	if err != nil {
		return err
	}
	c, ok := command.Find(cmds, text)
	if !ok {
		return nil
	}
	if !c.Allowed(scope) {
		return fmt.Errorf("%w: /%s is unavailable in this session", errs.ErrForbidden, c.Name)
	}
	if !c.Supported() {
		return fmt.Errorf("%w: /%s is not supported: %s", errs.ErrInvalid, c.Name, c.Unsupported)
	}
	return nil
}

func commandsFor(ctx context.Context, db *model.Queries, machineID string, runtime protocol.Kind, sessionID string) ([]command.Command, error) {
	if sessionID != "" {
		cmds, err := db.LastSessionCommands(ctx, sessionID)
		if err != nil || len(cmds) > 0 {
			return cmds, err
		}
	}
	m, err := db.GetMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	for _, p := range m.Runtimes {
		if p.Kind == runtime {
			return p.Commands, nil
		}
	}
	return nil, nil
}

func (s *Service) cancelTask(ctx context.Context, tx *model.Queries, a model.Actor, j model.Task, post *afterCommit) (model.Task, error) {
	if j.State.Terminal() && j.State != model.TaskDone {
		return j, nil
	}
	if err := tx.RetireSessionInputs(ctx, j.SessionID); err != nil {
		return j, err
	}
	j.State, j.UpdatedAt = model.TaskCancelled, s.clock()
	if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
		return j, err
	}
	ses, err := tx.GetSession(ctx, j.SessionID)
	if err != nil {
		return j, err
	}
	t, err := loadTaskTarget(ctx, tx, j.TargetKind, j.BotID, j.MachineID, j.Runtime)
	if err != nil {
		return j, err
	}
	if j.WorkflowID != "" {
		if err := s.finishTaskStep(ctx, tx, &j, t, post); err != nil {
			return j, err
		}
	}
	if err := s.queueSessionInputsFor(ctx, tx, j.OwnerID, ses, post); err != nil {
		return j, err
	}
	cancelled := j
	post.add(func() {
		ctx := context.WithoutCancel(ctx)
		if ses.Live && s.online(j.MachineID) {
			_ = s.closeSession(ctx, j.MachineID, cancelled.SessionID)
		}
		s.publishTask(ctx, cancelled)
		if cancelled.WorkflowID != "" {
			s.wakeWorkflow(cancelled.WorkflowID)
		}
	})
	if mode := cancelMode(j, a.Kind); mode != "" {
		head := fmt.Sprintf("[task %s] %s: cancelled by the user", taskTag(j), t.label())
		return j, s.taskReport(ctx, tx, j, "Cancelled by the user", head, mode, post)
	}
	return j, nil
}

func (s *Service) Tasks(ctx context.Context, a model.Actor, limit int) ([]protocol.Task, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	if a.Kind == model.AuthorDelegate {
		parent, err := delegationParent(ctx, s.store.Read, a)
		if err != nil {
			return nil, err
		}
		rows, err := s.store.Read.ListChildTasks(ctx, a.OwnerID, parent, model.Limit(limit))
		if err != nil {
			return nil, err
		}
		out := make([]protocol.Task, len(rows))
		for i, r := range rows {
			out[i] = model.WireTask(r.Task, r.BotName, r.MachineName, r.ProjectName)
		}
		return out, nil
	}
	rows, err := s.store.Read.ListTasks(ctx, a.OwnerID, model.Limit(limit))
	if err != nil {
		return nil, err
	}
	out := make([]protocol.Task, len(rows))
	for i, r := range rows {
		out[i] = model.WireTask(r.Task, r.BotName, r.MachineName, r.ProjectName)
	}
	return out, nil
}

func (s *Service) Task(ctx context.Context, a model.Actor, id string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	return ownedTask(ctx, s.store.Read, a, id)
}

func ownedTask(ctx context.Context, db *model.Queries, a model.Actor, id string) (model.Task, error) {
	var j model.Task
	var err error
	if num, ok := protocol.ParseTaskNumber(id); ok {
		j, err = db.GetTaskByNumber(ctx, a.OwnerID, num)
	} else {
		j, err = db.GetTask(ctx, id)
	}
	if err != nil {
		return model.Task{}, fmt.Errorf("task %s: %w", id, model.DBError(err))
	}
	if err := owned(a, j.OwnerID); err != nil {
		return model.Task{}, fmt.Errorf("task %s: %w", id, err)
	}
	if a.Kind == model.AuthorDelegate {
		parent, err := delegationParent(ctx, db, a)
		if err != nil {
			return model.Task{}, err
		}
		if j.WorkflowID != "" {
			w, err := db.GetWorkflow(ctx, j.WorkflowID)
			if err != nil || w.OwnerID != a.OwnerID || w.ParentSessionID != parent {
				return model.Task{}, errs.ErrNotFound
			}
		} else if j.ParentSessionID != parent {
			return model.Task{}, errs.ErrNotFound
		}
	}
	return j, nil
}

func taskTag(j model.Task) string {
	if j.Number > 0 {
		return fmt.Sprintf("%s %s", j.ID, j.Code())
	}
	return j.ID
}

func (s *Service) publishTask(ctx context.Context, j model.Task) {
	task := s.WireTask(ctx, j)
	s.publish(ctx, j.OwnerID, Event{Name: PushTask, Task: &task})
}

func (s *Service) WireTask(ctx context.Context, j model.Task) protocol.Task {
	names, _ := s.store.Read.GetTaskNames(ctx, j.ID)
	return model.WireTask(j, names.BotName, names.MachineName, names.ProjectName)
}

func applyTaskEvent(j *model.Task, ev protocol.Event) bool {
	if j.State == model.TaskCancelled {
		return false
	}
	switch s := protocol.StateOf(ev.Update).(type) {
	case acp.StateUpdateRunning:
		j.State, j.Error = model.TaskRunning, ""
		return true
	case acp.StateUpdateIdle:
		switch end := s.Value.(type) {
		case acp.IdleStateUpdateEndTurn:
			j.State = model.TaskDone
			if answer, ok := protocol.Answer(end); ok {
				j.Result = answer
			}
		case acp.IdleStateUpdateCancelled:
			j.State, j.Result, j.Error = model.TaskFailed, "", "interrupted"
		case acp.IdleStateUpdateError:
			j.State, j.Result, j.Error = model.TaskFailed, "", "turn failed"
			if end.Error != nil && end.Error.Message != "" {
				j.Error = end.Error.Message
			}
		default:
			j.State, j.Result, j.Error = model.TaskFailed, "", "runtime stopped: "+s.Value.Tag()
		}
		return true
	}
	switch u := ev.Update.(type) {
	case acp.SessionUpdateSessionInfoUpdate:
		raw, ok := u.Title.Get()
		if !ok {
			return false
		}
		title := cleanSessionTitle(raw)
		if title == "" || title == j.Title {
			return false
		}
		j.Title = title
		return true
	case acp.SessionUpdateAgentMessage:
		text := protocol.Text(u.Content.Or(nil))
		if j.State == model.TaskRunning && strings.TrimSpace(text) != "" {
			j.Result = text
			return true
		}
	case acp.SessionUpdateNotice:
		if protocol.NoticeCode(u) != protocol.NoticeInputDropped || j.State == model.TaskRunning || j.State == model.TaskFailed {
			return false
		}
		j.State, j.Result, j.Error = model.TaskFailed, "", u.Title
		return true
	case acp.SessionUpdateCustom:
		if l, _ := protocol.LifecycleOf(ev.Update); l.Kind == protocol.LifecycleExited && !j.State.Terminal() {
			j.State, j.Result, j.Error = model.TaskFailed, "", "runtime process exited"
			if l.Reason != "" {
				j.Error += ": " + l.Reason
			}
			return true
		}
	}
	return false
}

const maxSessionTitleRunes = 120

func cleanSessionTitle(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' {
			return ' '
		}
		return r
	}, raw)
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return ""
	}
	return clip(strings.Join(fields, " "), maxSessionTitleRunes)
}
