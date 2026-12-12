package service

import (
	"context"
	"errors"
	"slices"

	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Delivery struct {
	MachineID string
	AgentID   string
	SessionID string
	Ensure    *protocol.SessionEnsure
	Input     protocol.Input
	InputIDs  []string

	facts []model.ListFactsRow
	reset bool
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
	if err != nil {
		return Delivery{}, false, err
	}
	ag, err := db.GetAgent(ctx, ses.AgentID)
	if err != nil {
		return Delivery{}, false, err
	}
	m, err := db.GetMachine(ctx, ag.MachineID)
	if err != nil {
		return Delivery{}, false, err
	}
	if ag.Deleted || !m.Online || m.State != model.MachineApproved || !Online(m.ID) {
		return Delivery{}, false, nil
	}
	pending, err := db.ListPendingInputs(ctx, sid)
	if err != nil || len(pending) == 0 {
		return Delivery{}, false, err
	}
	cmds, err := commandsFor(ctx, db, ag, sid)
	if err != nil {
		return Delivery{}, false, err
	}
	ready := claimed(pending)
	if ses.Live && ses.State == protocol.SessionBusy {
		if !runtimeCaps(m, ag.Runtime).Native[protocol.ModeSteer] {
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
	d := Delivery{MachineID: m.ID, AgentID: ag.ID, SessionID: sid, InputIDs: used}
	if c, ok := command.Find(cmds, in.Text()); ok {
		d.reset = c.Resets
	}
	if ag.Role == model.RoleSuper && !isCommand(cmds, in.Mode, in.Text()) {
		var status string
		if status, d.facts, err = superStatus(ctx, db, sid, m.OwnerID); err != nil {
			return Delivery{}, false, err
		}
		if status != "" {
			in.Reminders = append([]string{status}, in.Reminders...)
		}
	}
	in.SetRef(used[0])
	in.SessionID = acp.SessionID(sid)
	d.Input = in
	if !ses.Live {
		ens, err := ensureFor(ctx, db, ses, ag, m)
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

func ensureFor(ctx context.Context, db *model.Queries, ses model.Session, ag model.Agent, m model.Machine) (protocol.SessionEnsure, error) {
	role := protocol.RoleWorker
	ws := protocol.Workspace{Kind: protocol.WorkspaceSuper}
	if ag.Role == model.RoleSuper {
		role = protocol.RoleSuper
	}
	if ses.TaskID != "" {
		j, err := db.GetTask(ctx, ses.TaskID)
		if err != nil {
			return protocol.SessionEnsure{}, err
		}
		if ws, err = taskWorkspace(ctx, db, j); err != nil {
			return protocol.SessionEnsure{}, err
		}
	}
	ens := protocol.SessionEnsure{
		SessionID: ses.ID, Agent: ag.Name, Role: role, Task: ses.TaskID,
		Runtime: ag.Runtime, Workspace: ws, Model: ag.Model, Effort: ag.Effort, Options: ag.Options, Resume: ses.Ref.SessionRef,
		Instructions:  ag.Instructions,
		MaxConcurrent: ag.MaxConcurrent,
		LastSeq:       uint64(ses.LastSeq),
	}
	tok, err := IssueToken(ctx, model.TokenRequest{OwnerID: m.OwnerID, AgentID: ag.ID, SessionID: ses.ID, Task: ses.TaskID, Super: ag.Role == model.RoleSuper})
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
		switch {
		case d.reset:
			if err := tx.SaveFacts(ctx, d.SessionID, nil); err != nil {
				return err
			}
		case d.facts != nil:
			if err := tx.SaveFacts(ctx, d.SessionID, d.facts); err != nil {
				return err
			}
		}
		ses, err := tx.GetSession(ctx, d.SessionID)
		if err != nil {
			return err
		}
		ses.Live, ses.UpdatedAt = true, clock()
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		return queueSessionInputs(ctx, tx, ses, &post)
	})
	if err == nil {
		post.run()
	}
	return stopped, err
}

func SessionLost(ctx context.Context, sessionID string) error {
	var post afterCommit
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		ses, err := tx.GetSession(ctx, sessionID)
		if err != nil {
			return err
		}
		ses.Live, ses.State, ses.UpdatedAt = false, model.SessionStopped, clock()
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		return queueChatUpdate(ctx, tx, ses, &post)
	})
	if err == nil {
		post.run()
	}
	return err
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
		pending, err := tx.ListPendingInputs(ctx, sessionID)
		if err != nil {
			return err
		}
		ids := make([]string, len(pending))
		for i, in := range pending {
			ids[i] = in.ID
		}
		if err := tx.MarkInputsSent(ctx, ids); err != nil {
			return err
		}
		if err := tx.MarkInputsConsumed(ctx, ids); err != nil {
			return err
		}
		if _, err := tx.ConsumeSentInputs(ctx, sessionID); err != nil {
			return err
		}
		if err := queueSessionInputs(ctx, tx, ses, &post); err != nil {
			return err
		}
		ag, err := tx.GetAgent(ctx, j.AgentID)
		if err != nil {
			return err
		}
		j.State, j.Error, j.UpdatedAt = model.TaskFailed, reason, clock()
		task = &j
		if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
			return err
		}
		return taskFinished(ctx, tx, j, ag, &post)
	})
	post.run()
	if task != nil {
		Publish(ctx, task.OwnerID, PushTask, wireTask(ctx, *task))
		Wake()
	}
	return err
}
