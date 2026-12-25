package remote

import (
	"context"
	"encoding/json"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *State) Workflows() protocol.WorkflowList { return s.data.workflows }

func (s *State) Run(id string) (protocol.Workflow, bool) {
	for _, w := range s.data.workflows.Runs {
		if w.ID == id {
			return w, true
		}
	}
	return protocol.Workflow{}, false
}

func (s *State) Workflow(ref string) (protocol.WorkflowItem, bool) {
	d := &s.data
	e := d.items[ref]
	if e == nil {
		if ref == "" || !s.canLoad() {
			return protocol.WorkflowItem{}, false
		}
		e = &entry[protocol.WorkflowItem]{}
		d.items[ref] = e
	}
	if s.canLoad() && e.due() {
		load(s, e, func(ctx context.Context, c *client.Client) (protocol.WorkflowItem, error) {
			return c.Workflow(ctx, ref)
		}, e.set)
	}
	if e.value.Run != nil {
		s.openWorkflow(*e.value.Run)
	}
	return e.value, e.found()
}

func (s *State) WorkflowNotFound(ref string) bool {
	if e := s.data.items[ref]; e != nil {
		return e.missing
	}
	return s.data.loaded && (ref == "" || s.client == nil)
}

func (s *State) UpsertWorkflow(w protocol.Workflow) {
	d := &s.data
	found := false
	for i := range d.workflows.Runs {
		if d.workflows.Runs[i].ID == w.ID {
			if d.workflows.Runs[i].UpdatedAt.After(w.UpdatedAt) {
				return
			}
			old := d.workflows.Runs[i]
			d.workflows.Runs[i], found = w, true
			if stopTransition(old.State, w.State) {
				s.stopped(w, true)
			}
		}
	}
	if !found {
		d.workflows.Runs = append([]protocol.Workflow{w}, d.workflows.Runs...)
		if w.State != protocol.WorkflowRunning {
			s.stopped(w, true)
		}
	}
	if e := d.items[w.ID]; e != nil && e.value.Run != nil {
		e.value.Run.State = w.State
		e.value.Run.UpdatedAt = w.UpdatedAt
	}
	d.markItem(w.ID)
	if w.State == protocol.WorkflowWaiting && !s.WorkflowReadOnly(w) {
		s.openWorkflow(w)
	}
	if w.Name != "" {
		d.markItem(w.Name)
	}
	s.changed()
	s.notify()
	if !found && w.State == protocol.WorkflowPending && !s.WorkflowReadOnly(w) && s.OnRunPending != nil {
		s.OnRunPending(w)
	}
}

func (s *State) ApproveWorkflow(id string, args json.RawMessage, done func(protocol.Workflow, error)) {
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		w, err := c.ApproveWorkflow(ctx, id, protocol.ApproveWorkflowRequest{Args: args})
		return func() {
			s.UpsertWorkflow(w)
			if done != nil {
				done(w, nil)
			}
		}, err
	}, func(err error) {
		if err != nil && done != nil {
			done(protocol.Workflow{}, err)
		}
	})
}

func stopTransition(was, now protocol.WorkflowState) bool {
	return was.Active() && was != now && now != protocol.WorkflowRunning
}

func (s *State) stopped(w protocol.Workflow, notify bool) {
	if s.OnRunStopped != nil {
		s.OnRunStopped(w, notify)
	}
}

func (s *State) ReloadWorkflows() {
	if !s.canLoad() {
		return
	}
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		l, err := c.Workflows(ctx)
		return func() {
			d := &s.data
			old := d.workflows.Runs
			d.workflows = l
			for _, e := range d.items {
				e.dirty = true
			}
			s.reportRuns(false, old)
			s.changed()
		}, err
	}, nil)
}

func (d *data) markItem(ref string) {
	if e := d.items[ref]; e != nil {
		e.dirty = true
	}
}

func (s *State) workflowRoot(w protocol.Workflow) string {
	id := s.publicID("workflow", w.ID)
	if obj := s.data.objects[id]; obj.RootID != "" {
		return obj.RootID
	}
	if parent := s.parentSession(w.ParentSessionID, w.ChatID); parent != "" {
		return parent
	}
	return id
}

func (s *State) openWorkflow(w protocol.Workflow) {
	s.selectSession("workflow", w.ID, s.workflowRoot(w), "")
}

func (s *State) WorkflowReadOnly(w protocol.Workflow) bool {
	id := s.publicID("workflow", w.ID)
	return s.readOnlySession(id) || s.readOnlySession(s.workflowRoot(w)) || w.RequestedBy == "super" && w.ParentSessionID == ""
}

func (s *State) CanCancelWorkflow(w protocol.Workflow) bool {
	id := s.publicID("workflow", w.ID)
	if s.WorkflowReadOnly(w) {
		return false
	}
	root := s.workflowRoot(w)
	return root == id || s.link != nil && s.link.cancel[id]
}
