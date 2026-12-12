package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func Dispatch(ctx context.Context, a model.Actor, agentRef, projectRef, prompt string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j        model.Task
		launched bool
	)
	err := model.Atomic(ctx, func(tx *model.Queries) (err error) {
		j, launched, err = dispatch(ctx, tx, a, agentRef, projectRef, prompt, "")
		return err
	})
	if err != nil {
		return model.Task{}, err
	}
	dispatched(ctx, j, launched)
	return j, nil
}

func dispatch(ctx context.Context, tx *model.Queries, a model.Actor, agentRef, projectRef, prompt, workflow string) (j model.Task, launched bool, err error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return model.Task{}, false, fmt.Errorf("%w: empty prompt", errs.ErrInvalid)
	}
	ag, err := resolveAgentRef(ctx, tx, a, agentRef)
	if err != nil {
		return model.Task{}, false, err
	}
	if ag.Role == model.RoleSuper {
		return model.Task{}, false, fmt.Errorf("%w: %q is the Super Agent; send it a message instead", errs.ErrInvalid, ag.Name)
	}
	if err := permitCommand(ctx, tx, ag, "", prompt); err != nil {
		return model.Task{}, false, err
	}
	title := clip(firstLine(prompt), 80)
	var p model.Project
	if strings.TrimSpace(projectRef) == "" {
		if p, err = launchProject(ctx, tx, a, ag, title); err != nil {
			return model.Task{}, false, err
		}
		launched = true
	} else if p, err = projectFor(ctx, tx, a, ag, projectRef); err != nil {
		return model.Task{}, false, err
	}
	num, err := tx.NextTaskNumber(ctx, a.OwnerID)
	if err != nil {
		return model.Task{}, false, err
	}
	var chatID string
	if a.Kind == model.AuthorSuper && a.SessionID != "" {
		if chatID, err = resolveChatID(ctx, tx, a.OwnerID, a.SessionID); err != nil {
			return model.Task{}, false, err
		}
	}
	now := clock()
	j = model.Task{
		ID: model.NewIDAt(model.PrefixTask, now), Number: int(num), OwnerID: a.OwnerID, AgentID: ag.ID, ProjectID: p.ID, SessionID: model.NewIDAt(model.PrefixSession, now),
		RequestedBy: a.Kind, TurnBy: a.Kind, WorkflowID: workflow, ChatID: chatID, Title: title, Prompt: prompt, State: model.TaskQueued,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.SaveSession(ctx, model.SaveSessionParams{ID: j.SessionID, AgentID: ag.ID, TaskID: j.ID, State: model.SessionStopped, UpdatedAt: now}); err != nil {
		return model.Task{}, false, err
	}
	if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
		return model.Task{}, false, err
	}
	return j, launched, tx.AddInput(ctx, model.AddInputParams{ID: model.NewIDAt(model.PrefixInput, now), SessionID: j.SessionID, Mode: protocol.ModePrompt, Author: a.Kind, Text: prompt, CreatedAt: now})
}

func projectFor(ctx context.Context, tx *model.Queries, a model.Actor, ag model.Agent, projectRef string) (model.Project, error) {
	p, err := resolveProjectRef(ctx, tx, a, projectRef)
	if err != nil {
		return model.Project{}, err
	}
	if _, err := projectWorkspace(p); err != nil {
		return model.Project{}, err
	}
	if p.MachineID != ag.MachineID {
		return model.Project{}, fmt.Errorf("agent %s in project %s: %w: the project is a folder on another machine. Give the task to an agent on that machine", ag.Name, p.Name, errs.ErrInvalid)
	}
	return p, nil
}

func dispatched(ctx context.Context, j model.Task, launched bool) {
	if launched {
		Publish(ctx, j.OwnerID, PushProjects, nil)
	}
	publishTask(ctx, j)
	Wake()
}

func FollowUp(ctx context.Context, a model.Actor, taskID, text string, mode protocol.InputMode) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j    model.Task
		post afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) (err error) {
		post = nil
		j, err = followUp(ctx, tx, a, taskID, text, mode, &post)
		return err
	})
	if err != nil {
		return model.Task{}, err
	}
	post.run()
	publishTask(ctx, j)
	Wake()
	return j, nil
}

func followUp(ctx context.Context, tx *model.Queries, a model.Actor, taskID, text string, mode protocol.InputMode, post *afterCommit) (model.Task, error) {
	text = strings.TrimSpace(text)
	if text == "" {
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
	if j.State == model.TaskCancelled {
		return model.Task{}, fmt.Errorf("%w: task %s is cancelled", errs.ErrConflict, j.ID)
	}
	ag, err := tx.GetAgent(ctx, j.AgentID)
	if err != nil {
		return model.Task{}, err
	}
	if err := permitCommand(ctx, tx, ag, j.SessionID, text); err != nil {
		return model.Task{}, err
	}
	mode = inputMode(j.State, mode)
	turnBy, note := turnAfterInput(j, a.Kind, mode)
	if note {
		if _, err := superInput(ctx, tx, j.OwnerID, j.ChatID, protocol.ModeNote, inputNote(j, ag.Name, mode, text)); err != nil {
			return model.Task{}, err
		}
	}
	now := clock()
	if j.State.Terminal() {
		j.State, j.Error = model.TaskQueued, ""
	}
	j.TurnBy, j.UpdatedAt = turnBy, now
	if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
		return model.Task{}, err
	}
	if err := tx.AddInput(ctx, model.AddInputParams{ID: model.NewIDAt(model.PrefixInput, now), SessionID: j.SessionID, Mode: mode, Author: a.Kind, Text: text, CreatedAt: now}); err != nil {
		return model.Task{}, err
	}
	ses, err := tx.GetSession(ctx, j.SessionID)
	if err != nil {
		return model.Task{}, err
	}
	return j, queueSessionInputsFor(ctx, tx, j.OwnerID, ses, ag, post)
}

func permitCommand(ctx context.Context, db *model.Queries, ag model.Agent, sessionID, text string) error {
	if _, _, ok := command.Parse(text); !ok {
		return nil
	}
	cmds, err := commandsFor(ctx, db, ag, sessionID)
	if err != nil {
		return err
	}
	if ag.Role != model.RoleSuper {
		if c, ok := command.SuperOnly(cmds, text); ok {
			return fmt.Errorf("%w: /%s is only for the Super Agent", errs.ErrForbidden, c.Name)
		}
	}
	if c, ok := command.Unsupported(cmds, text); ok {
		return fmt.Errorf("%w: /%s is not supported: %s", errs.ErrInvalid, c.Name, c.Unsupported)
	}
	return nil
}

func commandsFor(ctx context.Context, db *model.Queries, ag model.Agent, sessionID string) ([]command.Command, error) {
	if sessionID != "" {
		cmds, err := db.LastSessionCommands(ctx, sessionID)
		if err != nil || len(cmds) > 0 {
			return cmds, err
		}
	}
	m, err := db.GetMachine(ctx, ag.MachineID)
	if err != nil {
		return nil, err
	}
	for _, p := range m.Runtimes {
		if p.Kind == ag.Runtime {
			return p.Commands, nil
		}
	}
	return nil, nil
}

func CancelTask(ctx context.Context, a model.Actor, taskID string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j    model.Task
		post afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		var err error
		if j, err = ownedTask(ctx, tx, a, taskID); err != nil {
			return err
		}
		j, err = cancelTask(ctx, tx, a, j, &post)
		return err
	})
	if err != nil {
		return model.Task{}, err
	}
	post.run()
	return j, nil
}

func cancelTask(ctx context.Context, tx *model.Queries, a model.Actor, j model.Task, post *afterCommit) (model.Task, error) {
	if j.State.Terminal() && j.State != model.TaskDone {
		return j, nil
	}
	pending, err := tx.ListPendingInputs(ctx, j.SessionID)
	if err != nil {
		return j, err
	}
	ids := make([]string, len(pending))
	for i, in := range pending {
		ids[i] = in.ID
	}
	if err := tx.MarkInputsSent(ctx, ids); err != nil {
		return j, err
	}
	if err := tx.MarkInputsConsumed(ctx, ids); err != nil {
		return j, err
	}
	if _, err := tx.ConsumeSentInputs(ctx, j.SessionID); err != nil {
		return j, err
	}
	j.State, j.UpdatedAt = model.TaskCancelled, clock()
	if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
		return j, err
	}
	ses, err := tx.GetSession(ctx, j.SessionID)
	if err != nil {
		return j, err
	}
	ag, err := tx.GetAgent(ctx, j.AgentID)
	if err != nil {
		return j, err
	}
	if err := queueSessionInputsFor(ctx, tx, j.OwnerID, ses, ag, post); err != nil {
		return j, err
	}
	cancelled := j
	post.add(func() {
		ctx := context.WithoutCancel(ctx)
		if ses.Live && Online(ag.MachineID) {
			env := protocol.Envelope{Type: protocol.TypeSessionStop, Payload: mustJSON(protocol.SessionStop{SessionID: cancelled.SessionID, Reason: "task cancelled"})}
			_, _ = Send(ctx, ag.MachineID, env)
		}
		Publish(ctx, cancelled.OwnerID, PushTask, wireTask(ctx, cancelled))
		if cancelled.WorkflowID != "" {
			WakeWorkflow(cancelled.WorkflowID)
		}
	})
	if mode := cancelMode(j, a.Kind); mode != "" {
		head := fmt.Sprintf("[task %s] agent %s: cancelled by the user", taskTag(j), ag.Name)
		return j, toSuper(ctx, tx, model.Message{OwnerID: j.OwnerID, ChatID: j.ChatID, Text: head, Payload: model.MessagePayload{Update: taskChild(j, ag.Name)}}, "", mode, post)
	}
	return j, nil
}

func Tasks(ctx context.Context, a model.Actor, limit int) ([]model.Task, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	return model.Read.ListTasks(ctx, a.OwnerID, model.Limit(limit))
}

func Task(ctx context.Context, a model.Actor, id string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	return ownedTask(ctx, model.Read, a, id)
}

func ownedTask(ctx context.Context, db *model.Queries, a model.Actor, id string) (model.Task, error) {
	if num, ok := protocol.ParseTaskNumber(id); ok {
		j, err := db.GetTaskByNumber(ctx, a.OwnerID, num)
		if err != nil {
			return model.Task{}, fmt.Errorf("task %s: %w", id, model.DBError(err))
		}
		return j, nil
	}
	j, err := db.GetTask(ctx, id)
	if err != nil {
		return model.Task{}, fmt.Errorf("task %s: %w", id, model.DBError(err))
	}
	if err := owned(a, j.OwnerID); err != nil {
		return model.Task{}, fmt.Errorf("task %s: %w", id, err)
	}
	return j, nil
}

func taskTag(j model.Task) string {
	if j.Number > 0 {
		return fmt.Sprintf("%s %s", j.ID, j.Code())
	}
	return j.ID
}

func publishTask(ctx context.Context, j model.Task) {
	Publish(ctx, j.OwnerID, PushTask, wireTask(ctx, j))
}

func wireTask(ctx context.Context, j model.Task) protocol.Task {
	ag, _ := model.Read.GetAgent(ctx, j.AgentID)
	var project string
	if j.ProjectID != "" {
		p, _ := model.Read.GetProject(ctx, j.ProjectID)
		project = p.Name
	}
	return model.WireTask(j, ag.Name, project)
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
			j.State, j.Result, j.Error = model.TaskFailed, "", "agent stopped: "+s.Value.Tag()
		}
		return true
	}
	switch u := ev.Update.(type) {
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
			j.State, j.Result, j.Error = model.TaskFailed, "", "agent process exited"
			if l.Reason != "" {
				j.Error += ": " + l.Reason
			}
			return true
		}
	}
	return false
}
