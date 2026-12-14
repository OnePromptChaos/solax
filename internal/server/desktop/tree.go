package desktop

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"sync"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

type route struct {
	root *tree
	id   string
}

type tree struct {
	mu        sync.Mutex
	id        string
	nodes     map[string]sessionNode
	questions map[protocol.ACPQuestion]*question
}

func (c *connection) root(id string) *tree {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.roots[id]
}

func (c *connection) remove(t *tree) {
	c.mu.Lock()
	if c.roots[t.id] == t {
		delete(c.roots, t.id)
	}
	for _, n := range t.nodes {
		delete(c.runtimes, n.RuntimeID)
	}
	c.mu.Unlock()
	t.nodes = nil
	t.cancelForms()
}

func (c *connection) open(ctx context.Context, id string, replay, fresh bool) (any, *acprpc.Error) {
	c.mu.Lock()
	t := c.roots[id]
	if t == nil {
		t = &tree{id: id}
		c.roots[id] = t
	}
	c.mu.Unlock()
	t.mu.Lock()
	if c.root(id) != t {
		t.mu.Unlock()
		return nil, rpcError(id, errs.ErrNotFound)
	}
	var after map[string]uint64
	if replay {
		after = map[string]uint64{}
	}
	nodes, err := readSessionTree(ctx, c.actor.OwnerID, c.parent, id, after)
	if errors.Is(err, errs.ErrNotFound) {
		var n sessionNode
		n, err = c.draft(ctx, id)
		nodes = []sessionNode{n}
	}
	if err != nil {
		if t.nodes == nil {
			c.remove(t)
		}
		t.mu.Unlock()
		return nil, rpcError(id, err)
	}
	t.cancelForms()
	c.mu.Lock()
	for _, n := range t.nodes {
		delete(c.runtimes, n.RuntimeID)
	}
	c.mu.Unlock()
	t.nodes = make(map[string]sessionNode, len(nodes))
	if !fresh {
		if err := c.deliver(t, nodes, replay); err != nil {
			c.stop()
			t.mu.Unlock()
			return nil, rpcError(id, err)
		}
	}
	meta := maps.Clone(nodes[0].Info.Meta)
	resume := acp.ResumeSessionResponse{Meta: meta}
	settings := nodes[0].Events
	if !fresh && !replay && nodes[0].RuntimeID != "" {
		for _, kind := range []string{"config_option_update", "available_commands_update"} {
			if e, err := model.Read.LastSessionEvent(ctx, nodes[0].RuntimeID, kind); err == nil {
				settings = append(settings, e.Event)
			}
		}
	}
	commands, options := currentSettings(settings)
	if commands != nil {
		resume.AvailableCommands = commands.AvailableCommands
	}
	if opts, ok, err := service.ACPSessionConfig(ctx, c.actor, id); err == nil && ok {
		resume.ConfigOptions = opts
	} else if options != nil {
		resume.ConfigOptions = options.ConfigOptions
	}
	var result any = resume
	if fresh {
		if nodes[0].Kind == "chat" {
			if chat, err := model.Read.GetOwnedChat(ctx, c.actor.OwnerID, nodes[0].ObjectID); err == nil {
				out := model.WireChat(chat)
				_ = meta.Set(protocol.ACPResultKey, protocol.ACPResult{Chat: &out})
			}
		}
		result = acp.NewSessionResponse{SessionID: acp.SessionID(id), ConfigOptions: resume.ConfigOptions, Meta: meta}
	}
	return acprpc.AfterReply{Result: result, After: func() {
		defer t.mu.Unlock()
		if fresh {
			if err := c.deliver(t, nodes, false); err != nil {
				c.stop()
				return
			}
		}
		if err := c.syncForms(t); err != nil {
			c.stop()
		}
	}}, nil
}

func (c *connection) draft(ctx context.Context, id string) (sessionNode, error) {
	d, err := model.Read.GetACPDraft(ctx, c.actor.OwnerID, id)
	if err != nil {
		return sessionNode{}, model.DBError(err)
	}
	if d.ActorKind != c.actor.Kind || d.ActorSessionID != c.actor.SessionID {
		return sessionNode{}, errs.ErrNotFound
	}
	return project(model.PublicSession{ID: id, RootID: id, OwnerID: d.OwnerID, Kind: d.Kind, ObjectID: d.Object, ProjectID: d.ProjectID, Cwd: "/", CreatedAt: d.CreatedAt, UpdatedAt: d.CreatedAt, State: "idle"}, nil)
}

func (c *connection) update(id string, update acp.SessionUpdate) error {
	e := protocol.NewEvent("", update)
	e.SessionID = acp.SessionID(id)
	return c.peer.Notify(acp.ClientMethodsSessionUpdate, e)
}

func infoUpdate(n sessionNode) acp.SessionUpdateSessionInfoUpdate {
	u := acp.SessionUpdateSessionInfoUpdate{Meta: optional.Of(n.Info.Meta)}
	if n.Info.Title != nil {
		u.Title = optional.Of(*n.Info.Title)
	}
	if n.Info.UpdatedAt != nil {
		u.UpdatedAt = optional.Of(*n.Info.UpdatedAt)
	}
	return u
}

func (c *connection) deliver(t *tree, nodes []sessionNode, replay bool) error {
	c.mu.Lock()
	for _, n := range nodes {
		if prev := t.nodes[n.ID].RuntimeID; prev != n.RuntimeID {
			delete(c.runtimes, prev)
			if n.RuntimeID != "" {
				c.runtimes[n.RuntimeID] = route{root: t, id: n.ID}
			}
		}
	}
	c.mu.Unlock()
	for _, n := range nodes {
		if _, known := t.nodes[n.ID]; n.ParentID != "" && !known {
			if err := c.update(n.ParentID, n.association(true)); err != nil {
				return err
			}
		}
	}
	last := make(map[string]string)
	for _, n := range nodes {
		if replay {
			finishReplayedTools(n.Events)
		}
		for _, e := range n.Events {
			switch e.Update.(type) {
			case acp.SessionUpdateStateUpdate:
				if replay {
					continue
				}
				state := protocol.StateOf(e.Update)
				if state == nil {
					continue
				}
				last[n.ID] = state.Tag()
				e.Update = acp.SessionUpdateStateUpdate{Value: withBackground(state, n.Background)}
			case acp.SessionUpdateConfigOptionUpdate:
				if replay {
					continue
				}
				if opts, ok, err := service.ACPSessionConfig(c.ctx, c.actor, n.ID); err == nil && ok {
					e.Update = acp.SessionUpdateConfigOptionUpdate{ConfigOptions: opts}
				}
			case acp.SessionUpdateUsageUpdate, acp.SessionUpdateAvailableCommandsUpdate,
				acp.SessionUpdateNotice, acp.SessionUpdateSessionInfoUpdate,
				acp.SessionUpdatePromptSuggestionsUpdate, acp.SessionUpdateCursorUpdate:
				if replay {
					continue
				}
			}
			if err := c.peer.Notify(acp.ClientMethodsSessionUpdate, e); err != nil {
				return err
			}
		}
	}
	if replay {
		for _, n := range nodes {
			if err := c.update(n.ID, acp.SessionUpdateReplayComplete{}); err != nil {
				return err
			}
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		old, known := t.nodes[n.ID]
		infoChanged := !known || !reflect.DeepEqual(old.Info, n.Info)
		stateChanged := !known || !reflect.DeepEqual(old.State, n.State)
		if n.ParentID != "" && (infoChanged || stateChanged) {
			if err := c.update(n.ParentID, n.association(false)); err != nil {
				return err
			}
		}
		if infoChanged {
			if err := c.update(n.ID, infoUpdate(n)); err != nil {
				return err
			}
		}
		if replay {
			commands, options := currentSettings(n.Events)
			if commands != nil {
				if err := c.update(n.ID, commands); err != nil {
					return err
				}
			}
			if opts, ok, err := service.ACPSessionConfig(c.ctx, c.actor, n.ID); err == nil && ok {
				if err := c.update(n.ID, acp.SessionUpdateConfigOptionUpdate{ConfigOptions: opts}); err != nil {
					return err
				}
			} else if options != nil {
				if err := c.update(n.ID, options); err != nil {
					return err
				}
			}
		}
		if tag, live := last[n.ID]; !live && stateChanged || live && tag != n.State.Tag() {
			if err := c.peer.Notify(acp.ClientMethodsSessionUpdate, n.stateEvent()); err != nil {
				return err
			}
		}
		n.Events = nil
		t.nodes[n.ID] = n
	}
	return nil
}

func currentSettings(events []protocol.Event) (*acp.SessionUpdateAvailableCommandsUpdate, *acp.SessionUpdateConfigOptionUpdate) {
	var commands *acp.SessionUpdateAvailableCommandsUpdate
	var options *acp.SessionUpdateConfigOptionUpdate
	for i := len(events) - 1; i >= 0 && (commands == nil || options == nil); i-- {
		switch u := events[i].Update.(type) {
		case acp.SessionUpdateAvailableCommandsUpdate:
			if commands == nil {
				commands = &u
			}
		case acp.SessionUpdateConfigOptionUpdate:
			if options == nil {
				options = &u
			}
		}
	}
	return commands, options
}

func withBackground(state acp.StateUpdate, bg []acp.BackgroundWork) acp.StateUpdate {
	switch s := state.(type) {
	case acp.StateUpdateRunning:
		s.Background = bg
		return s
	case acp.StateUpdateRequiresAction:
		s.Background = bg
		return s
	case acp.StateUpdateIdle:
		switch reason := s.Value.(type) {
		case acp.IdleStateUpdateEndTurn:
			reason.Background = bg
			s.Value = reason
		case acp.IdleStateUpdateCancelled:
			reason.Background = bg
			s.Value = reason
		case acp.IdleStateUpdateError:
			reason.Background = bg
			s.Value = reason
		case acp.IdleStateUpdateUntagged:
			reason.Background = bg
			s.Value = reason
		}
		return s
	}
	return state
}

func finishReplayedTools(events []protocol.Event) {
	open := map[acp.ToolCallID]int{}
	for i, e := range events {
		switch u := e.Update.(type) {
		case acp.SessionUpdateToolCallUpdate:
			if status, ok := u.Status.Get(); ok {
				switch status {
				case acp.ToolCallStatusInProgress, acp.ToolCallStatusPending:
					open[u.ToolCallID] = i
				default:
					delete(open, u.ToolCallID)
				}
			}
		case acp.SessionUpdateStateUpdate:
			idle, ok := u.Value.(acp.StateUpdateIdle)
			if !ok {
				continue
			}
			status := acp.ToolCallStatusCancelled
			if _, ok := idle.Value.(acp.IdleStateUpdateEndTurn); ok {
				status = acp.ToolCallStatusCompleted
			}
			for _, idx := range open {
				tool := events[idx].Update.(acp.SessionUpdateToolCallUpdate)
				tool.Status = optional.Of(status)
				events[idx].Update = tool
			}
			clear(open)
		}
	}
}

func (c *connection) refresh(t *tree) error {
	if t.nodes == nil {
		return nil
	}
	after := make(map[string]uint64, len(t.nodes))
	for id, n := range t.nodes {
		after[id] = n.High
	}
	nodes, err := readSessionTree(c.ctx, c.actor.OwnerID, c.parent, t.id, after)
	if err != nil {
		return err
	}
	if err = c.deliver(t, nodes, false); err != nil {
		return err
	}
	return c.syncForms(t)
}

func (c *connection) publish(ch change) error {
	c.mu.RLock()
	push := c.initialized && c.extensions
	watch := c.watch
	open := len(c.roots) > 0 || watch != nil
	c.mu.RUnlock()
	if push && c.parent == "" && ch.Event != service.RuntimeUpdate && ch.Event != service.SessionConfigUpdate {
		if err := c.peer.Notify(protocol.ACPPushMethod, ch.Push); err != nil {
			return err
		}
	}
	if !open {
		return nil
	}
	if note, ok := ch.value.(service.SessionConfigNote); ok {
		t := c.root(note.RootID)
		if t == nil {
			return nil
		}
		t.mu.Lock()
		_, known := t.nodes[note.SessionID]
		t.mu.Unlock()
		if !known {
			return nil
		}
		return c.update(note.SessionID, acp.SessionUpdateConfigOptionUpdate{ConfigOptions: note.ConfigOptions})
	}
	var id string
	switch v := ch.value.(type) {
	case protocol.Chat:
		id = protocol.PublicSessionID("chat", v.ID)
	case protocol.Task:
		id = protocol.PublicSessionID("task", v.ID)
	case protocol.Workflow:
		id = protocol.PublicSessionID("workflow", v.ID)
	case service.RuntimeEvent:
		c.mu.RLock()
		r := c.runtimes[v.SessionID]
		c.mu.RUnlock()
		if r.root != nil {
			return c.forward(r.root, r.id, ch)
		}
		if v.Super {
			chat, err := model.Read.GetChatBySession(c.ctx, v.SessionID)
			if err != nil || chat.OwnerID != c.actor.OwnerID {
				return nil
			}
			id = protocol.PublicSessionID("chat", chat.ID)
		} else {
			id = protocol.PublicSessionID("task", v.TaskID)
		}
	default:
		return nil
	}
	t := c.root(id)
	if t == nil {
		row, err := model.Read.GetPublicSession(c.ctx, c.actor.OwnerID, id)
		if err != nil {
			if errors.Is(model.DBError(err), errs.ErrNotFound) {
				return nil
			}
			return err
		}
		root := row.RootID
		if c.parent != "" {
			if row.RootID != c.parent || row.ParentID == "" {
				return nil
			}
			if row.ParentID == c.parent {
				root = row.ID
			} else {
				root = row.ParentID
			}
		}
		t = c.root(root)
		if t == nil && watch != nil {
			return c.watchRoot(root, id, ch, watch)
		}
	}
	if t == nil {
		return nil
	}
	return c.forward(t, id, ch)
}

func (c *connection) watchRoot(root, id string, ch change, after map[string]uint64) error {
	t := &tree{id: root, nodes: make(map[string]sessionNode)}
	t.mu.Lock()
	defer t.mu.Unlock()
	c.mu.Lock()
	if existing := c.roots[root]; existing != nil {
		c.mu.Unlock()
		return c.forward(existing, id, ch)
	}
	c.roots[root] = t
	c.mu.Unlock()
	nodes, err := readSessionTree(c.ctx, c.actor.OwnerID, c.parent, root, after)
	if err != nil {
		return err
	}
	if err := c.deliver(t, nodes, false); err != nil {
		return err
	}
	if note, ok := ch.value.(service.RuntimeEvent); ok {
		if e, ok := liveEvent(t.nodes[id], note.Event); ok {
			return c.peer.Notify(acp.ClientMethodsSessionUpdate, e)
		}
	}
	return nil
}

func (c *connection) forward(t *tree, id string, ch change) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if note, ok := ch.value.(service.RuntimeEvent); ok && protocol.ChannelOf(note.Event.Update) == protocol.ChannelLive {
		if t.nodes[id].RuntimeID != note.SessionID {
			if err := c.refresh(t); err != nil {
				return err
			}
		}
		n, ok := t.nodes[id]
		if ok && n.RuntimeID == note.SessionID {
			if e, ok := liveEvent(n, note.Event); ok {
				return c.peer.Notify(acp.ClientMethodsSessionUpdate, e)
			}
		}
		return nil
	}
	return c.refresh(t)
}
