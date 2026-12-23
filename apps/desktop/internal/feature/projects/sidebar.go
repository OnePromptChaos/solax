package projects

import (
	"cmp"
	"math"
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
			mProjects := byMachine[m]
			ui.Column().Key("mgroup-" + m).Style(s.Gap(0), s.Padding(0, 0, 4, 0)).Children(func() {
				for i, pr := range mProjects {
					p.sideRow(pr, byProject[pr.ID], i == len(mProjects)-1, shown)
				}
			})
		}
	})
}

const (
	treeOuterW = 20
	treeOuterX = 10.5
	treeInnerW = 18
	treeInnerX = 8.0
)

func (p *Page) sideRow(pr protocol.Project, sessions []protocol.Task, lastProject bool, shown func(loc string) bool) {
	limit := p.sideLimits[pr.ID]
	if limit == nil {
		limit = ui.NewSignal(sidebarBatch)
		p.sideLimits[pr.ID] = limit
	}
	target := route.Project(pr.ID)
	ui.Row().Key("project-"+pr.ID).Style(s.Align(s.Stretch), s.MinHeight(32), s.NoShrink(true)).Children(func() {
		treeBranch("pbr-"+pr.ID, lastProject, treeOuterW, treeOuterX)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(2), s.Padding(1, 0)).Children(func() {
			if len(sessions) > 0 {
				disclosure(pr.Name, limit)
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
	})
	if len(sessions) == 0 {
		return
	}
	ui.Dynamic(func() {
		n := min(limit.Get(), len(sessions))
		if n == 0 {
			return
		}
		hasMore := len(sessions) > sidebarBatch
		ui.Row().Key("sblock-" + pr.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			treeTrunk("ptrunk-"+pr.ID, !lastProject, treeOuterW, treeOuterX)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
				for i, j := range sessions[:n] {
					isLast := i == n-1 && !hasMore
					ui.Row().Key("srow-" + j.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
						treeBranch("sbr-"+j.ID, isLast, treeInnerW, treeInnerX)
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(1, 0)).Children(func() {
							p.sideSession(j, shown)
						})
					})
				}
				if hasMore {
					ui.Row().Key("smore-" + pr.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
						treeBranch("sbr-more-"+pr.ID, true, treeInnerW, treeInnerX)
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
							historyMore(limit, len(sessions), sidebarBatch)
						})
					})
				}
			})
		})
	})
}

func treeLineColor(pal *theme.Palette) s.Color {
	if pal.Dark {
		return pal.TextFaint.Alpha(0.36)
	}
	return pal.TextFaint.Alpha(0.34)
}

func snapPixel(v float32) float32 {
	return float32(math.Floor(float64(v))) + 0.5
}

func treeBranch(key string, isLast bool, width, trunkX float32) {
	box := ui.Box().Key(key).PassThrough(true).Style(s.Width(width), s.NoShrink(true))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := treeLineColor(theme.Peek(p.Theme()))
		x := snapPixel(r.X + trunkX)
		cy := snapPixel(r.Y + r.H/2)
		if isLast {
			p.Line(x, r.Y, x, cy+0.5, 1, col)
		} else {
			p.Line(x, r.Y, x, r.Y+r.H, 1, col)
		}
		p.Line(x, cy, r.X+r.W-2, cy, 1, col)
	})
}

func treeTrunk(key string, draw bool, width, trunkX float32) {
	box := ui.Box().Key(key).PassThrough(true).Style(s.Width(width), s.NoShrink(true))
	if !draw {
		return
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := treeLineColor(theme.Peek(p.Theme()))
		x := snapPixel(r.X + trunkX)
		p.Line(x, r.Y, x, r.Y+r.H, 1, col)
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
		s.Width(16), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Radius(6),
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
		s.Grow(1), s.MinWidth(0), s.Height(42), s.Padding(4, 8), s.Gap(7), s.Align(s.Center),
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
