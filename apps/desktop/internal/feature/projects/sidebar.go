package projects

import (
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
	widget.IconButton(icon.Plus, locales.NewProject(), func() {
		if p.open != nil {
			p.open(route.NewProject)
		}
	})
	widget.IconButton(icon.Promote, locales.OpenAll(), func() {
		if p.open != nil {
			p.open(route.Projects)
		}
	})
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		projects := p.rem.Projects()
		if len(projects) == 0 {
			widget.Note(locales.ProjectsEmpty())
			return
		}
		type stat struct{ total, running int }
		stats := map[string]stat{}
		for _, j := range p.rem.Tasks() {
			st := stats[j.ProjectID]
			st.total++
			if j.State.Active() {
				st.running++
			}
			stats[j.ProjectID] = st
		}
		byMachine := map[string][]protocol.Project{}
		var machines []string
		for _, pr := range projects {
			if _, ok := byMachine[pr.Machine]; !ok {
				machines = append(machines, pr.Machine)
			}
			byMachine[pr.Machine] = append(byMachine[pr.Machine], pr)
		}
		slices.SortFunc(machines, strings.Compare)
		for _, m := range machines {
			list := byMachine[m]
			sideHead(m, len(list))
			for _, pr := range list {
				st := stats[pr.ID]
				p.sideRow(pr, st.total, st.running, shown)
			}
		}
	})
}

func (p *Page) sideRow(pr protocol.Project, total, running int, shown func(loc string) bool) {
	target := route.Project(pr.ID)
	selected := func() bool { return shown(target) }
	row := widget.SideRow("proj-"+pr.ID, selected).Label(pr.Name).Tooltip(locales.DirOn(pr.Path, pr.Machine)).Style(
		s.Height(s.Auto), s.MinHeight(42), s.Padding(6, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Folder).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(pr.Name).Style(
				theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			ui.Text(pr.Path).Style(
				s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		})
		if running > 0 {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				widget.StatusIcon("running", false, 10)
				ui.Textf("%d", running).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true))
			})
		} else if total > 0 {
			ui.Textf("%d", total).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
		}
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}

func sideHead(machine string, n int) {
	ui.Row().Key("phead-"+machine).Style(
		s.Height(26), s.Margin(8, 0, 2, 0), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(machine).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Textf("%d", n).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true))
	})
}
