package remote

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Snapshot struct {
	Chats     []protocol.Chat
	Tasks     []protocol.Task
	Agents    []protocol.Agent
	Projects  []protocol.Project
	Machines  []protocol.Machine
	Workflows protocol.WorkflowList

	Items    map[string]protocol.WorkflowItem
	Sessions map[string]Session
	roots    []acp.SessionInfo
}

func (s *State) Seed(snap Snapshot) {
	s.reset(Conn{State: Connected})
	s.fill(snap)
	d := &s.data
	for ref, it := range snap.Items {
		e := &entry[protocol.WorkflowItem]{}
		e.set(it)
		d.items[ref] = e
	}
	for id, ses := range snap.Sessions {
		d.tick++
		x := &session{used: d.tick, runtime: id}
		x.setEvents(ses.Events)
		x.inputs = slices.Clone(ses.Inputs)
		x.loaded = true
		d.sessions[id] = x
	}
	s.report(true, nil, nil)
	s.notify()
}

func (s *State) Reload() {
	if s.link == nil {
		s.fail(ErrNoClient)
		return
	}
	d := &s.data
	d.gen++
	gen, id, c, wire, parent := d.gen, s.conn.ID, s.client, s.link.wire, s.ctx
	d.syncing = true
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		snap, err := read(ctx, c, wire)
		s.on(id, func() { s.synced(gen, snap, err) })
	}()
}

func read(ctx context.Context, c *client.Client, wire *client.ACP) (Snapshot, error) {
	var (
		s   Snapshot
		err error
	)
	var req acp.ListSessionsRequest
	seen := map[acp.SessionListCursor]bool{}
	for {
		page, err := wire.List(ctx, req)
		if err != nil {
			return s, err
		}
		s.roots = append(s.roots, page.Sessions...)
		if page.NextCursor == nil {
			break
		}
		if seen[*page.NextCursor] {
			return s, errors.New("repeated ACP session list cursor")
		}
		req.Cursor, seen[*page.NextCursor] = page.NextCursor, true
	}
	if s.Tasks, err = c.Tasks(ctx, 100); err != nil {
		return s, err
	}
	if s.Agents, err = c.Agents(ctx); err != nil {
		return s, err
	}
	hasChat := slices.ContainsFunc(s.roots, func(info acp.SessionInfo) bool {
		obj, ok, _ := info.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		return ok && obj.Kind == "chat"
	})
	if !hasChat && slices.ContainsFunc(s.Agents, func(a protocol.Agent) bool { return a.Role == "super" }) {
		ch, err := wire.DefaultChat(ctx)
		if err != nil {
			return s, err
		}
		if ch.ID != "" {
			s.Chats = append(s.Chats, ch)
		}
	}
	if s.Projects, err = c.Projects(ctx); err != nil {
		return s, err
	}
	if s.Machines, err = c.Machines(ctx); err != nil {
		return s, err
	}
	s.Workflows, err = c.Workflows(ctx)
	return s, err
}

func (s *State) synced(gen int, snap Snapshot, err error) {
	d := &s.data
	if gen != d.gen {
		return
	}
	if err != nil {
		s.fail(err)
		if !d.loaded || s.link != nil && !s.link.ready {
			s.conn.State, s.conn.Err = Disconnected, err
			if s.drop != nil {
				s.drop()
				s.drop = nil
			}
		}
	} else {
		first, old, oldRuns := !d.loaded, d.tasks, d.workflows.Runs
		s.fill(snap)
		d.markDirty()
		s.report(first, old, oldRuns)
	}
	held := d.held
	d.syncing, d.held = false, nil
	for _, fn := range held {
		fn()
	}
	if err == nil && s.link != nil {
		s.link.ready = true
		for id, ses := range d.sessions {
			if a := s.link.roots[d.objects[id].RootID]; a != nil && a.failed {
				ses.requested = false
			}
		}
		for id, a := range s.link.roots {
			if a.failed {
				delete(s.link.roots, id)
			}
		}
		for _, w := range d.workflows.Runs {
			if w.State == protocol.WorkflowWaiting {
				s.openWorkflow(w)
			}
		}
	}
	s.notify()
}

func (s *State) fill(snap Snapshot) {
	d := &s.data
	d.chats, d.agents, d.projects, d.machines = snap.Chats, snap.Agents, snap.Projects, snap.Machines
	d.firstChat = ""
	for _, info := range snap.roots {
		obj, ok, err := info.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		if err != nil || !ok || obj.ID == "" {
			continue
		}
		id := string(info.SessionID)
		d.bind(id, obj)
		d.cwds[id] = info.Cwd
		if obj.Kind == "chat" {
			if _, ok := s.Chat(obj.ID); !ok {
				ch := protocol.Chat{ID: obj.ID, SessionID: obj.RuntimeID, Busy: obj.Busy, Queued: obj.Queued}
				if info.Title != nil {
					ch.Title = *info.Title
				}
				if info.UpdatedAt != nil {
					ch.UpdatedAt, _ = time.Parse(time.RFC3339Nano, *info.UpdatedAt)
				}
				d.chats = append(d.chats, ch)
			}
		}
	}
	s.normalizeChats()
	d.tasks, d.workflows, d.loaded = snap.Tasks, snap.Workflows, true
	for _, j := range d.tasks {
		delete(d.extra, j.ID)
	}
}

func (d *data) markDirty() {
	for _, e := range d.extra {
		e.dirty = true
	}
	for _, e := range d.items {
		e.dirty = true
	}
	for _, ses := range d.sessions {
		ses.queue.dirty = true
	}
}

func (s *State) report(first bool, old []protocol.Task, oldRuns []protocol.Workflow) {
	active := make(map[string]bool, len(old))
	for _, j := range old {
		active[j.ID] = j.State.Active()
	}
	for _, j := range s.data.tasks {
		if j.State.Active() {
			continue
		}
		if first {
			s.ended(j, false)
			continue
		}
		if was, ok := active[j.ID]; !ok || was {
			s.ended(j, true)
		}
	}
	s.reportRuns(first, oldRuns)
	if s.OnSynced != nil {
		s.OnSynced(first)
	}
}

func (s *State) reportRuns(first bool, old []protocol.Workflow) {
	states := make(map[string]protocol.WorkflowState, len(old))
	for _, w := range old {
		states[w.ID] = w.State
	}
	for _, w := range s.data.workflows.Runs {
		if w.State == protocol.WorkflowRunning {
			continue
		}
		was, ok := states[w.ID]
		switch {
		case first:
			s.stopped(w, false)
		case !ok || stopTransition(was, w.State):
			s.stopped(w, true)
		}
	}
}

func (s *State) changed() {
	if s.OnChanged != nil {
		s.OnChanged()
	}
}

func (s *State) push(p protocol.Push) {
	s.afterSync(func() { s.apply(p) })
}

func (s *State) afterSync(fn func()) {
	if d := &s.data; d.syncing {
		d.held = append(d.held, fn)
		return
	}
	fn()
}

func (s *State) apply(p protocol.Push) {
	switch p.Event {
	case "super.chat":
		var ch protocol.Chat
		if json.Unmarshal(p.Payload, &ch) == nil {
			s.UpsertChat(ch)
		}
	case "task":
		var j protocol.Task
		if json.Unmarshal(p.Payload, &j) == nil {
			s.UpsertTask(j)
		}
	case "workflow":
		var w protocol.Workflow
		if json.Unmarshal(p.Payload, &w) == nil {
			s.UpsertWorkflow(w)
		}
	case "session.inputs":
		var n protocol.SessionInputsNote
		if json.Unmarshal(p.Payload, &n) == nil {
			s.sessionInputs(n)
		}
	case "agents.changed", "projects.changed", "machines.changed":
		s.ReloadSetup()
	}
}
