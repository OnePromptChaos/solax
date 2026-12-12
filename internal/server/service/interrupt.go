package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

// InterruptSuperChat stops a chat. It interrupts the live session. When
// the agent does not work on a turn, it also unqueues the inputs, so that
// no new turn starts. A working agent keeps its staged inputs.
func InterruptSuperChat(ctx context.Context, a model.Actor, chatID model.ID) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	var (
		ag   model.Agent
		ses  model.Session
		post afterCommit
	)
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		post, ses = nil, model.Session{}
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
		if ag, err = model.GetAgent(ctx, tx, ses.AgentID); err != nil {
			return err
		}
		busy, _, err := chatActivity(ctx, tx, ses)
		if err != nil {
			return err
		}
		if busy && Online(ag.MachineID) {
			return nil
		}
		msgs, err := model.UnqueueInputs(ctx, tx, ses.ID)
		if err != nil {
			return err
		}
		for _, id := range msgs {
			if err := model.DeleteMessage(ctx, tx, chat.OwnerID, id); err != nil {
				return err
			}
			post.add(func() {
				Publish(context.WithoutCancel(ctx), chat.OwnerID, PushMessageDeleted, protocol.MessageDeleted{ID: string(id)})
			})
		}
		return queueSessionInputsFor(ctx, tx, chat.OwnerID, ses, ag, &post)
	})
	if err != nil || ses.ID == "" {
		return err
	}
	post.run()
	if !ses.Live || !Online(ag.MachineID) {
		return nil
	}
	return SendInterrupt(ctx, ag.MachineID, ses.ID)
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
	if err != nil || j.State != model.TaskRunning || !ses.Live || !Online(ag.MachineID) {
		return j, err
	}
	return j, SendInterrupt(ctx, ag.MachineID, ses.ID)
}

func SendInterrupt(ctx context.Context, machineID, sessionID model.ID) error {
	in := protocol.Input{Mode: protocol.ModeInterrupt, PromptRequest: acp.PromptRequest{SessionID: acp.SessionID(sessionID)}}
	env := protocol.Envelope{Type: protocol.TypeSessionDeliver, Payload: mustJSON(in)}
	ack, err := Send(ctx, machineID, env)
	if err != nil {
		return err
	}
	if !ack.OK {
		return fmt.Errorf("%w: interrupt: %s", errs.ErrUnavailable, ack.Error)
	}
	return nil
}
