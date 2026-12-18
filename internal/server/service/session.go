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

type RuntimeEvent struct {
	SessionID string
	TaskID    string
	Super     bool
	Event     protocol.Event
}

func SessionEvent(ctx context.Context, machineID string, ev protocol.Event) error {
	var (
		owner string
		note  RuntimeEvent
		task  *model.Task
		fresh = true
		wake  bool
		post  afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post, task, wake = nil, nil, false
		ses, err := sessionOn(ctx, tx, machineID, string(ev.SessionID))
		if err != nil {
			return err
		}
		ag, err := tx.GetAgent(ctx, ses.AgentID)
		if err != nil {
			return err
		}
		m, err := tx.GetMachine(ctx, machineID)
		if err != nil {
			return err
		}
		owner = m.OwnerID
		note = RuntimeEvent{SessionID: ses.ID, TaskID: ses.TaskID, Super: ag.Role == model.RoleSuper, Event: ev}
		if protocol.ChannelOf(ev.Update) != protocol.ChannelReliable {
			return nil
		}
		if fresh, err = tx.AddSessionEvent(ctx, ev); err != nil || !fresh {
			return err
		}
		ses.LastSeq = max(ses.LastSeq, int64(ev.Seq))
		var j model.Task
		if ses.TaskID != "" {
			if j, err = tx.GetTask(ctx, ses.TaskID); err != nil {
				return err
			}
			if j.WorkflowID != "" {
				ok, err := matchStepTurn(ctx, tx, j.ID, ev)
				if err != nil {
					return err
				}
				if !ok {
					return tx.SaveSession(ctx, model.SaveSessionParams(ses))
				}
			}
		}
		now := clock()
		var consumed int64
		var stateChanged bool
		switch u := ev.Update.(type) {
		case acp.SessionUpdateStateUpdate:
			switch u.Value.(type) {
			case acp.StateUpdateRunning:
				ses.State, stateChanged = protocol.SessionBusy, true
			case acp.StateUpdateIdle:
				ses.State, wake, stateChanged = protocol.SessionIdle, true, true
				if consumed, err = tx.ConsumeSentInputs(ctx, ses.ID); err != nil {
					return err
				}
			}
		case acp.SessionUpdateUserMessage:
			if err := repositionBatchPrompts(ctx, tx, m.OwnerID, ses, string(u.MessageID)); err != nil {
				return err
			}
			if consumed, err = tx.ConsumeInputsByBatch(ctx, ses.ID, string(u.MessageID)); err != nil {
				return err
			}
		case acp.SessionUpdateCustom:
			l, _ := protocol.LifecycleOf(ev.Update)
			switch l.Kind {
			case protocol.LifecycleStarted:
				ses.State, ses.Live, stateChanged = protocol.SessionIdle, true, true
				if l.Ref != nil {
					ses.Ref.SessionRef = l.Ref
				}
			case protocol.LifecycleUpdated:
				if l.Ref != nil && l.Ref.NativeID != "" {
					ses.Ref.SessionRef = l.Ref
				}
			case protocol.LifecycleReset:
				if l.Ref != nil {
					ses.Ref.SessionRef = l.Ref
				}
			case protocol.LifecycleExited:
				ses.State, ses.Live, wake, stateChanged = model.SessionStopped, false, true, true
				if consumed, err = tx.ConsumeSentInputs(ctx, ses.ID); err != nil {
					return err
				}
			}
		}
		ses.UpdatedAt = now
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		switch {
		case consumed > 0:
			if err := queueSessionInputsFor(ctx, tx, m.OwnerID, ses, ag, &post); err != nil {
				return err
			}
		case stateChanged:
			if err := queueChatUpdate(ctx, tx, ses, &post); err != nil {
				return err
			}
		}
		if ses.TaskID == "" {
			return superEvent(ctx, tx, ses, ev, &post)
		}
		if changed := applyTaskEvent(&j, ev); !changed {
			return nil
		}
		j.UpdatedAt = now
		if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
			return err
		}
		task = &j
		if j.State.Terminal() {
			if j.WorkflowID != "" {
				if err := finishTaskStep(ctx, tx, task, ag, &post); err != nil || !task.State.Terminal() {
					return err
				}
			}
			return taskFinished(ctx, tx, j, ag, &post)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if fresh {
		Publish(ctx, owner, RuntimeUpdate, note)
	}
	post.run()
	if task != nil {
		Publish(ctx, owner, PushTask, WireTask(ctx, *task))
		if task.State.Terminal() {
			wake = true
		}
	}
	if wake {
		Wake()
	}
	return nil
}

func sessionOn(ctx context.Context, db *model.Queries, machineID, sessionID string) (model.Session, error) {
	ses, err := db.GetSession(ctx, sessionID)
	if err != nil {
		return model.Session{}, fmt.Errorf("session %s: %w", sessionID, err)
	}
	ag, err := db.GetAgent(ctx, ses.AgentID)
	if err != nil {
		return model.Session{}, err
	}
	if ag.MachineID != machineID {
		return model.Session{}, fmt.Errorf("session %s: %w", sessionID, errs.ErrForbidden)
	}
	return ses, nil
}

// repositionBatchPrompts moves submit-time user_message events for inputs in
// the consumed batch to the end of public_events when earlier turn activity
// already appeared after them. This keeps queued and steered prompts in true
// conversation order for both live subscribers and future replays.
func repositionBatchPrompts(ctx context.Context, tx *model.Queries, ownerID string, ses model.Session, ref string) error {
	if ref == "" {
		return nil
	}
	inputs, err := tx.ListBatchInputs(ctx, ses.ID, ref)
	if err != nil || len(inputs) == 0 {
		return err
	}
	var publicID string
	keys := make([]string, 0, len(inputs))
	if ses.TaskID != "" {
		publicID = protocol.PublicSessionID("task", ses.TaskID)
		for _, in := range inputs {
			keys = append(keys, "prompt/"+in.ID)
		}
	} else {
		chat, err := tx.GetChatBySession(ctx, ses.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || chat.OwnerID != ownerID {
			return err
		}
		publicID = protocol.PublicSessionID("chat", chat.ID)
		for _, in := range inputs {
			if in.MessageID != "" {
				keys = append(keys, "message/"+in.MessageID)
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	rows := make([]model.GetPublicEventBySourceKeyRow, 0, len(keys))
	var minSeq int64
	for _, key := range keys {
		row, err := tx.GetPublicEventBySourceKey(ctx, ownerID, publicID, key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if minSeq == 0 || row.Seq < minSeq {
			minSeq = row.Seq
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	behind, err := tx.HasPublicTurnActivityAfter(ctx, ownerID, publicID, minSeq)
	if err != nil || !behind {
		return err
	}
	for _, row := range rows {
		if err := tx.DeletePublicEventBySourceKey(ctx, ownerID, publicID, row.SourceKey); err != nil {
			return err
		}
		if err := tx.AppendPublicEvent(ctx, ownerID, publicID, row.SourceKey, row.Payload); err != nil {
			return err
		}
	}
	return nil
}

func SessionInputs(ctx context.Context, a model.Actor, sessionID string) ([]protocol.PendingInput, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	var out []protocol.PendingInput
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		if _, _, _, err := ownedSession(ctx, tx, a, sessionID); err != nil {
			return err
		}
		ins, err := tx.ListStagedInputs(ctx, sessionID)
		if err != nil {
			return err
		}
		out = wirePendingInputs(ins)
		return nil
	})
	return out, err
}

func CancelSessionInput(ctx context.Context, a model.Actor, sessionID, inputID string) error {
	if err := requireManager(a); err != nil {
		return err
	}
	var post afterCommit
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		ses, ag, m, err := ownedSession(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		in, err := tx.GetInput(ctx, inputID)
		if err != nil {
			return err
		}
		if in.SessionID != sessionID {
			return errs.ErrNotFound
		}
		if in.Author == model.AuthorWorkflow {
			return fmt.Errorf("%w: workflow input belongs to an active step", errs.ErrConflict)
		}
		if in.Sent || in.Batch != "" {
			return fmt.Errorf("%w: input already sent to the agent", errs.ErrConflict)
		}
		n, err := tx.DeletePendingInput(ctx, inputID, sessionID)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: input already sent to the agent", errs.ErrConflict)
		}
		if in.MessageID != "" {
			msg, err := tx.GetMessage(ctx, in.MessageID)
			if err != nil {
				return err
			}
			if err := owned(a, msg.OwnerID); err != nil {
				return err
			}
			if err := tx.DeleteMessage(ctx, m.OwnerID, in.MessageID); err != nil {
				return err
			}
		}
		return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, ag, &post)
	})
	if err == nil {
		post.run()
	}
	return err
}

func SteerSessionInput(ctx context.Context, a model.Actor, sessionID, inputID string) error {
	if err := requireManager(a); err != nil {
		return err
	}
	var post afterCommit
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		ses, ag, m, err := ownedSession(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		if !ses.Live || ses.State != protocol.SessionBusy {
			return fmt.Errorf("%w: session is not running", errs.ErrConflict)
		}
		if !runtimeCaps(m, ag.Runtime).Native[protocol.ModeSteer] {
			return fmt.Errorf("%w: runtime %s does not support steering", errs.ErrConflict, ag.Runtime)
		}
		in, err := tx.GetInput(ctx, inputID)
		if err != nil {
			return err
		}
		if in.SessionID != sessionID {
			return errs.ErrNotFound
		}
		if in.Author == model.AuthorWorkflow {
			return fmt.Errorf("%w: workflow input belongs to an active step", errs.ErrConflict)
		}
		if in.Sent || in.Batch != "" {
			return fmt.Errorf("%w: input already sent to the agent", errs.ErrConflict)
		}
		cmds, err := commandsFor(ctx, tx, ag, sessionID)
		if err != nil {
			return err
		}
		if isCommand(cmds, in.Mode, in.Text) {
			return fmt.Errorf("%w: slash commands cannot steer a running turn", errs.ErrConflict)
		}
		n, err := tx.PromotePendingInput(ctx, protocol.ModeSteer, inputID, sessionID)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: input already sent to the agent", errs.ErrConflict)
		}
		return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, ag, &post)
	})
	if err == nil {
		post.run()
		Wake()
	}
	return err
}

func ownedSession(ctx context.Context, db *model.Queries, a model.Actor, sessionID string) (model.Session, model.Agent, model.Machine, error) {
	ses, err := db.GetSession(ctx, sessionID)
	if err != nil {
		return model.Session{}, model.Agent{}, model.Machine{}, err
	}
	ag, err := db.GetAgent(ctx, ses.AgentID)
	if err != nil {
		return model.Session{}, model.Agent{}, model.Machine{}, err
	}
	m, err := db.GetMachine(ctx, ag.MachineID)
	if err != nil {
		return model.Session{}, model.Agent{}, model.Machine{}, err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return model.Session{}, model.Agent{}, model.Machine{}, err
	}
	return ses, ag, m, nil
}

func wirePendingInputs(ins []model.Input) []protocol.PendingInput {
	out := make([]protocol.PendingInput, len(ins))
	for i, in := range ins {
		out[i] = model.WirePendingInput(in)
	}
	return out
}

func queueSessionInputs(ctx context.Context, tx *model.Queries, ses model.Session, post *afterCommit) error {
	ag, err := tx.GetAgent(ctx, ses.AgentID)
	if err != nil {
		return err
	}
	m, err := tx.GetMachine(ctx, ag.MachineID)
	if err != nil {
		return err
	}
	return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, ag, post)
}

func queueSessionInputsFor(ctx context.Context, tx *model.Queries, owner string, ses model.Session, ag model.Agent, post *afterCommit) error {
	ins, err := tx.ListStagedInputs(ctx, ses.ID)
	if err != nil {
		return err
	}
	note := protocol.SessionInputsNote{
		SessionID: ses.ID,
		TaskID:    ses.TaskID,
		Super:     ag.Role == model.RoleSuper,
		Inputs:    wirePendingInputs(ins),
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), owner, PushSessionInputs, note) })
	return queueChatUpdate(ctx, tx, ses, post)
}
