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

func (s *Service) PendingDeliveries(ctx context.Context) ([]Delivery, error) {
	var out []Delivery
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		ids, err := tx.ListPendingSessions(ctx)
		if err != nil {
			return err
		}
		for _, sid := range ids {
			d, ok, err := s.planDelivery(ctx, tx, sid)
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

func (s *Service) planDelivery(ctx context.Context, db *model.Queries, sid string) (Delivery, bool, error) {
	ses, err := db.GetSession(ctx, sid)
	if err != nil || ses.Closed {
		return Delivery{}, false, err
	}
	t, err := loadTaskTarget(ctx, db, ses.TargetKind, ses.BotID, ses.MachineID, ses.Runtime)
	if err != nil {
		return Delivery{}, false, err
	}
	m := t.Machine
	if (t.HasBot && t.Bot.Deleted) || !m.Online || m.State != model.MachineApproved || !s.online(m.ID) {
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
	effModel, effEffort := deliveryConfig(ses, t)
	d := Delivery{
		MachineID:  m.ID,
		SlotKey:    t.deliverySlotKey(),
		SessionID:  sid,
		Model:      effModel,
		Effort:     effEffort,
		SyncModel:  ses.Model != "" || ses.ModelSeq > 0 || t.defaultModel() != "",
		SyncEffort: ses.Effort != "" || ses.EffortSeq > 0 || effEffort != "",
		InputIDs:   used,
	}
	in.SetRef(used[0])
	in.SessionID = acp.SessionID(sid)
	d.Input = in
	if !ses.Live {
		ens, err := s.ensureFor(ctx, db, ses, t)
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

func (s *Service) Claim(ctx context.Context, d Delivery) (bool, error) {
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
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

func (s *Service) Held(ctx context.Context, d Delivery) (bool, error) {
	n, err := s.store.Read.CountHeldInputs(ctx, d.Input.Ref(), d.InputIDs)
	return n > 0 && n == int64(len(d.InputIDs)), model.DBError(err)
}

func deliveryConfig(ses model.Session, t resolvedTarget) (string, string) {
	effModel := cmp.Or(ses.Model, t.defaultModel())
	effEffort, _ := protocol.ReconcileEffort(runtimeModels(t.Machine, t.Runtime), effModel, cmp.Or(ses.Effort, t.defaultEffort()))
	return effModel, effEffort
}

func (s *Service) ensureFor(ctx context.Context, db *model.Queries, ses model.Session, t resolvedTarget) (protocol.SessionStart, error) {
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
	effModel, effEffort := deliveryConfig(ses, t)
	ens := protocol.SessionStart{
		SessionID: ses.ID, TargetKind: t.Kind, Bot: t.Bot.Name, BotID: t.Bot.ID, SlotKey: t.slotKey(),
		Role: role, Task: ses.TaskID,
		Runtime: t.Runtime, Workspace: ws,
		Model:         effModel,
		Effort:        effEffort,
		Options:       t.options(),
		Resume:        ses.Ref.SessionRef,
		Instructions:  t.instructions(),
		MaxConcurrent: t.maxConcurrent(),
		LastSeq:       uint64(ses.LastSeq),
	}
	tok, err := s.issueToken(ctx, model.TokenRequest{
		OwnerID: t.Machine.OwnerID, Subject: t.subject(), SessionID: ses.ID, Task: ses.TaskID,
		Delegate: role == protocol.RoleInteractive, TokenEpoch: ses.TokenEpoch,
	})
	if err != nil {
		return ens, err
	}
	ens.AgentToken = tok
	return ens, nil
}

func (s *Service) Delivered(ctx context.Context, d Delivery) (stopped bool, err error) {
	var post afterCommit
	err = s.store.Atomic(ctx, func(tx *model.Queries) error {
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
		ses.Live, ses.UpdatedAt = true, s.clock()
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
				post.add(func() { s.publishTask(context.WithoutCancel(ctx), j) })
			}
		}
		return s.queueSessionInputsFor(ctx, tx, m.OwnerID, ses, &post)
	})
	if err == nil {
		post.run()
	}
	return stopped, err
}

func (s *Service) SessionLost(ctx context.Context, sessionID string) error {
	return s.store.Atomic(ctx, func(tx *model.Queries) error {
		ses, err := tx.GetSession(ctx, sessionID)
		if err != nil {
			return err
		}
		ses.Live, ses.State, ses.UpdatedAt = false, model.SessionStopped, s.clock()
		ses.TokenEpoch++
		return tx.SaveSession(ctx, model.SaveSessionParams(ses))
	})
}

func (s *Service) DeliveryFailed(ctx context.Context, sessionID, reason string) error {
	var task *model.Task
	var post afterCommit
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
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
		if err := s.queueSessionInputs(ctx, tx, ses, &post); err != nil {
			return err
		}
		t, err := loadTaskTarget(ctx, tx, j.TargetKind, j.BotID, j.MachineID, j.Runtime)
		if err != nil {
			return err
		}
		j.State, j.Error, j.UpdatedAt = model.TaskFailed, reason, s.clock()
		task = &j
		if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
			return err
		}
		if j.WorkflowID != "" {
			if err := s.finishTaskStep(ctx, tx, task, t, &post); err != nil {
				return err
			}
		}
		return s.taskFinished(ctx, tx, j, t, &post)
	})
	if err != nil {
		return err
	}
	post.run()
	if task != nil {
		s.publishTask(ctx, *task)
		s.wake()
	}
	return err
}
