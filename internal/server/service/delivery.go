package service

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Delivery struct {
	MachineID  string
	SlotKey    string
	SessionID  string
	Ensure     *protocol.SessionStart
	Model      string
	Effort     string
	SyncModel  bool
	SyncEffort bool
	Input      protocol.Input
	InputIDs   []string
}

func PendingDeliveries(ctx context.Context) ([]Delivery, error) {
	var out []Delivery
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		ids, err := tx.ListPendingSessions(ctx)
		if err != nil {
			return err
		}
		for _, sid := range ids {
			d, ok, err := planDelivery(ctx, tx, sid)
			if err != nil {
				return err
			}
			if ok {
				out = append(out, d)
			}
		}
		return nil
	})
	return out, err
}

func planDelivery(ctx context.Context, db *model.Queries, sid string) (Delivery, bool, error) {
	ses, err := db.GetSession(ctx, sid)
	if err != nil || ses.Closed {
		return Delivery{}, false, err
	}
	t, err := loadTaskTarget(ctx, db, ses.TargetKind, ses.BotID, ses.MachineID, ses.Runtime)
	if err != nil {
		return Delivery{}, false, err
	}
	m := t.Machine
	if (t.HasBot && t.Bot.Deleted) || !m.Online || m.State != model.MachineApproved || !Online(m.ID) {
		return Delivery{}, false, nil
	}
	pending, err := db.ListPendingInputs(ctx, sid)
	if err != nil || len(pending) == 0 {
		return Delivery{}, false, err
	}
	cmds, err := commandsFor(ctx, db, m.ID, t.Runtime, sid)
	if err != nil {
		return Delivery{}, false, err
	}
	ready := claimed(pending)
	if ses.Live && ses.State == protocol.SessionBusy {
		if !runtimeCaps(m, t.Runtime).Native[protocol.ModeSteer] {
			return Delivery{}, false, nil
		}
		ready = steerOnly(ready, cmds)
		if len(ready) == 0 {
			return Delivery{}, false, nil
		}
	}
	in, used, ok := batch(ready, cmds)
	if !ok {
		return Delivery{}, false, nil
	}
	d := Delivery{
		MachineID:  m.ID,
		SlotKey:    t.deliverySlotKey(),
		SessionID:  sid,
		Model:      cmp.Or(ses.Model, t.defaultModel()),
		Effort:     cmp.Or(ses.Effort, t.defaultEffort()),
		SyncModel:  ses.Model != "" || ses.ModelSeq > 0 || t.defaultModel() != "",
		SyncEffort: ses.Effort != "" || ses.EffortSeq > 0 || t.defaultEffort() != "",
		InputIDs:   used,
	}
	in.SetRef(used[0])
	in.SessionID = acp.SessionID(sid)
	d.Input = in
	if !ses.Live {
		ens, err := ensureFor(ctx, db, ses, t)
		if err != nil {
			return Delivery{}, false, err
		}
		d.Ensure = &ens
	}
	return d, true, nil
}

func claimed(pending []model.Input) []model.Input {
	i := slices.IndexFunc(pending, func(p model.Input) bool { return p.Batch != "" })
	if i < 0 {
		return pending
	}
	b := pending[i].Batch
	return slices.DeleteFunc(slices.Clone(pending), func(p model.Input) bool { return p.Batch != b })
}

func steerOnly(pending []model.Input, cmds []command.Command) []model.Input {
	var out []model.Input
	for _, p := range pending {
		if p.Mode == protocol.ModeSteer && !p.System && !isCommand(cmds, p.Mode, p.Text) {
			out = append(out, p)
		}
	}
	return out
}

func runtimeCaps(m model.Machine, kind protocol.Kind) protocol.Caps {
	for _, rt := range m.Runtimes {
		if rt.Kind == kind {
			return rt.Caps
		}
	}
	return protocol.Caps{}
}

var errStale = errors.New("delivery: plan is stale")

func Claim(ctx context.Context, d Delivery) (bool, error) {
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		n, err := tx.ClaimInputs(ctx, d.Input.Ref(), d.InputIDs)
		if err == nil && (n == 0 || n != int64(len(d.InputIDs))) {
			err = errStale
		}
		return err
	})
	if errors.Is(err, errStale) {
		return false, nil
	}
	return err == nil, err
}

// Held reports whether the inputs of d are still claimed. Stop releases
// the claim while the session starts.
func Held(ctx context.Context, d Delivery) (bool, error) {
	n, err := model.Read.CountHeldInputs(ctx, d.Input.Ref(), d.InputIDs)
	return n > 0 && n == int64(len(d.InputIDs)), model.DBError(err)
}

func ensureFor(ctx context.Context, db *model.Queries, ses model.Session, t resolvedTarget) (protocol.SessionStart, error) {
	role := protocol.RoleWorker
	j, err := db.GetTask(ctx, ses.TaskID)
	if err != nil {
		return protocol.SessionStart{}, err
	}
	if isProjectRoot(j) && j.State != model.TaskCancelled {
		role = protocol.RoleInteractive
	}
	ws, err := taskWorkspace(ctx, db, j)
	if err != nil {
		return protocol.SessionStart{}, err
	}
	ens := protocol.SessionStart{
		SessionID: ses.ID, TargetKind: t.Kind, Bot: t.Bot.Name, BotID: t.Bot.ID, SlotKey: t.slotKey(),
		Role: role, Task: ses.TaskID,
		Runtime: t.Runtime, Workspace: ws,
		Model:         cmp.Or(ses.Model, t.defaultModel()),
		Effort:        cmp.Or(ses.Effort, t.defaultEffort()),
		Options:       t.options(),
		Resume:        ses.Ref.SessionRef,
		Instructions:  t.instructions(),
		MaxConcurrent: t.maxConcurrent(),
		LastSeq:       uint64(ses.LastSeq),
	}
	tok, err := IssueToken(ctx, model.TokenRequest{
		OwnerID: t.Machine.OwnerID, Subject: t.subject(), SessionID: ses.ID, Task: ses.TaskID,
		Delegate: role == protocol.RoleInteractive, TokenEpoch: ses.TokenEpoch,
	})
	if err != nil {
		return ens, err
	}
	ens.AgentToken = tok
	return ens, nil
}

// Delivered records a delivery. It reports stopped when Stop released the
// claim while the input was on the way, so the caller must interrupt the
// turn.
func Delivered(ctx context.Context, d Delivery) (stopped bool, err error) {
	var post afterCommit
	err = model.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		n, err := tx.MarkClaimSent(ctx, d.Input.Ref(), d.InputIDs)
		if err != nil {
			return err
		}
		stopped = n < int64(len(d.InputIDs))
		ses, err := tx.GetSession(ctx, d.SessionID)
		if err != nil {
			return err
		}
		ses.Live, ses.UpdatedAt = true, clock()
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		m, err := tx.GetMachine(ctx, ses.MachineID)
		if err != nil {
			return err
		}
		if !stopped && d.Input.Mode != protocol.ModeSteer {
			moved, err := repositionBatchPrompts(ctx, tx, m.OwnerID, ses, d.Input.Ref())
			if err != nil {
				return err
			}
			if moved && ses.TaskID != "" {
				j, err := tx.GetTask(ctx, ses.TaskID)
				if err != nil {
					return err
				}
				post.add(func() { publishTask(context.WithoutCancel(ctx), j) })
			}
		}
		return queueSessionInputsFor(ctx, tx, m.OwnerID, ses, &post)
	})
	if err == nil {
		post.run()
	}
	return stopped, err
}

func SessionLost(ctx context.Context, sessionID string) error {
	return model.Atomic(ctx, func(tx *model.Queries) error {
		ses, err := tx.GetSession(ctx, sessionID)
		if err != nil {
			return err
		}
		ses.Live, ses.State, ses.UpdatedAt = false, model.SessionStopped, clock()
		ses.TokenEpoch++
		return tx.SaveSession(ctx, model.SaveSessionParams(ses))
	})
}

func DeliveryFailed(ctx context.Context, sessionID, reason string) error {
	var task *model.Task
	var post afterCommit
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post, task = nil, nil
		ses, err := tx.GetSession(ctx, sessionID)
		if err != nil {
			return err
		}
		if ses.TaskID == "" {
			return nil
		}
		j, err := tx.GetTask(ctx, ses.TaskID)
		if err != nil {
			return err
		}
		if err := tx.RetireSessionInputs(ctx, sessionID); err != nil {
			return err
		}
		if err := queueSessionInputs(ctx, tx, ses, &post); err != nil {
			return err
		}
		t, err := loadTaskTarget(ctx, tx, j.TargetKind, j.BotID, j.MachineID, j.Runtime)
		if err != nil {
			return err
		}
		j.State, j.Error, j.UpdatedAt = model.TaskFailed, reason, clock()
		task = &j
		if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
			return err
		}
		if j.WorkflowID != "" {
			if err := finishTaskStep(ctx, tx, task, t, &post); err != nil {
				return err
			}
		}
		return taskFinished(ctx, tx, j, t, &post)
	})
	if err != nil {
		return err
	}
	post.run()
	if task != nil {
		Publish(ctx, task.OwnerID, PushTask, WireTask(ctx, *task))
		Wake()
	}
	return err
}
