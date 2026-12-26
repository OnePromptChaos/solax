package desktop

import (
	"context"
	"errors"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *connection) status(ctx context.Context, id string) (any, *acprpc.Error) {
	n, err := getSessionNode(ctx, c.store, c.actor.OwnerID, c.parent, id)
	if errors.Is(err, errs.ErrNotFound) {
		n, err = c.draft(ctx, id)
	}
	if err != nil {
		return nil, rpcError(id, err)
	}
	res := acp.SessionStatusResponse{Status: acp.SessionStatusSaved, State: n.State, Meta: n.Info.Meta}
	if t := c.root(n.RootID); t != nil {
		t.mu.Lock()
		if _, ok := t.nodes[id]; ok {
			res.Status = acp.SessionStatusOpen
		}
		t.mu.Unlock()
	}
	return res, nil
}

func (c *connection) options(ctx context.Context, id string) (any, *acprpc.Error) {
	var res acp.SessionOptionsResponse
	if id == "" {
		if opts, ok, err := c.svc.ACPSessionConfig(ctx, c.actor, ""); err != nil {
			return nil, rpcError("", err)
		} else if ok {
			res.ConfigOptions = opts
		}
		return res, nil
	}
	n, err := getSessionNode(ctx, c.store, c.actor.OwnerID, c.parent, id)
	if errors.Is(err, errs.ErrNotFound) {
		n, err = c.draft(ctx, id)
	}
	if err != nil {
		return nil, rpcError(id, err)
	}
	var settings []protocol.Event
	if n.RuntimeID != "" {
		for _, kind := range []string{"config_option_update", "available_commands_update"} {
			if e, err := c.store.Read.LastSessionEvent(ctx, n.RuntimeID, kind); err == nil {
				settings = append(settings, e.Event)
			}
		}
	}
	commands, options := currentSettings(settings)
	if commands != nil {
		res.AvailableCommands = commands.AvailableCommands
	}
	if opts, ok, err := c.svc.ACPSessionConfig(ctx, c.actor, id); err == nil && ok {
		res.ConfigOptions = opts
	} else if options != nil {
		res.ConfigOptions = options.ConfigOptions
	}
	return res, nil
}

func (c *connection) setConfigOption(ctx context.Context, id, configID, value string) (any, *acprpc.Error) {
	if c.parent != "" {
		return nil, rpcError(id, errs.ErrForbidden)
	}
	n, err := getSessionNode(ctx, c.store, c.actor.OwnerID, c.parent, id)
	if errors.Is(err, errs.ErrNotFound) {
		n, err = c.draft(ctx, id)
	}
	if err != nil {
		return nil, rpcError(id, err)
	}
	if n.ReadOnly || n.Kind == "workflow" {
		return nil, invalid("Only writable tasks support configuration options")
	}
	opts, err := c.svc.SetACPSessionConfig(ctx, c.actor, id, configID, value)
	if err != nil {
		return nil, rpcError(id, err)
	}
	if opts == nil {
		opts = []acp.SessionConfigOption{}
	}
	return acp.SetSessionConfigOptionResponse{ConfigOptions: opts}, nil
}

func (c *connection) prompt(ctx context.Context, in service.ACPPrompt) (any, *acprpc.Error) {
	t := c.root(in.SessionID)
	if t == nil {
		return nil, rpcError(in.SessionID, errs.ErrNotFound)
	}
	t.mu.Lock()
	n, ok := t.nodes[in.SessionID]
	if !ok || n.ReadOnly {
		t.mu.Unlock()
		return nil, invalid("Expected a writable root session")
	}
	id, err := c.svc.PromptACP(ctx, c.actor, in)
	if err != nil {
		t.mu.Unlock()
		return nil, rpcError(in.SessionID, err)
	}
	res := acp.PromptResponse{MessageID: acp.MessageID(id)}
	if c.extensions {
		if in.TargetID != "" {
			target, err := getSessionNode(ctx, c.store, c.actor.OwnerID, c.parent, in.TargetID)
			if err != nil || target.ParentID != n.ID {
				t.mu.Unlock()
				return nil, rpcError(in.SessionID, errs.ErrNotFound)
			}
			n = target
		}
		out := c.accepted(ctx, n)
		_ = res.Meta.Set(protocol.ACPResultKey, out)
	}
	return acprpc.AfterReply{Result: res, After: func() {
		defer t.mu.Unlock()
		if err := c.refresh(t); err != nil {
			c.stop()
		}
	}}, nil
}

func (c *connection) accepted(ctx context.Context, n sessionNode) protocol.ACPResult {
	var result protocol.ACPResult
	switch n.Kind {
	case "task":
		if j, err := c.svc.Task(ctx, c.actor, n.ObjectID); err == nil {
			task := c.svc.WireTask(ctx, j)
			result.Task = &task
		}
	case "workflow":
		if w, _, err := c.svc.WorkflowRun(ctx, c.actor, n.ObjectID); err == nil {
			run := model.WireWorkflow(w, nil, false)
			result.Workflow = &run
		}
	}
	return result
}

func (c *connection) notify(m acprpc.Message) error {
	if m.Method != acp.AgentMethodsSessionCancel {
		return nil
	}
	req, err := acp.Decode[acp.CancelSessionNotification](m.Params)
	if err != nil {
		return err
	}
	id := string(req.SessionID)
	n, err := getSessionNode(c.ctx, c.store, c.actor.OwnerID, c.parent, id)
	if err != nil || n.ReadOnly {
		return nil
	}
	t := c.root(n.RootID)
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	registered, ok := t.nodes[id]
	if !ok || registered.ReadOnly {
		return nil
	}
	if n.ParentID != "" {
		caps, ok := registered.association(false).Capabilities.Get()
		if !ok || caps.Cancel == nil {
			return nil
		}
	}
	switch n.Kind {
	case "task":
		if closeTask, _, _ := req.Meta.Get[bool](protocol.ACPStopTaskKey); closeTask {
			_ = c.svc.CloseACPRuntime(c.ctx, c.actor, n.ID)
			return nil
		}
		if task, err := c.svc.Task(c.ctx, c.actor, n.ObjectID); err == nil {
			switch task.State {
			case model.TaskRunning:
				_, _ = c.svc.InterruptTask(c.ctx, c.actor, n.ObjectID)
			case model.TaskQueued:
				_ = c.svc.CloseACPRuntime(c.ctx, c.actor, n.ID)
			}
		}
	case "workflow":
		_, _ = c.svc.CancelWorkflow(c.ctx, c.actor, n.ObjectID)
	}
	return nil
}

func (c *connection) closeRoot(ctx context.Context, id string) (any, *acprpc.Error) {
	t := c.root(id)
	if t == nil {
		if n, err := getSessionNode(ctx, c.store, c.actor.OwnerID, c.parent, id); err == nil && n.ParentID != "" {
			return nil, invalid("Only the root session can be closed")
		}
		return acp.CloseSessionResponse{}, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.nodes == nil {
		return acp.CloseSessionResponse{}, nil
	}
	if !t.nodes[id].ReadOnly {
		if err := c.stopTree(ctx, t); err != nil {
			return nil, rpcError(id, err)
		}
	}
	c.remove(t)
	return acp.CloseSessionResponse{}, nil
}

func (c *connection) stopTree(ctx context.Context, t *tree) error {
	closeParent := false
	if c.parent == "" {
		root, err := c.store.Read.GetPublicSession(ctx, c.actor.OwnerID, t.id)
		if errors.Is(model.DBError(err), errs.ErrNotFound) {
			return c.svc.DiscardACPDraft(ctx, c.actor, t.id)
		}
		if err != nil {
			return err
		}
		if root.Kind == "task" && root.ParentID == "" && !root.ReadOnly {
			if err := c.svc.CloseACPRuntime(ctx, c.actor, t.id); err != nil {
				return err
			}
			closeParent = true
		}
	}
	nodes, err := readSessionTree(ctx, c.store, c.actor.OwnerID, c.parent, t.id, nil)
	if errors.Is(err, errs.ErrNotFound) {
		return c.svc.DiscardACPDraft(ctx, c.actor, t.id)
	}
	if err != nil {
		return err
	}
	t.cancelForms()
	for _, n := range nodes {
		if n.Kind == "workflow" && !n.ReadOnly {
			if _, err := c.svc.CancelWorkflow(ctx, c.actor, n.ObjectID); err != nil {
				return err
			}
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.ReadOnly {
			continue
		}
		if n.Kind == "task" && !(closeParent && n.ID == t.id) {
			err = c.svc.CloseACPRuntime(ctx, c.actor, n.ID)
		}
		if err != nil {
			return err
		}
		if _, ok := t.nodes[n.ID]; ok && n.State.Tag() != "idle" {
			n.State = acp.StateUpdateIdle{Value: acp.IdleStateUpdateCancelled{Background: []acp.BackgroundWork{}}}
			if err := c.peer.Notify(acp.ClientMethodsSessionUpdate, n.stateEvent()); err != nil {
				return err
			}
		}
	}
	return nil
}
