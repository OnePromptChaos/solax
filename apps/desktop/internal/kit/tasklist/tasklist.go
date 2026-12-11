// Package tasklist shows the tasks of an agent or of a project on its page.
package tasklist

import (
	"cmp"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

// Split returns the tasks that run or wait, the running ones first and then
// in the order they started, and the tasks that ended, the last to change
// first.
func Split(tasks []protocol.Task) (active, ended []protocol.Task) {
	for _, j := range tasks {
		if j.State == protocol.TaskRunning || j.State == protocol.TaskQueued {
			active = append(active, j)
		} else {
			ended = append(ended, j)
		}
	}
	slices.SortStableFunc(active, func(a, b protocol.Task) int {
		switch {
		case a.State == b.State:
			return a.CreatedAt.Compare(b.CreatedAt)
		case a.State == protocol.TaskRunning:
			return -1
		}
		return 1
	})
	slices.SortStableFunc(ended, func(a, b protocol.Task) int { return changed(b).Compare(changed(a)) })
	return active, ended
}

func changed(j protocol.Task) time.Time { return cmp.Or(j.UpdatedAt, j.CreatedAt) }

// Running reports whether one of the tasks runs now.
func Running(tasks []protocol.Task) bool {
	return slices.ContainsFunc(tasks, func(j protocol.Task) bool { return j.State == protocol.TaskRunning })
}

// Tag names the other side of a task on a page: its project on the page of
// an agent, and its agent on the page of a project.
type Tag func(j protocol.Task) (label string, svg *ui.SVG)

// Rows shows tasks as TaskRows. A running task shows the time since it
// started, which tick redraws; a queued task shows its state; a task that
// ended shows when it changed last. A click opens the task.
func Rows(tasks []protocol.Task, tag Tag, tick *ui.Signal[uint64], open func(loc string)) {
	for _, j := range tasks {
		label, svg := tag(j)
		state, started, at := j.State, j.CreatedAt, changed(j)
		widget.TaskRow(widget.TaskLine{
			ID: j.ID, State: string(state), Code: protocol.TaskCode(j.Number, ""), Title: j.Title,
			Tag: label, TagIcon: svg,
			When: func() string {
				switch state {
				case protocol.TaskQueued:
					return text.StateWord(string(state))
				case protocol.TaskRunning:
					if tick != nil {
						_ = tick.Get()
					}
					return text.Elapsed(time.Since(started))
				}
				return text.Ago(at)
			},
			Open: func() { open(route.Task(j.ID)) },
		})
	}
}

const recentN = 5

// Recent shows the last tasks that ended as a Section, with the count of all
// of them. It shows nothing when no task ended.
func Recent(ended []protocol.Task, tag Tag, open func(loc string)) {
	if len(ended) == 0 {
		return
	}
	widget.Section("recent", widget.SectionSpec{Title: locales.SectionRecent(), Count: text.Count(len(ended))}, func() {
		Rows(ended[:min(len(ended), recentN)], tag, nil, open)
	})
}
