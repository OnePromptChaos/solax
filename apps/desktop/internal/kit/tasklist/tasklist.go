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

func Running(tasks []protocol.Task) bool {
	return slices.ContainsFunc(tasks, func(j protocol.Task) bool { return j.State == protocol.TaskRunning })
}

type Tag func(j protocol.Task) (label string, svg *ui.SVG)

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

func Recent(ended []protocol.Task, tag Tag, open func(loc string)) {
	if len(ended) == 0 {
		return
	}
	widget.Section("recent", widget.SectionSpec{Title: locales.SectionRecent(), Count: text.Count(len(ended))}, func() {
		Rows(ended[:min(len(ended), recentN)], tag, nil, open)
	})
}
