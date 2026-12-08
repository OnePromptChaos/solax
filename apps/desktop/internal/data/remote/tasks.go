package remote

import (
	"context"
	"slices"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *State) Tasks() []protocol.Task { return s.data.tasks }

func (s *State) Task(id string) (protocol.Task, bool) {
	if j, ok := s.listed(id); ok {
		return j, true
	}
	d := &s.data
	e := d.extra[id]
	if e == nil {
		if id == "" || !s.canLoad() {
			return protocol.Task{}, false
		}
		e = &entry[protocol.Task]{}
		d.extra[id] = e
	}
	if s.canLoad() && e.due() {
		load(s, e, func(ctx context.Context, c *client.Client) (protocol.Task, error) {
			return c.Task(ctx, id)
		}, func(j protocol.Task) { s.fetchedTask(id, e, j) })
	}
	return e.value, e.found()
}

func (s *State) TaskNotFound(id string) bool {
	if _, ok := s.listed(id); ok {
		return false
	}
	if e := s.data.extra[id]; e != nil {
		return e.missing
	}
	return s.data.loaded && (id == "" || s.client == nil)
}

func (s *State) UpsertTask(j protocol.Task) {
	d := &s.data
	if j.WorkflowID != "" {
		d.markItem(j.WorkflowID)
	}
	defer func() {
		s.changed()
		s.notify()
	}()
	if i := slices.IndexFunc(d.tasks, func(t protocol.Task) bool { return t.ID == j.ID }); i >= 0 {
		s.replaceTask(&d.tasks[i], j)
		return
	}
	if e := d.extra[j.ID]; e != nil && !e.missing {
		e.loaded = true
		s.replaceTask(&e.value, j)
		return
	}
	delete(d.extra, j.ID)
	d.tasks = append([]protocol.Task{j}, d.tasks...)
	if !j.State.Active() {
		s.ended(j, true)
	}
}

func (s *State) replaceTask(old *protocol.Task, j protocol.Task) {
	if old.UpdatedAt.After(j.UpdatedAt) {
		return
	}
	ended := old.State.Active() && !j.State.Active()
	*old = j
	if ended {
		s.ended(j, true)
	}
}

func (s *State) fetchedTask(id string, e *entry[protocol.Task], j protocol.Task) {
	if _, ok := s.listed(id); ok {
		delete(s.data.extra, id)
	}
	if e.found() && e.value.UpdatedAt.After(j.UpdatedAt) {
		e.finish()
		return
	}
	e.set(j)
}

func (s *State) listed(id string) (protocol.Task, bool) {
	for _, j := range s.data.tasks {
		if j.ID == id {
			return j, true
		}
	}
	return protocol.Task{}, false
}

func (s *State) ended(j protocol.Task, notify bool) {
	if s.OnTaskEnded != nil {
		s.OnTaskEnded(j, notify)
	}
}

func (d *data) activeSessions() map[string]bool {
	ids := map[string]bool{}
	for _, j := range d.tasks {
		if j.State.Active() {
			ids[j.SessionID] = true
		}
	}
	for _, e := range d.extra {
		if e.found() && e.value.State.Active() {
			ids[e.value.SessionID] = true
		}
	}
	return ids
}
