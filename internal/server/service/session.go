package service

import (
	"context"
	"fmt"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func SessionStateChanged(ctx context.Context, machineID string, r protocol.SessionStateReport) error {
	var post afterCommit
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		ses, err := sessionOn(ctx, tx, machineID, r.SessionID)
		if err != nil {
			return err
		}
		ses.State, ses.UpdatedAt = r.State, clock()
		ses.Live = r.State != protocol.SessionExited && r.State != model.SessionStopped
		if !ses.Live {
			ses.State = model.SessionStopped
		}
		if r.Ref != nil {
			ses.Ref.SessionRef = r.Ref
		}
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		return queueChatUpdate(ctx, tx, ses, &post)
	})
	if err == nil {
		post.run()
		Wake()
	}
	return err
}

func SessionEvent(ctx context.Context, machineID string, se protocol.SessionEvent) error {
	ev := se.Event
	var (
		owner string
		note  protocol.SessionEventNote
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
		note = protocol.SessionEventNote{SessionID: ses.ID, Agent: ag.Name, TaskID: ses.TaskID, Super: ag.Role == model.RoleSuper, Event: ev}
		if protocol.ChannelOf(ev.Update) != protocol.ChannelReliable {
			return nil
		}
		if fresh, err = tx.AddSessionEvent(ctx, ev); err != nil || !fresh {
			return err
		}
		now := clock()
		ses.LastSeq = max(ses.LastSeq, int64(ev.Seq))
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
		j, err := tx.GetTask(ctx, ses.TaskID)
		if err != nil {
			return err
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
			return taskFinished(ctx, tx, j, ag, &post)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if fresh {
		Publish(ctx, owner, PushSession, note)
	}
	post.run()
	if task != nil {
		Publish(ctx, owner, PushTask, wireTask(ctx, *task))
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

func SessionEvents(ctx context.Context, a model.Actor, sessionID string, after int64, limit int) ([]model.EventPayload, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	var out []model.EventPayload
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		if _, _, _, err := ownedSession(ctx, tx, a, sessionID); err != nil {
			return err
		}
		var err error
		out, err = tx.ListSessionEvents(ctx, sessionID, after, model.Limit(limit))
		return err
	})
	return out, err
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
			if err := tx.DeleteMessage(ctx, m.OwnerID, in.MessageID); err != nil {
				return err
			}
			msgID := in.MessageID
			owner := m.OwnerID
			post.add(func() {
				Publish(context.WithoutCancel(ctx), owner, PushMessageDeleted, protocol.MessageDeleted{ID: msgID})
			})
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
