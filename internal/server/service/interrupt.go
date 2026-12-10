package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func InterruptSuperChat(ctx context.Context, a model.Actor, chatID model.ID) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	var (
		ag  model.Agent
		ses model.Session
	)
	err := model.Snapshot(ctx, func(tx *sql.Tx) error {
		if _, err := superAgent(ctx, tx); err != nil {
			return err
		}
		var (
			chat model.Chat
			err  error
		)
		if chatID == "" {
			chat, err = model.DefaultChat(ctx, tx, a.OwnerID)
			if errors.Is(err, errs.ErrNotFound) {
				return nil
			}
		} else if chat, err = model.GetChat(ctx, tx, chatID); err == nil {
			err = owned(a, chat.OwnerID)
		}
		if err != nil || chat.SessionID == "" {
			return err
		}
		ses, err = model.GetSession(ctx, tx, chat.SessionID)
		if errors.Is(err, errs.ErrNotFound) {
			ses = model.Session{}
			return nil
		}
		if err != nil {
			return err
		}
		ag, err = model.GetAgent(ctx, tx, ses.AgentID)
		return err
	})
	if err != nil || ses.ID == "" {
		return err
	}
	if !ses.Live {
		if ses, err = cancelQueuedInputs(ctx, ses.ID); err != nil {
			return err
		}
	}
	return interrupt(ctx, ag, ses)
}

func cancelQueuedInputs(ctx context.Context, sessionID model.ID) (model.Session, error) {
	var (
		ses  model.Session
		post afterCommit
	)
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		post = nil
		var err error
		if ses, err = model.GetSession(ctx, tx, sessionID); err != nil || ses.Live {
			return err
		}
		ag, err := model.GetAgent(ctx, tx, ses.AgentID)
		if err != nil {
			return err
		}
		m, err := model.GetMachine(ctx, tx, ag.MachineID)
		if err != nil {
			return err
		}
		pending, err := model.ListPendingInputs(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		for _, in := range pending {
			if in.System || in.Batch != "" {
				continue
			}
			if _, err := cancelPendingInput(ctx, tx, m.OwnerID, in, &post); err != nil {
				return err
			}
		}
		return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, ag, &post)
	})
	if err == nil {
		post.run()
	}
	return ses, err
}

func InterruptTask(ctx context.Context, a model.Actor, taskID model.ID) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j   model.Task
		ag  model.Agent
		ses model.Session
	)
	err := model.Snapshot(ctx, func(tx *sql.Tx) error {
		var err error
		if j, err = ownedTask(ctx, tx, a, taskID); err != nil || j.State != model.TaskRunning {
			return err
		}
		if ag, err = model.GetAgent(ctx, tx, j.AgentID); err != nil {
			return err
		}
		ses, err = model.GetSession(ctx, tx, j.SessionID)
		return err
	})
	if err != nil || j.State != model.TaskRunning {
		return j, err
	}
	return j, interrupt(ctx, ag, ses)
}

func interrupt(ctx context.Context, ag model.Agent, ses model.Session) error {
	if !ses.Live || !Online(ag.MachineID) {
		return nil
	}
	env := protocol.Envelope{Type: protocol.TypeSessionDeliver, Payload: mustJSON(protocol.SessionDeliver{
		SessionID: string(ses.ID), Input: ir.Input{Mode: ir.ModeInterrupt},
	})}
	ack, err := Send(ctx, ag.MachineID, env)
	if err != nil {
		return err
	}
	if !ack.OK {
		return fmt.Errorf("%w: interrupt: %s", errs.ErrUnavailable, ack.Error)
	}
	return nil
}
