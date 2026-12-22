package bots

import (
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
	return text.Count(len(p.rem.Bots()))
}

func (p *Page) SidebarActions() {
	widget.IconButton(icon.Plus, locales.NewBot(), func() {
		if p.open != nil {
			p.open(route.NewBot)
		}
	})
	widget.IconButton(icon.Promote, locales.OpenAll(), func() {
		if p.open != nil {
			p.open(route.Bots)
		}
	})
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		bots := p.rem.Bots()
		if len(bots) == 0 {
			widget.Note(locales.BotsEmpty())
			return
		}
		load := p.load()
		for _, b := range bots {
			p.sideRow(b, load[b.ID], shown)
		}
	})
}

func (p *Page) sideRow(b protocol.Bot, w work, shown func(loc string) bool) {
	target := route.Bot(b.ID)
	selected := func() bool { return shown(target) }
	row := widget.SideRow("bot-"+b.ID, selected).Label(p.rem.BotLabel(b)).Tooltip(b.Description).Style(
		s.Height(s.Auto), s.MinHeight(42), s.Padding(6, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			mark, _ := widget.OnOff(b.Online)
			widget.Dot(mark).Style(s.Width(7), s.Height(7), s.Radius(3.5))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(b.Name).Style(
				theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			ui.Text(string(b.Runtime)+" · "+machineLabel(p.rem.Machines(), b.MachineID)).Style(
				theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		})
		widget.Slots(limitOf(b), w.running, false)
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}
