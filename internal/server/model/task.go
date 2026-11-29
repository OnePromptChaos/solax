package model

import (
	"context"
	"time"
)

type TaskState string

const (
	TaskQueued    TaskState = "queued"
	TaskRunning   TaskState = "running"
	TaskDone      TaskState = "done"
	TaskFailed    TaskState = "failed"
	TaskCancelled TaskState = "cancelled"
)

func (s TaskState) Terminal() bool { return s == TaskDone || s == TaskFailed || s == TaskCancelled }

type Task struct {
	ID          ID
	OwnerID     ID
	AgentID     ID
	ProjectID   ID
	SessionID   ID
	RequestedBy AuthorKind
	TurnBy      AuthorKind
	WorkflowID  ID
	Title       string
	Prompt      string
	State       TaskState
	Result      string
	Error       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const taskCols = `id, owner_id, agent_id, project_id, session_id, requested_by, turn_by, workflow_id, title, prompt, state, result, error, created_at, updated_at`

func GetTask(ctx context.Context, db Querier, id ID) (Task, error) {
	return scanTask(db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
}

func SaveTask(ctx context.Context, db Executor, j Task) error {
	_, err := exec(ctx, db, `INSERT INTO tasks(`+taskCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET turn_by = excluded.turn_by, state = excluded.state, result = excluded.result, error = excluded.error,
			title = excluded.title, updated_at = excluded.updated_at`,
		j.ID, j.OwnerID, j.AgentID, j.ProjectID, j.SessionID, j.RequestedBy, j.TurnBy, j.WorkflowID, j.Title, j.Prompt, j.State, j.Result, j.Error,
		ms(j.CreatedAt), ms(j.UpdatedAt))
	return err
}

func ListTasks(ctx context.Context, db Querier, ownerID ID, limit int) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		ownerID, limitOr(limit))
	return collect(rows, err, scanTask)
}

func scanTask(s scanner) (Task, error) {
	var j Task
	var by, turn, state string
	var created, updated int64
	if err := s.Scan(&j.ID, &j.OwnerID, &j.AgentID, &j.ProjectID, &j.SessionID, &by, &turn, &j.WorkflowID, &j.Title, &j.Prompt, &state, &j.Result, &j.Error, &created, &updated); err != nil {
		return j, mapErr(err)
	}
	j.RequestedBy, j.TurnBy, j.State, j.CreatedAt, j.UpdatedAt = AuthorKind(by), AuthorKind(turn), TaskState(state), tm(created), tm(updated)
	return j, nil
}

func ListWorkflowTasks(ctx context.Context, db Querier, workflowID ID) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE workflow_id = ? ORDER BY created_at, id`, workflowID)
	return collect(rows, err, scanTask)
}
