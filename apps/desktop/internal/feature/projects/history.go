package projects

import (
	"cmp"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/tasklist"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	sidebarBatch = 4
	historyBatch = 8
)

func sessionsByProject(all []protocol.Task) map[string][]protocol.Task {
	byProject := make(map[string][]protocol.Task)
	for _, session := range all {
		byProject[session.ProjectID] = append(byProject[session.ProjectID], session)
	}
	return byProject
}

func (p *Page) sessionHistory(sessions, children func() []protocol.Task) {
	limit := ui.NewSignal(historyBatch)
	widget.Section("sessions", widget.SectionSpec{Title: locales.NavChats()}, func() {
		ui.Dynamic(func() {
			list := sessions()
			if len(list) == 0 {
				widget.Note(locales.NoSessionsYet() + " " + locales.ProjectNoSessions())
				return
			}
			for _, j := range list[:min(limit.Get(), len(list))] {
				title := cmp.Or(j.Title, locales.SessionUntitled())
				label := p.rem.TaskTargetLabel(j)
				svg := icon.Runtime(p.rem.TaskRuntime(j))
				widget.ListItem(j.ID, nil, title, func() { p.openSession(j.ID) }, func() {
					widget.StatusIcon(string(j.State), false, 12)
					ui.Text(title).Style(theme.FontSize(13), s.TextColor(theme.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
					if label != "" {
						widget.MetaItem(func() *ui.SVG { return svg }, func() string { return label }, s.MaxWidth(160))
					}
					if at := cmp.Or(j.UpdatedAt, j.CreatedAt); !at.IsZero() {
						ui.Text(text.Ago(at)).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
					}
				})
			}
			historyMore(limit, len(list), historyBatch)
		})
	})
	taskLimit := ui.NewSignal(historyBatch)
	running := ui.NewMemo(func() bool { return tasklist.Running(children()) })
	tick := widget.Ticking(running.Get)
	ui.Dynamic(func() {
		tasks := children()
		if len(tasks) == 0 {
			return
		}
		active, ended := tasklist.Split(tasks)
		list := slices.Concat(active, ended)
		widget.Section("delegated", widget.SectionSpec{Title: locales.ProjectDelegatedTasks(), Count: text.Count(len(list))}, func() {
			tasklist.Rows(list[:min(taskLimit.Get(), len(list))], targetTag, tick, p.open)
			historyMore(taskLimit, len(list), historyBatch)
		})
	})
}

func historyMore(limit *ui.Signal[int], total, batch int) {
	if total <= batch {
		return
	}
	label, next := locales.ShowLess(), batch
	if left := total - limit.Get(); left > 0 {
		label = locales.ShowMore(min(left, batch))
		next = limit.Get() + batch
	}
	ui.ButtonBase().Label(label).Style(
		s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Text(label).Style(theme.FontSize(12))
	}).OnClick(func() { limit.Set(next) })
}
