package service

import (
	"context"

	"github.com/austiecodes/solax/internal/server/model"
)

func (s *Service) InterruptTask(ctx context.Context, a model.Actor, taskID string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j   model.Task
		ses model.Session
	)
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		var err error
		if j, err = ownedTask(ctx, tx, a, taskID); err != nil || j.State != model.TaskRunning {
			return err
		}
		ses, err = tx.GetSession(ctx, j.SessionID)
		return err
	})
	if err != nil || j.State != model.TaskRunning || !ses.Live || !s.online(ses.MachineID) {
		return j, err
	}
	return j, s.sendInterrupt(ctx, ses.MachineID, ses.ID)
}
