package tasks

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/tasklist"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func History(r *ui.Route, rem *remote.State, openSession func(string), newSession func()) {
	r.Title(locales.NavChats())
	rev := widget.Track(rem)
	query := ui.NewSignal("")
	const pageSize = 30
	limit := ui.NewSignal(pageSize)
	ui.Watch(query.Get, func(_, _ string) { limit.Set(pageSize) })
	sessions := ui.NewMemoFunc(func() []protocol.Task {
		_ = rev.Get()
		return rem.ProjectSessions("")
	}, slices.Equal)
	matches := ui.NewMemoFunc(func() []protocol.Task {
		return matchingSessions(sessions.Get(), query.Get())
	}, slices.Equal)
	visible := func() []protocol.Task {
		rows := matches.Get()
		return rows[:min(len(rows), limit.Get())]
	}
	tick := widget.Ticking(func() bool { return tasklist.Running(visible()) })
	widget.ShowPage(widget.PageSpec{
		Icon: icon.NavChat, Title: locales.NavChats(),
		Count:   func() string { return text.Count(len(sessions.Get())) },
		Actions: func() { widget.Button(locales.ProjectNewSession(), widget.PrimaryButton, false, newSession) },
	}, func() {
		widget.TextField(query, locales.SessionSearch())
		ui.Dynamic(func() {
			if len(sessions.Get()) == 0 {
				_ = rev.Get()
				label := locales.NoSessionsYet()
				if !rem.Loaded() {
					label = locales.Loading()
				}
				widget.Note(label)
				return
			}
			rows := matches.Get()
			if len(rows) == 0 {
				widget.Note(locales.SessionNoMatches())
				return
			}
			batch := visible()
			widget.Section("sessions", widget.SectionSpec{}, func() {
				tasklist.Rows(batch, func(j protocol.Task) (string, *ui.SVG) {
					target := rem.TaskTargetLabel(j)
					label := target
					if j.Project != "" {
						label = j.Project
						if target != "" {
							label += " · " + target
						}
					}
					return label, icon.Folder
				}, tick, func(loc string) {
					if id, ok := route.TaskID(loc); ok {
						openSession(id)
					}
				})
			})
			if n := len(rows) - len(batch); n > 0 {
				widget.Button(locales.ShowMore(min(n, pageSize)), widget.PlainButton, false, func() { limit.Update(func(n int) int { return n + pageSize }) })
			}
		})
	})
}

func matchingSessions(all []protocol.Task, query string) []protocol.Task {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	var out []protocol.Task
	for _, j := range all {
		if strings.Contains(strings.ToLower(j.Label(j.Title)+" "+j.TargetLabel()+" "+j.Project), q) {
			out = append(out, j)
		}
	}
	return out
}
