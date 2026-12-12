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
func InterruptSuperChat(ctx context.Context, a model.Actor, chatID string) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	var (
		ag   model.Agent
		ses  model.Session
		post afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post, ses = nil, model.Session{}
		if _, err := tx.SuperAgent(ctx); err != nil {
			return err
		}
		var (
			chat model.Chat
			err  error
		)
		if chatID == "" {
			chat, err = tx.DefaultChat(ctx, a.OwnerID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
		} else if chat, err = tx.GetChat(ctx, chatID); err == nil {
			err = owned(a, chat.OwnerID)
		}
		if err != nil || chat.SessionID == "" {
			return err
		}
		ses, err = tx.GetSession(ctx, chat.SessionID)
		if errors.Is(err, sql.ErrNoRows) {
			ses = model.Session{}
			return nil
		}
		if err != nil {
			return err
		}
		if ag, err = tx.GetAgent(ctx, ses.AgentID); err != nil {
			return err
		}
		busy, _, err := chatActivity(ctx, tx, ses)
		if err != nil {
			return err
		}
		if busy && Online(ag.MachineID) {
			return nil
		}
		msgs, err := tx.DeletePendingUserInputs(ctx, ses.ID)
		if err != nil {
			return err
		}
		if err := tx.ReleasePendingInputs(ctx, ses.ID); err != nil {
			return err
		}
		for _, id := range msgs {
			if id == "" {
				continue
			}
			if err := tx.DeleteMessage(ctx, chat.OwnerID, id); err != nil {
				return err
			}
			post.add(func() {
				Publish(context.WithoutCancel(ctx), chat.OwnerID, PushMessageDeleted, protocol.MessageDeleted{ID: id})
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

func InterruptTask(ctx context.Context, a model.Actor, taskID string) (model.Task, error) {
	if err := requireManager(a); err != nil {
		return model.Task{}, err
	}
	var (
		j   model.Task
		ag  model.Agent
		ses model.Session
	)
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		var err error
		if j, err = ownedTask(ctx, tx, a, taskID); err != nil || j.State != model.TaskRunning {
			return err
		}
		if ag, err = tx.GetAgent(ctx, j.AgentID); err != nil {
			return err
		}
		ses, err = tx.GetSession(ctx, j.SessionID)
		return err
	})
	if err != nil || j.State != model.TaskRunning || !ses.Live || !Online(ag.MachineID) {
		return j, err
	}
	return j, SendInterrupt(ctx, ag.MachineID, ses.ID)
}

func SendInterrupt(ctx context.Context, machineID, sessionID string) error {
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
