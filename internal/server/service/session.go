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
	Event     protocol.Event
}

func SessionEvent(ctx context.Context, machineID string, ev protocol.Event) error {
	var (
		owner          string
		note           RuntimeEvent
		task           *model.Task
		becameTerminal bool
		fresh          = true
		wake           bool
		post           afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post, task, wake, becameTerminal = nil, nil, false, false
		ses, err := sessionOn(ctx, tx, machineID, string(ev.SessionID))
		if err != nil {
			return err
		}
		m, err := tx.GetMachine(ctx, machineID)
		if err != nil {
			return err
		}
		owner = m.OwnerID
		note = RuntimeEvent{SessionID: ses.ID, TaskID: ses.TaskID, Event: ev}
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
		switch u := ev.Update.(type) {
		case acp.SessionUpdateStateUpdate:
			switch u.Value.(type) {
			case acp.StateUpdateRunning:
				ses.State = protocol.SessionBusy
			case acp.StateUpdateIdle:
				ses.State, wake = protocol.SessionIdle, true
				if consumed, err = tx.ConsumeSentInputs(ctx, ses.ID); err != nil {
					return err
				}
			}
		case acp.SessionUpdateUserMessage:
			if _, err := repositionBatchPrompts(ctx, tx, m.OwnerID, ses, string(u.MessageID)); err != nil {
				return err
			}
			if consumed, err = tx.ConsumeInputsByBatch(ctx, ses.ID, string(u.MessageID)); err != nil {
				return err
			}
		case acp.SessionUpdateCustom:
			l, _ := protocol.LifecycleOf(ev.Update)
			switch l.Kind {
			case protocol.LifecycleStarted:
				ses.State, ses.Live = protocol.SessionIdle, true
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
				ses.TokenEpoch++
				ses.State, ses.Live, wake = model.SessionStopped, false, true
				if consumed, err = tx.ConsumeSentInputs(ctx, ses.ID); err != nil {
					return err
				}
			}
		}
		ses.UpdatedAt = now
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		if consumed > 0 {
			if err := queueSessionInputsFor(ctx, tx, m.OwnerID, ses, &post); err != nil {
				return err
			}
		}
		if ses.TaskID == "" {
			if u, ok := ev.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				if raw, ok := u.Title.Get(); ok {
					if title := cleanSessionTitle(raw); title != "" {
						ch, err := tx.GetChatBySession(ctx, ses.ID)
						if err != nil && !errors.Is(err, sql.ErrNoRows) {
							return err
						}
						if err == nil && ch.Title != title {
							if err := tx.UpdateChat(ctx, title, now, ch.ID); err != nil {
								return err
							}
						}
					}
				}
			}
			return nil
		}
		wasTerminal := j.State.Terminal()
		if changed := applyTaskEvent(&j, ev); !changed {
			return nil
		}
		j.UpdatedAt = now
		if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
			return err
		}
		task = &j
		becameTerminal = !wasTerminal && j.State.Terminal()
		if becameTerminal {
			t, err := loadTaskTarget(ctx, tx, j.TargetKind, j.BotID, j.MachineID, j.Runtime)
			if err != nil {
				return err
			}
			if j.WorkflowID != "" {
				if err := finishTaskStep(ctx, tx, task, t, &post); err != nil || !task.State.Terminal() {
					return err
				}
			}
			return taskFinished(ctx, tx, j, t, &post)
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
		if becameTerminal {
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
	if ses.MachineID != machineID {
		return model.Session{}, fmt.Errorf("session %s: %w", sessionID, errs.ErrForbidden)
	}
	return ses, nil
}

// repositionBatchPrompts moves submit-time user_message events for inputs in
// the consumed batch to the end of public_events when earlier turn activity
// already appeared after them. This keeps queued and steered prompts in true
// conversation order for both live subscribers and future replays.
func repositionBatchPrompts(ctx context.Context, tx *model.Queries, ownerID string, ses model.Session, ref string) (bool, error) {
	if ref == "" {
		return false, nil
	}
	inputs, err := tx.ListBatchInputs(ctx, ses.ID, ref)
	if err != nil || len(inputs) == 0 {
		return false, err
	}
	if ses.TaskID == "" {
		return false, nil
	}
	publicID := protocol.PublicSessionID("task", ses.TaskID)
	keys := make([]string, 0, len(inputs))
	for _, in := range inputs {
		keys = append(keys, "prompt/"+in.ID)
	}
	if len(keys) == 0 {
		return false, nil
	}
	rows := make([]model.GetPublicEventBySourceKeyRow, 0, len(keys))
	var minSeq int64
	for _, key := range keys {
		row, err := tx.GetPublicEventBySourceKey(ctx, ownerID, publicID, key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return false, err
		}
		if minSeq == 0 || row.Seq < minSeq {
			minSeq = row.Seq
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return false, nil
	}
	behind, err := tx.HasPublicTurnActivityAfter(ctx, ownerID, publicID, minSeq)
	if err != nil || !behind {
		return false, err
	}
	for _, row := range rows {
		if err := tx.DeletePublicEventBySourceKey(ctx, ownerID, publicID, row.SourceKey); err != nil {
			return false, err
		}
		if err := tx.AppendPublicEvent(ctx, ownerID, publicID, row.SourceKey, row.Payload); err != nil {
			return false, err
		}
	}
	return true, nil
}

func SessionInputs(ctx context.Context, a model.Actor, sessionID string) ([]protocol.PendingInput, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	var out []protocol.PendingInput
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		if _, _, err := ownedSession(ctx, tx, a, sessionID); err != nil {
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
		ses, m, err := ownedSession(ctx, tx, a, sessionID)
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
			return fmt.Errorf("%w: input already sent to the runtime", errs.ErrConflict)
		}
		n, err := tx.DeletePendingInput(ctx, inputID, sessionID)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: input already sent to the runtime", errs.ErrConflict)
		}
		return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, &post)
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
		ses, m, err := ownedSession(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		if !ses.Live || ses.State != protocol.SessionBusy {
			return fmt.Errorf("%w: session is not running", errs.ErrConflict)
		}
		if !runtimeCaps(m, ses.Runtime).Native[protocol.ModeSteer] {
			return fmt.Errorf("%w: runtime %s does not support steering", errs.ErrConflict, ses.Runtime)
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
			return fmt.Errorf("%w: input already sent to the runtime", errs.ErrConflict)
		}
		cmds, err := commandsFor(ctx, tx, ses.MachineID, ses.Runtime, sessionID)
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
			return fmt.Errorf("%w: input already sent to the runtime", errs.ErrConflict)
		}
		return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, &post)
	})
	if err == nil {
		post.run()
		Wake()
	}
	return err
}

func ownedSession(ctx context.Context, db *model.Queries, a model.Actor, sessionID string) (model.Session, model.Machine, error) {
	ses, m, err := lookupSession(ctx, db, a, sessionID)
	if err == nil && (ses.Closed || ses.TaskID == "") {
		err = errs.ErrNotFound
	}
	return ses, m, err
}

func lookupSession(ctx context.Context, db *model.Queries, a model.Actor, sessionID string) (model.Session, model.Machine, error) {
	ses, err := db.GetSession(ctx, sessionID)
	if err != nil {
		return model.Session{}, model.Machine{}, err
	}
	m, err := db.GetMachine(ctx, ses.MachineID)
	if err != nil {
		return model.Session{}, model.Machine{}, err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return model.Session{}, model.Machine{}, err
	}
	if a.Kind == model.AuthorDelegate {
		if _, err := ownedTask(ctx, db, a, ses.TaskID); err != nil {
			return model.Session{}, model.Machine{}, err
		}
	}
	return ses, m, nil
}

func wirePendingInputs(ins []model.Input) []protocol.PendingInput {
	out := make([]protocol.PendingInput, len(ins))
	for i, in := range ins {
		out[i] = model.WirePendingInput(in)
	}
	return out
}

func queueSessionInputs(ctx context.Context, tx *model.Queries, ses model.Session, post *afterCommit) error {
	m, err := tx.GetMachine(ctx, ses.MachineID)
	if err != nil {
		return err
	}
	return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, post)
}

func queueSessionInputsFor(ctx context.Context, tx *model.Queries, owner string, ses model.Session, post *afterCommit) error {
	ins, err := tx.ListStagedInputs(ctx, ses.ID)
	if err != nil {
		return err
	}
	note := protocol.SessionInputsNote{
		SessionID: ses.ID,
		TaskID:    ses.TaskID,
		Inputs:    wirePendingInputs(ins),
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), owner, PushSessionInputs, note) })
	return nil
}
