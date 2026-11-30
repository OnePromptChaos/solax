package main

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *desktop) machinesPage(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavMachines())
	pal := theme.For(c)
	rt := c.Router()
	machines := d.rem.Machines()
	id := r.Query("id")
	cur, ok, exact := pick(machines, func(m protocol.Machine) bool { return m.ID == id })
	if id != "" && !exact && d.rem.Loaded() {
		rt.Replace(route.Machines())
	}
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Machine, Title: locales.NavMachines(), Sub: locales.MachinesSubtitle()}, func() {
		widget.Section(c, "machines", widget.SectionSpec{
			Title: locales.NavMachines(), Count: text.Count(len(machines)),
			Desc:    locales.MachinesHelp(),
			Actions: func() { widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), d.rem.ReloadSetup) },
		}, func() {
			if len(machines) == 0 {
				widget.Note(c, locales.MachinesEmpty())
			}
			for _, m := range machines {
				machineItem(c, pal, rt, m, ok && m.ID == cur.ID)
			}
		})
		if ok {
			machineDetail(c, cur)
		}
		widget.Section(c, "pair", widget.SectionSpec{
			Title: locales.MachineApproveTitle(),
			Desc:  locales.PairHelp(),
		}, func() {
			widget.Row(c, "code", locales.PairCode(), "", func() {
				ui.Row(c).Width(200).Children(func() { widget.TextField(c, "pair-code", &d.pairCode, "K7QM-2XRP") })
				if widget.Button(c, "approve", locales.Approve(), widget.PrimaryButton, strings.TrimSpace(d.pairCode) == "") {
					code := strings.TrimSpace(d.pairCode)
					d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
						_, err := c.ApproveMachine(ctx, code)
						return func() { d.pairCode = ""; d.rem.ReloadSetup() }, err
					}, nil)
				}
			})
		})
	})
}

func machineItem(c *ui.Context, pal *theme.Palette, rt *ui.Router, m protocol.Machine, selected bool) {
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

func machineDetail(c *ui.Context, m protocol.Machine) {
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

func (d *desktop) settingsPage(c *ui.Context, r *ui.Route) {
	r.Title(locales.Settings())
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Gear, Title: locales.Settings(), Sub: locales.SettingsSubtitle()}, func() {
		d.sh.LookView(c)
		d.sidebarForm(c)
		d.localForm(c)
		d.serverForm(c)
		d.profilesView(c)
	})
}

func (d *desktop) serverForm(c *ui.Context) {
	ready := strings.TrimSpace(d.setName) != "" && strings.TrimSpace(d.setServer) != ""
	widget.Section(c, "server", widget.SectionSpec{
		Title: locales.SettingsServer(), Desc: locales.ServerHelp(),
		Actions: func() { d.connChip(c) },
		Footer: func() {
			if widget.Button(c, "save", locales.SaveConnect(), widget.PrimaryButton, !ready) {
				d.saveServer()
			}
		},
	}, func() {
		widget.Row(c, "profile", locales.FieldProfile(), locales.ProfileHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "profile", &d.setName, "local") })
		})
		widget.Row(c, "url", locales.FieldServerURL(), "", func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "url", &d.setServer, "http://127.0.0.1:8740") })
		})
		widget.Row(c, "token", locales.FieldToken(), locales.TokenHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "token", &d.setToken, "sxc_…").Password() })
		})
	})
}

func (d *desktop) connChip(c *ui.Context) {
	conn := d.rem.Conn()
	m := widget.MarkBad
	switch conn.State {
	case remote.Connected:
		m = widget.MarkGood
	case remote.Connecting:
		m = widget.MarkWarn
	}
	ui.Row(c.Key("conn")).Gap(6).AlignItems(ui.Center).Tooltip(strings.TrimSpace(conn.Server + "\n" + shell.ErrorText(conn.Err))).Children(func() {
		widget.Dot(c, m)
		ui.Text(c, text.StateWord(conn.State)).FontSize(12.5).TextColor(theme.For(c).TextMuted).SingleLine()
	})
}

func (d *desktop) saveServer() {
	p, token := profile.Profile{Name: d.setName, Server: d.setServer}, d.setToken
	go func() {
		err := d.profiles.Save(p, token)
		if err == nil {
			err = d.profiles.Use(strings.TrimSpace(p.Name))
		}
		if err == nil {
			_, tok, cerr := d.profiles.Current()
			if cerr == nil {
				err = client.New(strings.TrimRight(p.Server, "/"), tok).Ping(context.Background())
			}
		}
		d.update(func() {
			d.setToken = ""
			if err != nil {
				d.sh.ReportError(locales.SettingsError(shell.ErrorText(err)))
				return
			}
			d.sh.Push(route.Chat())
		})
		if err == nil {
			d.connect()
		}
	}()
}

func (d *desktop) profilesView(c *ui.Context) {
	ps := d.profiles.List()
	if len(ps) == 0 {
		return
	}
	widget.Section(c, "profiles", widget.SectionSpec{Title: locales.SavedProfiles(), Count: text.Count(len(ps))}, func() {
		for _, p := range ps {
			widget.Row(c, p.Name, p.Name, p.Server, func() {
				if widget.Button(c, "use", locales.Use(), widget.PlainButton, false) {
					name := p.Name
					go func() {
						if err := d.profiles.Use(name); err != nil {
							d.update(func() { d.sh.ReportError(shell.ErrorText(err)) })
							return
						}
						d.connect()
					}()
				}
			})
		}
	})
}

func (d *desktop) localForm(c *ui.Context) {
	widget.Section(c, "local", widget.SectionSpec{Title: locales.ThisMac()}, func() {
		if d.localErr != nil {
			help := locales.LocalHint()
			if !errors.Is(d.localErr, profile.ErrNoLocal) {
				help += " " + d.localErr.Error()
			}
			widget.Row(c, "setup", locales.LocalNotSetUp(), help, func() {
				if widget.Button(c, "local-check", locales.CheckAgain(), widget.PlainButton, false) {
					go d.checkLocal()
				}
			})
			return
		}
		if !d.local.Loopback() {
			widget.Row(c, "remote", locales.AnotherHost(), locales.LocalRemote(d.local.Server), nil)
			return
		}
		inUse := d.setName == profile.LocalName && d.setServer == d.local.Server
		label := locales.UseThisServer()
		if inUse {
			label = locales.InUse()
		}
		widget.Row(c, "local", locales.LocalServer(), locales.LocalRuns(d.local.Server), func() {
			if widget.Button(c, "local-use", label, widget.PlainButton, inUse) {
				go d.useLocal()
			}
		})
	})
}

func (d *desktop) sidebarForm(c *ui.Context) {
	widget.Section(c, "sidebar", widget.SectionSpec{Title: locales.SidebarSection()}, func() {
		widget.Row(c, "grouping", locales.GroupTasksBy(), locales.GroupTasksHelp(), func() {
			ui.Row(c).Width(180).Children(func() {
				if id, ok := widget.Choose(c, "grouping", d.grouping, groupingIDs(), groupingLabel); ok {
					d.grouping = id
					d.savePrefs()
				}
			})
		})
	})
}
