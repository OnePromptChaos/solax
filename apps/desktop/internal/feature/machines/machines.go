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
	rem        *remote.State
	confirm    *widget.Confirm
	open       func(loc string)
	addProject func(machineID string)
	code       *ui.Signal[string]
	embID      *ui.Signal[string]
	rtCfg      *runtimeConfigState
}

func New(rem *remote.State, confirm *widget.Confirm, open func(loc string)) *Page {
	return &Page{
		rem:     rem,
		confirm: confirm,
		open:    open,
		code:    ui.NewSignal(""),
		embID:   ui.NewSignal(""),
		rtCfg:   newRuntimeConfigState(),
	}
}

func (p *Page) SetAddProject(fn func(machineID string)) {
	p.addProject = fn
}

func (p *Page) openAddProject(machineID string) {
	if p.addProject != nil {
		p.addProject(machineID)
	}
}

func (p *Page) Reset() {
	p.code.Set("")
	p.embID.Set("")
	p.rtCfg.reset()
}

type syncKey struct {
	rev uint64
	id  string
}

type machineNav struct {
	embedded  bool
	toList    func()
	toMachine func(id string)
}

func renderPage(embedded bool, spec widget.PageSpec, body func()) {
	if embedded {
		widget.EmbeddedPage(spec, body)
		return
	}
	widget.ShowPage(spec, body)
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavMachines())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	queryID := func() string {
		if rt != nil && rt.Path() == route.Machines {
			return rt.Query("id")
		}
		return r.Query("id")
	}

	ui.Watch(func() syncKey { return syncKey{rev: rev.Get(), id: queryID()} }, func(sk, _ syncKey) {
		if _, ok := find(p.rem.Machines(), sk.id); sk.id != "" && !ok && p.rem.Loaded() && rt != nil {
			rt.Replace(route.Machines)
		}
	})

	nav := machineNav{
		embedded:  false,
		toList:    func() { p.open(route.Machines) },
		toMachine: func(id string) { p.open(route.Machine(id)) },
	}
	ui.DynamicOn(queryID, func(id string) {
		if id == "" {
			p.listView(rev, nav)
			return
		}
		p.machineView(rev, id, nav)
	})
}

func (p *Page) EmbeddedView() {
	rev := widget.Track(p.rem)
	ui.Watch(func() syncKey { return syncKey{rev: rev.Get(), id: p.embID.Get()} }, func(sk, _ syncKey) {
		if _, ok := find(p.rem.Machines(), sk.id); sk.id != "" && !ok && p.rem.Loaded() {
			p.embID.Set("")
		}
	})
	nav := machineNav{
		embedded:  true,
		toList:    func() { p.embID.Set("") },
		toMachine: func(id string) { p.embID.Set(id) },
	}
	ui.DynamicOn(p.embID.Get, func(id string) {
		if id == "" {
			p.listView(rev, nav)
			return
		}
		p.machineView(rev, id, nav)
	})
}

func find(machines []protocol.Machine, id string) (protocol.Machine, bool) {
	i := slices.IndexFunc(machines, func(m protocol.Machine) bool { return m.ID == id })
	if i < 0 {
		return protocol.Machine{}, false
	}
	return machines[i], true
}

func inState(machines []protocol.Machine, st protocol.MachineState) []protocol.Machine {
	return slices.DeleteFunc(slices.Clone(machines), func(m protocol.Machine) bool { return m.State != st })
}

const (
	clisW = 200
	seenW = 76
)

type machineGroup struct {
	key, title string
	list       []protocol.Machine
}

type setupRow struct{ key, label, line string }

func (p *Page) listView(rev *ui.Signal[uint64], nav machineNav) {
	narrow := ui.NewMemo(widget.Narrow)
	pending := func() []protocol.Machine {
		_ = rev.Get()
		return inState(p.rem.Machines(), protocol.MachinePending)
	}
	renderPage(nav.embedded, widget.PageSpec{
		Icon: icon.Machine, Title: locales.NavMachines(), Sub: locales.MachinesHelp(),
		Count: func() string {
			_ = rev.Get()
			return text.Count(len(inState(p.rem.Machines(), protocol.MachineApproved)))
		},
		Actions: func() { widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup) },
	}, func() {
		ui.Show(func() bool { return len(pending()) > 0 }, func() { p.pairView(pending) })

		ui.Dynamic(func() {
			_ = rev.Get()
			machines := p.rem.Machines()
			approved := inState(machines, protocol.MachineApproved)
			revoked := inState(machines, protocol.MachineRevoked)
			if len(approved)+len(revoked) == 0 {
				widget.Card(func() { widget.Note(locales.NoMachinesYet()) })
				return
			}
			wide := !narrow.Get()
			var cols []widget.Caption
			if wide {
				cols = append(cols, widget.Caption{Text: locales.FieldAgentCLIs(), W: clisW, End: true})
			}
			cols = append(cols, widget.Caption{Text: locales.FieldLastSeen(), W: seenW, End: true})
			for _, g := range []machineGroup{
				{"approved", locales.MachinesApproved(), approved},
				{"revoked", locales.MachinesRevoked(), revoked},
			} {
				if len(g.list) == 0 {
					continue
				}
				widget.Group(g.key, widget.GroupSpec{Title: g.title, Count: text.Count(len(g.list)), Cols: cols}, func() {
					for _, m := range g.list {
						p.item(m, wide, nav)
					}
				})
				cols = nil
			}
		})

		c := ui.Current()
		widget.Section("add", widget.SectionSpec{Title: locales.AddMachine(), Note: locales.AddMachineNote()}, func() {
			for _, cmd := range []setupRow{
				{"local", locales.OnThisMac(), "solax setup local"},
				{"daemon", locales.OnAnotherMachine(), "solax daemon start"},
			} {
				widget.Row(cmd.key, cmd.label, "", func() {
					ui.Row().Style(
						s.Height(28), s.Gap(6), s.Padding(0, 2, 0, 10), s.Radius(8), s.Align(s.Center), s.Background(theme.Chip),
					).Children(func() {
						ui.Text(cmd.line).Selectable().Style(s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text), s.SingleLine(true))
						widget.IconButton(icon.Copy, locales.Copy(), func() { c.WriteClipboard(cmd.line) })
					})
				})
			}
		})
	})
}

func (p *Page) pairView(pending func() []protocol.Machine) {
	ui.Row().Key("pair").Style(
		s.Wrap(true), s.Gap(12), s.Align(s.Center), s.Padding(12, 14), s.Radius(12),
		s.Dynamic(func() s.Attr {
			col := theme.For().Attention
			return s.Of(s.Background(col.Alpha(0.1)), s.Shadow(s.BoxShadow{Spread: 1, Color: col.Alpha(0.22), Inset: true}))
		}),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.Basis(240), s.MinWidth(220), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Box().Style(
				s.Width(32), s.Height(32), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					col := theme.For().Attention
					return s.Of(s.Background(col.Alpha(0.14)), s.TextColor(col))
				}),
			).Children(func() {
				ui.Icon(icon.Machine).Style(s.Width(16), s.Height(16))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					list := pending()
					if len(list) == 1 {
						return locales.MachineAsksToJoin(list[0].Name)
					}
					return locales.MachinesAskToJoin(len(list))
				}).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
				ui.Text(locales.PairCodeHelp()).Style(theme.FontSize(12.5), s.LineHeight(1.4), s.TextColor(theme.TextMuted))
			})
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Width(140), s.NoShrink(true)).Children(func() { widget.TextField(p.code, "K7QM-2XRP") })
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

func (p *Page) item(m protocol.Machine, wide bool, nav machineNav) {
	bots := len(p.botsOn(m.ID))
	projects := len(p.projectsOn(m.ID))
	widget.Item(m.ID, m.Name, func() { nav.toMachine(m.ID) }, func() {
		widget.Emblem(icon.Machine, m.Online, widget.EmblemRow)
		widget.Lines(m.Name, nil, locales.BotsAndProjects(bots, projects), "")
		if wide {
			widget.Cell(clisW, true, func() {
				for _, pr := range m.Runtimes {
					if pr.OK {
						widget.RuntimeChip(pr.Kind)
					}
				}
			})
		}
		widget.Cell(seenW, true, func() { widget.CellText(seen(m), !m.Online) })
	})
}

func seen(m protocol.Machine) string {
	switch {
	case m.Online:
		return locales.SeenOnline()
	case m.LastSeen.IsZero():
		return locales.NeverSeen()
	}
	return text.Ago(m.LastSeen)
}

func (p *Page) botsOn(id string) []protocol.Bot {
	return slices.DeleteFunc(slices.Clone(p.rem.Bots()), func(b protocol.Bot) bool { return b.MachineID != id })
}

func (p *Page) projectsOn(id string) []protocol.Project {
	return slices.DeleteFunc(slices.Clone(p.rem.Projects()), func(pr protocol.Project) bool { return pr.MachineID != id })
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

const (
	modelW = 140
	pathW  = 220
)

type machineSyncKey struct {
	rev    uint64
	id     string
	online bool
	state  protocol.MachineState
}

func (p *Page) machineView(rev *ui.Signal[uint64], id string, nav machineNav) {
	machine := func() protocol.Machine {
		_ = rev.Get()
		m, _ := find(p.rem.Machines(), id)
		return m
	}
	ui.Watch(func() machineSyncKey {
		m := machine()
		return machineSyncKey{rev: rev.Get(), id: m.ID, online: m.Online, state: m.State}
	}, func(_, _ machineSyncKey) {
		p.syncRuntimeConfigs(machine())
	})
	narrow := ui.NewMemo(widget.Narrow)
	renderPage(nav.embedded, widget.PageSpec{
		Icon: icon.Machine, TitleFunc: func() string { return machine().Name },
		Parent: locales.NavMachines(), ToParent: nav.toList,
		Lead: func() {
			ui.Dynamic(func() { widget.Emblem(icon.Machine, machine().Online, widget.EmblemPage) })
		},
		Facts: func() {
			ui.Dynamic(func() {
				m := machine()
				var facts []func()
				if m.State != protocol.MachineApproved {
					facts = append(facts, func() { widget.Chip(text.StateWord(string(m.State)), stateMark(m.State)) })
				}
				if !m.Online && !m.LastSeen.IsZero() {
					facts = append(facts, func() { widget.Fact(nil, locales.SeenAgo(text.Ago(m.LastSeen)), false) })
				}
				facts = append(facts, func() { widget.Fact(nil, m.ID, true) })
				widget.Facts(m.Online, facts...)
			})
		},
	}, func() {
		ui.Dynamic(func() {
			m := machine()
			var clisActions func()
			if m.State == protocol.MachineApproved && m.Online {
				clisActions = func() {
					widget.IconButton(icon.Reload, locales.Refresh(), func() {
						p.rem.ReloadSetup()
						p.loadRuntimeConfigs(m.ID)
					})
				}
			}
			widget.Section("clis", widget.SectionSpec{
				Title:   locales.FieldAgentCLIs(),
				Count:   text.Count(len(m.Runtimes)),
				Note:    locales.MachineCLIsNote(),
				Actions: clisActions,
			}, func() {
				if len(m.Runtimes) == 0 {
					widget.Note(locales.RuntimesNotReported())
				}
				for _, pr := range m.Runtimes {
					p.cliRow(m, pr)
				}
			})

			bots := p.botsOn(id)
			widget.Section("bots", widget.SectionSpec{
				Title: locales.NavBots(), Count: text.Count(len(bots)),
				Actions: func() {
					if m.State == protocol.MachineApproved {
						widget.Button(locales.NewBotHere(), widget.PlainButton, false, func() { p.open(route.NewBotOn(m.ID)) })
					}
				},
			}, func() {
				if len(bots) == 0 {
					widget.Note(locales.MachineNoBots())
				}
				for _, b := range bots {
					p.botItem(b)
				}
			})

			projects := p.projectsOn(id)
			widget.Section("projects", widget.SectionSpec{
				Title: locales.NavProjects(), Count: text.Count(len(projects)), Note: locales.MachineProjectsNote(),
				Actions: func() {
					if m.State == protocol.MachineApproved {
						widget.Button(locales.NewProjectHere(), widget.PlainButton, false, func() { p.openAddProject(m.ID) })
					}
				},
			}, func() {
				if len(projects) == 0 {
					widget.Note(locales.MachineNoProjects())
				}
				for _, pr := range projects {
					p.projectItem(pr, !narrow.Get())
				}
			})

			if m.State != protocol.MachineRevoked {
				widget.Section("revoke", widget.SectionSpec{}, func() {
					widget.Row("revoke", locales.RevokeMachineTitle(), locales.RevokeMachineDetail(), func() {
						widget.Button(locales.Revoke(), widget.RemoveButton, false, func() { p.askRevoke(m) })
					})
				})
			}
		})
	})
}

func (p *Page) botItem(b protocol.Bot) {
	widget.Item(b.ID, b.Name, func() { p.open(route.Bot(b.ID)) }, func() {
		widget.Emblem(icon.Runtime(b.Runtime), b.Online, widget.EmblemRow)
		widget.Lines(b.Name, nil, b.Description, locales.NoDescription())
		widget.Cell(modelW, false, func() {
			widget.ModelText(widget.RuntimeModel{Runtime: b.Runtime, Model: b.Model, Effort: remote.Effort(b)})
		})
	})
}

func (p *Page) projectItem(pr protocol.Project, wide bool) {
	widget.Item(pr.ID, pr.Name, func() { p.open(route.Project(pr.ID)) }, func() {
		widget.Emblem(icon.Folder, pr.Online, widget.EmblemRow)
		widget.Lines(pr.Name, func() {
			if pr.Kind == "managed" {
				widget.Chip(locales.MadeBySolax(), widget.MarkQuiet)
			}
		}, pr.Description, locales.NoDescription())
		if wide {
			widget.Cell(pathW, false, func() {
				widget.CellText(pr.Path, true).Style(s.Font("monospace"), theme.FontSize(12))
			})
		}
	})
}

func (p *Page) askRevoke(m protocol.Machine) {
	p.confirm.Ask(widget.Question{
		Title: locales.RevokeMachineQuestion(m.Name), Detail: locales.RevokeMachineDetail(),
		Action: locales.Revoke(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				return p.rem.ReloadSetup, c.RevokeMachine(ctx, m.ID)
			}, nil)
		},
	})
}
