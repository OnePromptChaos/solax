package machines

import (
	"fmt"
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
	return text.Count(len(inState(p.rem.Machines(), protocol.MachineApproved)))
}

func (p *Page) SidebarPending() int {
	return len(inState(p.rem.Machines(), protocol.MachinePending))
}

func (p *Page) SidebarActions() {
	widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
	widget.IconButton(icon.Promote, locales.OpenAll(), func() {
		if p.open != nil {
			p.open(route.Machines)
		}
	})
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		machines := p.rem.Machines()
		pending := inState(machines, protocol.MachinePending)
		approved := inState(machines, protocol.MachineApproved)
		if len(pending) > 0 {
			label := locales.MachinesAskToJoin(len(pending))
			if len(pending) == 1 {
				label = locales.MachineAsksToJoin(pending[0].Name)
			}
			ui.ButtonBase().Key("pending-alert").Label(label).Style(
				s.Padding(8, 10), s.Gap(8), s.Radius(8), s.Align(s.Center), s.Margin(0, 0, 6, 0),
				s.BorderWidth(1), s.BorderColor(theme.Divider),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.Background(pal.Attention.Alpha(0.12)), s.Hover(s.Background(pal.Attention.Alpha(0.18))))
				}),
			).Children(func() {
				widget.StatusIcon("waiting", false, 12)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(label).Style(theme.FontSize(12.5), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
					ui.Text(locales.Approve()).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
				})
			}).OnClick(func() {
				if p.open != nil {
					p.open(route.Machines)
				}
			})
		}
		if len(approved) == 0 && len(pending) == 0 {
			widget.Note(locales.NoMachinesYet())
			return
		}
		if len(approved) > 0 {
			sideHead("approved", locales.MachinesApproved(), len(approved))
			for _, m := range approved {
				p.sideRow(m, shown)
			}
		}
	})
}

func (p *Page) sideRow(m protocol.Machine, shown func(loc string) bool) {
	target := route.Machine(m.ID)
	selected := func() bool { return shown(target) }
	var clis []string
	for _, pr := range m.Runtimes {
		if pr.OK {
			clis = append(clis, string(pr.Kind))
		}
	}
	sub := strings.Join(clis, " · ")
	if sub == "" {
		sub = seen(m)
	}
	agentsCount := len(p.agentsOn(m.ID))
	projectsCount := len(p.projectsOn(m.ID))
	row := widget.SideRow("mac-"+m.ID, selected).Label(m.Name).Tooltip(m.Name).Style(
		s.Height(s.Auto), s.MinHeight(42), s.Padding(6, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			mark, _ := widget.OnOff(m.Online)
			widget.Dot(mark).Style(s.Width(7), s.Height(7), s.Radius(3.5))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(m.Name).Style(
				theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			ui.Text(sub).Style(
				theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		})
		ui.Text(fmt.Sprintf("%da · %dp", agentsCount, projectsCount)).Style(
			theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
		)
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}

func sideHead(key, title string, n int) {
	ui.Row().Key("mhead-"+key).Style(
		s.Height(26), s.Margin(8, 0, 2, 0), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(title).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
		if n > 0 {
			ui.Textf("%d", n).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"))
		}
	})
}
