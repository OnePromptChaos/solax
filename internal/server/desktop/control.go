package desktop

import (
	"context"
	"errors"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *connection) status(ctx context.Context, id string) (any, *acprpc.Error) {
	n, err := getSessionNode(ctx, c.actor.OwnerID, c.parent, id)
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
		if ag, ok, err := service.ACPSessionAgent(ctx, c.actor, ""); err != nil {
			return nil, rpcError("", err)
		} else if ok {
			res.ConfigOptions = protocol.ConfigOptions(ag.Model, ag.Effort)
		}
		return res, nil
	}
	n, err := getSessionNode(ctx, c.actor.OwnerID, c.parent, id)
	if errors.Is(err, errs.ErrNotFound) {
		n, err = c.draft(ctx, id)
	}
	if err != nil {
		return nil, rpcError(id, err)
	}
	var settings []protocol.Event
	if n.RuntimeID != "" {
		for _, kind := range []string{"config_option_update", "available_commands_update"} {
			if e, err := model.Read.LastSessionEvent(ctx, n.RuntimeID, kind); err == nil {
				settings = append(settings, e.Event)
			}
		}
	}
	commands, options := currentSettings(settings)
	if commands != nil {
		res.AvailableCommands = commands.AvailableCommands
	}
	if options != nil {
		res.ConfigOptions = options.ConfigOptions
	}
	if ag, ok, err := service.ACPSessionAgent(ctx, c.actor, id); err == nil && ok {
		res.ConfigOptions = mergeConfigOptions(res.ConfigOptions, protocol.ConfigOptions(ag.Model, ag.Effort))
	}
	return res, nil
}

func mergeConfigOptions(live, configured []acp.SessionConfigOption) []acp.SessionConfigOption {
	if len(configured) == 0 {
		return live
	}
	if len(live) == 0 {
		return configured
	}
	byID := make(map[acp.SessionConfigID]acp.SessionConfigOption, len(configured))
	for _, o := range configured {
		if s, ok := o.(acp.SessionConfigOptionSelect); ok {
			byID[s.ConfigID] = o
		}
	}
	out := make([]acp.SessionConfigOption, 0, len(live)+len(configured))
	seen := make(map[acp.SessionConfigID]bool, len(live))
	for _, o := range live {
		if s, ok := o.(acp.SessionConfigOptionSelect); ok {
			seen[s.ConfigID] = true
			if updated, exists := byID[s.ConfigID]; exists {
				out = append(out, updated)
				continue
			}
		}
		out = append(out, o)
	}
	for _, o := range configured {
		if s, ok := o.(acp.SessionConfigOptionSelect); ok && !seen[s.ConfigID] {
			out = append(out, o)
		}
	}
	return out
}

func (c *connection) setConfigOption(ctx context.Context, id, configID, value string) (any, *acprpc.Error) {
	if c.parent != "" {
		return nil, rpcError(id, errs.ErrForbidden)
	}
	n, err := getSessionNode(ctx, c.actor.OwnerID, c.parent, id)
	if errors.Is(err, errs.ErrNotFound) {
		n, err = c.draft(ctx, id)
	}
	if err != nil {
		return nil, rpcError(id, err)
	}
	if n.ReadOnly || n.Kind == "workflow" {
		return nil, invalid("Only writable chats and tasks support configuration options")
	}
	opts, err := service.SetACPSessionConfig(ctx, c.actor, id, configID, value)
	if err != nil {
		return nil, rpcError(id, err)
	}
	if opts == nil {
		opts = []acp.SessionConfigOption{}
	}
	res := acp.SetSessionConfigOptionResponse{ConfigOptions: opts}
	if t := c.root(n.RootID); t != nil {
		return acprpc.AfterReply{Result: res, After: func() {
			if err := c.update(id, acp.SessionUpdateConfigOptionUpdate{ConfigOptions: opts}); err != nil {
				c.stop()
			}
		}}, nil
	}
	return res, nil
}

func (c *connection) rename(ctx context.Context, id, title string) (any, *acprpc.Error) {
	n, err := getSessionNode(ctx, c.actor.OwnerID, c.parent, id)
	if err != nil {
		return nil, rpcError(id, err)
	}
	if n.Kind != "chat" {
		return nil, invalid("Only chats have editable titles")
	}
	chat, err := service.RenameChat(ctx, c.actor, n.ObjectID, title)
	if err != nil {
		return nil, rpcError(id, err)
	}
	res := acp.SetSessionTitleResponse{Title: chat.Title}
	_ = res.Meta.Set(protocol.ACPResultKey, protocol.ACPResult{Chat: &chat})
	return res, nil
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
	id, err := service.PromptACP(ctx, c.actor, in)
	if err != nil {
		t.mu.Unlock()
		return nil, rpcError(in.SessionID, err)
	}
	res := acp.PromptResponse{MessageID: acp.MessageID(id)}
	if c.extensions && n.Kind != "chat" {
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
		if j, err := service.Task(ctx, c.actor, n.ObjectID); err == nil {
			task := service.WireTask(ctx, j)
			result.Task = &task
		}
	case "workflow":
		if w, _, err := service.WorkflowRun(ctx, c.actor, n.ObjectID); err == nil {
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
	n, err := getSessionNode(c.ctx, c.actor.OwnerID, c.parent, id)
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
	case "chat":
		_ = service.InterruptSuperChat(c.ctx, c.actor, n.ObjectID)
	case "task":
		if closeTask, _, _ := req.Meta.Get[bool](protocol.ACPStopTaskKey); closeTask {
			_ = service.CloseACPRuntime(c.ctx, c.actor, n.ID)
			return nil
		}
		if task, err := service.Task(c.ctx, c.actor, n.ObjectID); err == nil {
			switch task.State {
			case model.TaskRunning:
				_, _ = service.InterruptTask(c.ctx, c.actor, n.ObjectID)
			case model.TaskQueued:
				_ = service.CloseACPRuntime(c.ctx, c.actor, n.ID)
			}
		}
	case "workflow":
		_, _ = service.CancelWorkflow(c.ctx, c.actor, n.ObjectID)
	}
	return nil
}

func (c *connection) closeRoot(ctx context.Context, id string) (any, *acprpc.Error) {
	t := c.root(id)
	if t == nil {
		if n, err := getSessionNode(ctx, c.actor.OwnerID, c.parent, id); err == nil && n.ParentID != "" {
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
	nodes, err := readSessionTree(ctx, c.actor.OwnerID, c.parent, t.id, nil)
	if errors.Is(err, errs.ErrNotFound) {
		return service.DiscardACPDraft(ctx, c.actor, t.id)
	}
	if err != nil {
		return err
	}
	t.cancelForms()
	for _, n := range nodes {
		if n.Kind == "workflow" && !n.ReadOnly {
			if _, err := service.CancelWorkflow(ctx, c.actor, n.ObjectID); err != nil {
				return err
			}
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.ReadOnly {
			continue
		}
		if n.Kind == "task" || n.Kind == "chat" {
			err = service.CloseACPRuntime(ctx, c.actor, n.ID)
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
