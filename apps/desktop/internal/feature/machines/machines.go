package machines

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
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
	code *ui.Signal[string]
}

func New(rem *remote.State) *Page { return &Page{rem: rem, code: ui.NewSignal("")} }

func (p *Page) Reset() { p.code.Set("") }

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavMachines())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	queryID := func() string {
		if rt != nil && rt.Path() == route.Machines() {
			return rt.Query("id")
		}
		return r.Query("id")
	}

	type syncKey struct {
		rev uint64
		id  string
	}
	ui.Watch(func() syncKey { return syncKey{rev: rev.Get(), id: queryID()} }, func(sk, _ syncKey) {
		_, _, exact := pick(p.rem.Machines(), func(m protocol.Machine) bool { return m.ID == sk.id })
		if sk.id != "" && !exact && p.rem.Loaded() && rt != nil {
			rt.Replace(route.Machines())
		}
	})

	widget.ShowPage(widget.PageSpec{Icon: icon.Machine, Title: locales.NavMachines(), Sub: locales.MachinesSubtitle()}, func() {
		widget.Section("machines", widget.SectionSpec{
			Title:     locales.NavMachines(),
			CountFunc: func() string { _ = rev.Get(); return text.Count(len(p.rem.Machines())) },
			Desc:      locales.MachinesHelp(),
			Actions:   func() { widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup) },
		}, func() {
			ui.Dynamic(func() {
				_ = rev.Get()
				machines := p.rem.Machines()
				if len(machines) == 0 {
					widget.Note(locales.MachinesEmpty())
					return
				}
				cur, ok, _ := pick(machines, func(m protocol.Machine) bool { return m.ID == queryID() })
				for _, m := range machines {
					mc := m
					item(rt, mc, func() bool { return ok && mc.ID == cur.ID })
				}
			})
		})

		ui.Dynamic(func() {
			_ = rev.Get()
			cur, ok, _ := pick(p.rem.Machines(), func(m protocol.Machine) bool { return m.ID == queryID() })
			if ok {
				detail(cur)
			}
		})

		p.pairView()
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

func (p *Page) pairView() {
	widget.Section("pair", widget.SectionSpec{
		Title: locales.MachineApproveTitle(),
		Desc:  locales.PairHelp(),
	}, func() {
		widget.Row("code", locales.PairCode(), "", func() {
			ui.Row().Style(s.Width(200)).Children(func() { widget.TextField(p.code, "K7QM-2XRP") })
			widget.Button(locales.Approve(), widget.PrimaryButton, func() bool {
				return strings.TrimSpace(p.code.Get()) == ""
			}, func() {
				p.approve(strings.TrimSpace(p.code.Peek()))
			})
		})
	})
}

func (p *Page) approve(code string) {
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		_, err := c.ApproveMachine(ctx, code)
		return func() {
			p.code.Set("")
			p.rem.ReloadSetup()
		}, err
	}, nil)
}

func item(rt *ui.Router, m protocol.Machine, selected func() bool) {
	mk, _ := widget.OnOff(m.Online)
	widget.ListItem(m.ID, selected, m.Name, func() {
		if rt != nil {
			rt.Replace(route.Machine(m.ID))
		}
	}, func() {
		widget.Dot(mk)
		ui.Text(m.Name).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		if m.State != protocol.MachineApproved {
			widget.Chip(text.StateWord(string(m.State)), stateMark(m.State))
		}
		ui.Spacer()
		for _, dr := range m.Runtimes {
			if dr.OK {
				widget.Chip(string(dr.Kind), widget.MarkQuiet)
			}
		}
		when := locales.SeenOnline()
		if !m.Online && !m.LastSeen.IsZero() {
			when = text.Ago(m.LastSeen)
		} else if !m.Online {
			when = locales.NeverSeen()
		}
		ui.Text(when).Style(s.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.TextAlign(s.End), s.Width(80), s.NoShrink(true))
	})
}

func stateMark(st protocol.MachineState) widget.Mark {
	switch st {
	case protocol.MachinePending:
		return widget.MarkWarn
	case protocol.MachineRevoked:
		return widget.MarkBad
	}
	return widget.MarkQuiet
}

func detail(m protocol.Machine) {
	mk, word := widget.OnOff(m.Online)
	widget.Section("detail-"+m.ID, widget.SectionSpec{
		Title: m.Name, Count: text.StateWord(string(m.State)),
		Lead: func() { widget.Avatar(icon.Machine, mk) },
	}, func() {
		widget.Row("status", locales.FieldStatus(), "", func() {
			widget.Dot(mk)
			widget.ValueText(word, false)
		})
		if !m.LastSeen.IsZero() {
			widget.Row("seen", locales.FieldLastSeen(), "", func() { widget.ValueText(text.Ago(m.LastSeen), false) })
		}
		widget.Row("id", locales.FieldMachineID(), "", func() { widget.ValueText(m.ID, true) })
		if len(m.Runtimes) == 0 {
			widget.Row("runtimes", locales.FieldAgentCLIs(), locales.RuntimesNotReported(), nil)
		}
		for _, dr := range m.Runtimes {
			help := dr.Version
			if !dr.OK {
				help = dr.Problem
			}
			ok := dr.OK
			widget.Row("runtime-"+string(dr.Kind), string(dr.Kind), help, func() {
				if ok {
					widget.Chip(locales.RuntimeReady(), widget.MarkGood)
				} else {
					widget.Chip(locales.RuntimeNotAvailable(), widget.MarkBad)
				}
			})
		}
	})
}
