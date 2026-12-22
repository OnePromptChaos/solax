package service

import (
	"context"

	"github.com/austiecodes/solax/internal/server/model"
)

func InterruptTask(ctx context.Context, a model.Actor, taskID string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j   model.Task
		ses model.Session
	)
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		var err error
		if j, err = ownedTask(ctx, tx, a, taskID); err != nil || j.State != model.TaskRunning {
			return err
		}
		ses, err = tx.GetSession(ctx, j.SessionID)
		return err
	})
	if err != nil || j.State != model.TaskRunning || !ses.Live || !Online(ses.MachineID) {
		return j, err
	}
	return j, SendInterrupt(ctx, ses.MachineID, ses.ID)
}
