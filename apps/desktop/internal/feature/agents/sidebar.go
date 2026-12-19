package agents

import (
	"slices"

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
	return text.Count(len(p.rem.Agents()))
}

func (p *Page) SidebarActions() {
	widget.IconButton(icon.Plus, locales.NewAgent(), func() {
		if p.open != nil {
			p.open(route.NewAgent)
		}
	})
	widget.IconButton(icon.Promote, locales.OpenAll(), func() {
		if p.open != nil {
			p.open(route.Agents)
		}
	})
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		agents := p.rem.Agents()
		if len(agents) == 0 {
			widget.Note(locales.AgentsEmpty())
			return
		}
		load := p.load()
		super := slices.DeleteFunc(slices.Clone(agents), func(a protocol.Agent) bool { return a.Role != "super" })
		workers := slices.DeleteFunc(slices.Clone(agents), func(a protocol.Agent) bool { return a.Role == "super" })
		if len(super) > 0 {
			sideHead("super", locales.NavChat(), 0)
			for _, a := range super {
				p.sideRow(a, load[a.ID], true, shown)
			}
		}
		if len(workers) > 0 {
			sideHead("workers", locales.AgentsWorkers(), len(workers))
			for _, a := range workers {
				p.sideRow(a, load[a.ID], false, shown)
			}
		}
	})
}

func (p *Page) sideRow(a protocol.Agent, w work, isSuper bool, shown func(loc string) bool) {
	target := route.Agent(a.ID)
	selected := func() bool { return shown(target) }
	row := widget.SideRow("agent-"+a.ID, selected).Label(p.rem.AgentLabel(a)).Tooltip(a.Description).Style(
		s.Height(s.Auto), s.MinHeight(42), s.Padding(6, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			if isSuper && p.superBusy() {
				widget.StatusIcon("running", false, 12)
				return
			}
			mark, _ := widget.OnOff(a.Online)
			widget.Dot(mark).Style(s.Width(7), s.Height(7), s.Radius(3.5))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(a.Name).Style(
				theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			ui.Text(string(a.Runtime)+" · "+machineLabel(p.rem.Machines(), a.MachineID)).Style(
				theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		})
		if isSuper {
			label := locales.AgentIdle()
			if p.superBusy() {
				label = locales.AgentBusy()
			}
			widget.Chip(label, widget.MarkQuiet)
		} else {
			widget.Slots(limitOf(a), w.running, false)
		}
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}

func (p *Page) superBusy() bool {
	return slices.ContainsFunc(p.rem.Chats(), func(c protocol.Chat) bool { return c.Busy })
}

func sideHead(key, title string, n int) {
	ui.Row().Key("ahead-"+key).Style(
		s.Height(26), s.Margin(8, 0, 2, 0), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(title).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
		if n > 0 {
			ui.Textf("%d", n).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"))
		}
	})
}
