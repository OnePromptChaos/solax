package projects

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) SidebarSubtitle() string {
	return text.Count(len(p.rem.Projects()))
}

func (p *Page) SidebarActions() {
	widget.IconButton(icon.Folder, locales.NewProject(), func() { p.open(route.NewProject) })
	widget.IconButton(icon.Plus, locales.ProjectNewSession(), func() { p.NewSession("") })
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	projects := ui.NewMemoFunc(func() []protocol.Project {
		_ = rev.Get()
		return slices.Clone(p.rem.Projects())
	}, slices.Equal)
	sessions := ui.NewMemoFunc(func() []protocol.Task {
		_ = rev.Get()
		return p.rem.ProjectSessions("")
	}, slices.Equal)
	ui.Dynamic(func() {
		_ = p.resetSeq.Get()
		list := projects.Get()
		if len(list) == 0 {
			widget.Note(locales.ProjectsEmpty())
			return
		}
		byProject := sessionsByProject(sessions.Get())
		byMachine := map[string][]protocol.Project{}
		var machines []string
		for _, pr := range list {
			if _, ok := byMachine[pr.Machine]; !ok {
				machines = append(machines, pr.Machine)
			}
			byMachine[pr.Machine] = append(byMachine[pr.Machine], pr)
		}
		slices.SortFunc(machines, strings.Compare)
		for _, m := range machines {
			sideHead(m, len(byMachine[m]))
			hasAnySessions := false
			for _, pr := range byMachine[m] {
				if len(byProject[pr.ID]) > 0 {
					hasAnySessions = true
					break
				}
			}
			ui.Column().Key("mgroup-" + m).Style(s.Padding(0, 0, 2, 16), s.Gap(2)).Children(func() {
				dashedTreeGuide("mguide-"+m, 9)
				for _, pr := range byMachine[m] {
					p.sideRow(pr, byProject[pr.ID], hasAnySessions, shown)
				}
			})
		}
	})
}

func (p *Page) sideRow(pr protocol.Project, sessions []protocol.Task, alignChevron bool, shown func(loc string) bool) {
	limit := p.sideLimits[pr.ID]
	if limit == nil {
		limit = ui.NewSignal(sidebarBatch)
		p.sideLimits[pr.ID] = limit
	}
	target := route.Project(pr.ID)
	ui.Row().Key("project-"+pr.ID).Style(s.Gap(2), s.Align(s.Center), s.MinHeight(32), s.NoShrink(true)).Children(func() {
		if len(sessions) > 0 {
			disclosure(pr.Name, limit)
		} else if alignChevron {
			ui.Box().Style(s.Width(18), s.NoShrink(true))
		}
		row := widget.SideRow("proj-"+pr.ID, func() bool { return shown(target) }).Label(pr.Name).Tooltip(locales.DirOn(pr.Path, pr.Machine)).Style(
			s.Grow(1), s.MinWidth(0), s.Padding(0, 6), s.Gap(6),
		)
		row.Children(func() {
			ui.Icon(icon.Folder).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(theme.TextMuted))
			ui.Text(pr.Name).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1))
			if !pr.Online {
				ui.Text(locales.Offline()).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
			} else if len(sessions) > 0 {
				ui.Text(text.Count(len(sessions))).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true))
			}
		})
		row.OnClick(func() { p.open(target) })
		widget.IconButton(icon.Plus, locales.ProjectSessionHere(pr.Name), func() { p.NewSession(pr.ID) })
	})
	if len(sessions) == 0 {
		return
	}
	ui.Dynamic(func() {
		n := min(limit.Get(), len(sessions))
		if n == 0 {
			return
		}
		ui.Column().Key("sgroup-" + pr.ID).Style(s.Padding(2, 0, 2, 20), s.Gap(2)).Children(func() {
			dashedTreeGuide("sguide-"+pr.ID, 9)
			for _, j := range sessions[:n] {
				p.sideSession(j, shown)
			}
			historyMore(limit, len(sessions), sidebarBatch)
		})
	})
}

func dashedTreeGuide(key string, x float32) {
	guide := ui.Box().Key(key).PassThrough(true).Style(
		s.Position(s.Absolute), s.Left(x), s.Top(2), s.Bottom(4), s.Width(2),
	)
	guide.Draw(func(p *ui.Painter, r ui.Rect) {
		pal := theme.Peek(p.Theme())
		col := pal.TextFaint.Alpha(0.42)
		if !pal.Dark {
			col = pal.TextFaint.Alpha(0.35)
		}
		cx := r.X + 0.5
		const dash, gap = float32(3), float32(3)
		for y := r.Y; y < r.Y+r.H; y += dash + gap {
			end := min(y+dash, r.Y+r.H)
			p.Line(cx, y, cx, end, 1, col)
		}
	})
}

func disclosure(project string, limit *ui.Signal[int]) {
	label := func() string {
		if limit.Get() > 0 {
			return locales.ProjectSessionsCollapse(project)
		}
		return locales.ProjectSessionsExpand(project)
	}
	ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(18), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Radius(6),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Icon(icon.Chevron).Style(s.Width(10), s.Height(10), s.Rotate(func() float32 {
			if limit.Get() > 0 {
				return 90
			}
			return 0
		}))
	}).OnClick(func() {
		if limit.Peek() > 0 {
			limit.Set(0)
		} else {
			limit.Set(sidebarBatch)
		}
	})
}

func (p *Page) sideSession(j protocol.Task, shown func(loc string) bool) {
	target := route.Task(j.ID)
	title := cmp.Or(j.Title, locales.SessionUntitled())
	label := p.rem.TaskTargetLabel(j)
	status := text.StateWord(string(j.State))
	tip := j.Label(title)
	if label != "" {
		tip += " · " + label
	}
	tip += " · " + status
	row := widget.SideRow("session-"+j.ID, func() bool { return shown(target) }).Label(title).Tooltip(tip).Style(
		s.Height(42), s.Padding(4, 8), s.Gap(7), s.Align(s.Center),
	)
	row.Children(func() {
		widget.StatusIcon(string(j.State), false, 11)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(label).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				if at := cmp.Or(j.UpdatedAt, j.CreatedAt); !at.IsZero() {
					ui.Text(text.Since(at)).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
				}
			})
		})
	})
	row.OnClick(func() { p.openSession(j.ID) })
}

func sideHead(machine string, n int) {
	ui.Row().Key("phead-"+machine).Style(
		s.Height(26), s.Margin(8, 0, 2, 0), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(machine).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Textf("%d", n).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true))
	})
}
