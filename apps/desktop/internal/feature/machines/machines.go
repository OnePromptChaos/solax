package machines

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem  *remote.State
	code string
}

func New(rem *remote.State) *Page { return &Page{rem: rem} }

func (p *Page) Reset() { p.code = "" }

func (p *Page) View(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavMachines())
	pal := theme.For(c)
	rt := c.Router()
	machines := p.rem.Machines()
	id := r.Query("id")
	cur, ok, exact := pick(machines, func(m protocol.Machine) bool { return m.ID == id })
	if id != "" && !exact && p.rem.Loaded() {
		rt.Replace(route.Machines())
	}
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Machine, Title: locales.NavMachines(), Sub: locales.MachinesSubtitle()}, func() {
		widget.Section(c, "machines", widget.SectionSpec{
			Title: locales.NavMachines(), Count: text.Count(len(machines)),
			Desc:    locales.MachinesHelp(),
			Actions: func() { widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), p.rem.ReloadSetup) },
		}, func() {
			if len(machines) == 0 {
				widget.Note(c, locales.MachinesEmpty())
			}
			for _, m := range machines {
				item(c, pal, rt, m, ok && m.ID == cur.ID)
			}
		})
		if ok {
			detail(c, cur)
		}
		p.pairView(c)
	})
}

func pick[T any](items []T, is func(T) bool) (item T, ok, exact bool) {
	if i := slices.IndexFunc(items, is); i >= 0 {
		return items[i], true, true
	}
	if len(items) > 0 {
		return items[0], true, false
	}
	return item, false, false
}

func (p *Page) pairView(c *ui.Context) {
	widget.Section(c, "pair", widget.SectionSpec{
		Title: locales.MachineApproveTitle(),
		Desc:  locales.PairHelp(),
	}, func() {
		widget.Row(c, "code", locales.PairCode(), "", func() {
			ui.Row(c).Width(200).Children(func() { widget.TextField(c, "pair-code", &p.code, "K7QM-2XRP") })
			if widget.Button(c, "approve", locales.Approve(), widget.PrimaryButton, strings.TrimSpace(p.code) == "") {
				p.approve(strings.TrimSpace(p.code))
			}
		})
	})
}

func (p *Page) approve(code string) {
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		_, err := c.ApproveMachine(ctx, code)
		return func() {
			p.code = ""
			p.rem.ReloadSetup()
		}, err
	}, nil)
}

func item(c *ui.Context, pal *theme.Palette, rt *ui.Router, m protocol.Machine, selected bool) {
	mk, _ := widget.OnOff(m.Online)
	it := widget.ListItem(c, m.ID, selected, m.Name, func() {
		widget.Dot(c, mk)
		ui.Text(c, m.Name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		if m.State != protocol.MachineApproved {
			widget.Chip(c, text.StateWord(string(m.State)), stateMark(m.State))
		}
		ui.Spacer(c)
		for _, dr := range m.Runtimes {
			if dr.OK {
				widget.Chip(c, string(dr.Kind), widget.MarkQuiet)
			}
		}
		when := locales.SeenOnline()
		if !m.Online && !m.LastSeen.IsZero() {
			when = text.Ago(m.LastSeen)
		} else if !m.Online {
			when = locales.NeverSeen()
		}
		ui.Text(c, when).FontSize(12).TextColor(pal.TextFaint).SingleLine().TextAlign(ui.End).Width(80).Shrink(0)
	})
	if it.Clicked() {
		rt.Replace(route.Machine(m.ID))
	}
}

func stateMark(s protocol.MachineState) widget.Mark {
	switch s {
	case protocol.MachinePending:
		return widget.MarkWarn
	case protocol.MachineRevoked:
		return widget.MarkBad
	}
	return widget.MarkQuiet
}

func detail(c *ui.Context, m protocol.Machine) {
	mk, word := widget.OnOff(m.Online)
	widget.Section(c, "detail-"+m.ID, widget.SectionSpec{
		Title: m.Name, Count: text.StateWord(string(m.State)),
		Lead: func() { widget.Avatar(c, icon.Machine, mk) },
	}, func() {
		widget.Row(c, "status", locales.FieldStatus(), "", func() {
			widget.Dot(c, mk)
			widget.ValueText(c, word, false)
		})
		if !m.LastSeen.IsZero() {
			widget.Row(c, "seen", locales.FieldLastSeen(), "", func() { widget.ValueText(c, text.Ago(m.LastSeen), false) })
		}
		widget.Row(c, "id", locales.FieldMachineID(), "", func() { widget.ValueText(c, m.ID, true) })
		if len(m.Runtimes) == 0 {
			widget.Row(c, "runtimes", locales.FieldAgentCLIs(), locales.RuntimesNotReported(), nil)
		}
		for _, dr := range m.Runtimes {
			help := dr.Version
			if !dr.OK {
				help = dr.Problem
			}
			widget.Row(c, "runtime-"+string(dr.Kind), string(dr.Kind), help, func() {
				if dr.OK {
					widget.Chip(c, locales.RuntimeReady(), widget.MarkGood)
				} else {
					widget.Chip(c, locales.RuntimeNotAvailable(), widget.MarkBad)
				}
			})
		}
	})
}
