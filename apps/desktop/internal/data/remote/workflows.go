package remote

import (
	"context"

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
			d.workflows.Runs[i], found = w, true
		}
	}
	if !found {
		d.workflows.Runs = append([]protocol.Workflow{w}, d.workflows.Runs...)
	}
	d.markItem(w.ID)
	if w.Name != "" {
		d.markItem(w.Name)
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
			d.workflows = l
			for _, e := range d.items {
				e.dirty = true
			}
		}, err
	}, nil)
}

func (d *data) markItem(ref string) {
	if e := d.items[ref]; e != nil {
		e.dirty = true
	}
}
