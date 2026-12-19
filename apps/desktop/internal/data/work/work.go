package work

import (
	"slices"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

type Item struct {
	Task   *protocol.Task
	Run    *protocol.Workflow
	Tasks  []protocol.Task
	Unread bool
}

func (it Item) ID() string {
	if it.Run != nil {
		return it.Run.ID
	}
	return it.Task.ID
}

func (it Item) Title() string {
	if it.Run != nil {
		return it.Run.Title
	}
	return it.Task.Title
}

func (it Item) State() string {
	if it.Run != nil {
		return string(it.Run.State)
	}
	return string(it.Task.State)
}

func (it Item) Started() time.Time {
	if it.Run != nil {
		return it.Run.CreatedAt
	}
	return it.Task.CreatedAt
}

func (it Item) At() time.Time {
	if it.Run != nil {
		return latest(it.Run.UpdatedAt, it.Run.CreatedAt)
	}
	return latest(it.Task.UpdatedAt, it.Task.CreatedAt)
}

func (it Item) Failed() bool { return it.State() == "failed" }

func (it Item) Pending() bool { return it.Run != nil && it.Run.State == protocol.WorkflowPending }

func (it Item) Asks() bool { return it.Run != nil && it.Run.State == protocol.WorkflowWaiting }

func (it Item) Active() bool {
	if it.Run != nil {
		return it.Run.State == protocol.WorkflowRunning
	}
	return it.Task.State.Active()
}

func (it Item) NeedsYou() bool { return it.Pending() || it.Asks() || it.Unread && it.Failed() }

func (it Item) In(project string) bool {
	if project == "" {
		return true
	}
	if it.Run == nil {
		return it.Task.ProjectID == project
	}
	return slices.ContainsFunc(it.Tasks, func(j protocol.Task) bool { return j.ProjectID == project })
}

func TaskMatchesAgent(j protocol.Task, agentID, agentName string) bool {
	if agentID == "" && agentName == "" {
		return true
	}
	if agentID != "" && j.AgentID != "" {
		return j.AgentID == agentID
	}
	return agentName != "" && j.Agent == agentName
}

func (it Item) ByAgent(agentID, agentName string) bool {
	if agentID == "" && agentName == "" {
		return true
	}
	match := func(j protocol.Task) bool {
		return TaskMatchesAgent(j, agentID, agentName)
	}
	if it.Run == nil {
		return match(*it.Task)
	}
	return slices.ContainsFunc(it.Tasks, match)
}

type Lists struct {
	Needs   []Item
	Working []Item
	Ended   []Item
}

func Split(tasks []protocol.Task, runs []protocol.Workflow, unread func(id string) bool) Lists {
	items := make([]Item, 0, len(tasks)+len(runs))
	at := make(map[string]int, len(runs))
	for i := range runs {
		at[runs[i].ID] = len(items)
		items = append(items, Item{Run: &runs[i], Unread: unread(runs[i].ID)})
	}
	for i := range tasks {
		j := &tasks[i]
		if k, ok := at[j.WorkflowID]; ok && j.WorkflowID != "" {
			items[k].Tasks = append(items[k].Tasks, *j)
			continue
		}
		items = append(items, Item{Task: j, Unread: unread(j.ID)})
	}
	for i := range items {
		slices.SortStableFunc(items[i].Tasks, func(a, b protocol.Task) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	slices.SortStableFunc(items, func(a, b Item) int { return b.At().Compare(a.At()) })
	var l Lists
	for _, it := range items {
		switch {
		case it.NeedsYou():
			l.Needs = append(l.Needs, it)
		case it.Active():
			l.Working = append(l.Working, it)
		default:
			l.Ended = append(l.Ended, it)
		}
	}
	slices.SortStableFunc(l.Working, func(a, b Item) int { return b.Started().Compare(a.Started()) })
	return l
}

func (l Lists) In(project string) Lists {
	keep := func(items []Item) []Item {
		var out []Item
		for _, it := range items {
			if it.In(project) {
				out = append(out, it)
			}
		}
		return out
	}
	return Lists{Needs: keep(l.Needs), Working: keep(l.Working), Ended: keep(l.Ended)}
}

func (l Lists) ByAgent(agentID, agentName string) Lists {
	if agentID == "" && agentName == "" {
		return l
	}
	keep := func(items []Item) []Item {
		var out []Item
		for _, it := range items {
			if it.ByAgent(agentID, agentName) {
				out = append(out, it)
			}
		}
		return out
	}
	return Lists{Needs: keep(l.Needs), Working: keep(l.Working), Ended: keep(l.Ended)}
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
