package agents

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/tasklist"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem      *remote.State
	confirm  *widget.Confirm
	open     func(loc string)
	resetSeq *ui.Signal[int]
	form     form
	draft    draft
	effort   choice[string]
	limit    choice[int]
}

type form struct {
	name, machine, runtime, model, effort, desc, instructions *ui.Signal[string]
	limit                                                     *ui.Signal[int]
	super                                                     *ui.Signal[bool]
	busy                                                      *ui.Signal[bool]
}

func newForm() form {
	return form{
		name:         ui.NewSignal(""),
		machine:      ui.NewSignal(""),
		runtime:      ui.NewSignal(""),
		model:        ui.NewSignal(""),
		effort:       ui.NewSignal(""),
		desc:         ui.NewSignal(""),
		instructions: ui.NewSignal(""),
		limit:        ui.NewSignal(defaultLimit),
		super:        ui.NewSignal(false),
		busy:         ui.NewSignal(false),
	}
}

func (f *form) clear(keepMachine string) {
	f.name.Set("")
	f.machine.Set(keepMachine)
	f.runtime.Set("")
	f.model.Set("")
	f.effort.Set("")
	f.desc.Set("")
	f.instructions.Set("")
	f.limit.Set(defaultLimit)
	f.super.Set(false)
	f.busy.Set(false)
}

// choice is a setting of an agent that saves as soon as it changes: base is
// the value on the server, and value the one on the screen.
type choice[T comparable] struct {
	agent string
	base  *ui.Signal[T]
	value *ui.Signal[T]
	busy  *ui.Signal[bool]
}

func newChoice[T comparable]() choice[T] {
	var zero T
	return choice[T]{
		base:  ui.NewSignal(zero),
		value: ui.NewSignal(zero),
		busy:  ui.NewSignal(false),
	}
}

func (ch *choice[T]) reset() {
	var zero T
	ch.agent = ""
	ch.base.Set(zero)
	ch.value.Set(zero)
	ch.busy.Set(false)
}

func (ch *choice[T]) sync(agentID string, cur T) {
	if ch.agent != agentID || (ch.value.Peek() == ch.base.Peek() && ch.base.Peek() != cur && !ch.busy.Peek()) {
		ch.agent = agentID
		ch.base.Set(cur)
		ch.value.Set(cur)
	}
}

type draft struct {
	agent     string
	baseModel *ui.Signal[string]
	model     *ui.Signal[string]
	baseDesc  *ui.Signal[string]
	desc      *ui.Signal[string]
	baseInstr *ui.Signal[string]
	instr     *ui.Signal[string]
	busy      *ui.Signal[bool]
}

func newDraft() draft {
	return draft{
		baseModel: ui.NewSignal(""),
		model:     ui.NewSignal(""),
		baseDesc:  ui.NewSignal(""),
		desc:      ui.NewSignal(""),
		baseInstr: ui.NewSignal(""),
		instr:     ui.NewSignal(""),
		busy:      ui.NewSignal(false),
	}
}

func (d *draft) reset() {
	d.agent = ""
	d.baseModel.Set("")
	d.model.Set("")
	d.baseDesc.Set("")
	d.desc.Set("")
	d.baseInstr.Set("")
	d.instr.Set("")
	d.busy.Set(false)
}

func (d *draft) sync(a protocol.Agent) {
	if d.agent != a.ID {
		d.agent = a.ID
		d.baseModel.Set(a.Model)
		d.model.Set(a.Model)
		d.baseDesc.Set(a.Description)
		d.desc.Set(a.Description)
		d.baseInstr.Set(a.Instructions)
		d.instr.Set(a.Instructions)
		d.busy.Set(false)
		return
	}
	if d.busy.Peek() {
		return
	}
	if d.model.Peek() == d.baseModel.Peek() && d.baseModel.Peek() != a.Model {
		d.baseModel.Set(a.Model)
		d.model.Set(a.Model)
	}
	if d.desc.Peek() == d.baseDesc.Peek() && d.baseDesc.Peek() != a.Description {
		d.baseDesc.Set(a.Description)
		d.desc.Set(a.Description)
	}
	if d.instr.Peek() == d.baseInstr.Peek() && d.baseInstr.Peek() != a.Instructions {
		d.baseInstr.Set(a.Instructions)
		d.instr.Set(a.Instructions)
	}
}

func (d *draft) dirty() bool {
	return d.model.Get() != d.baseModel.Get() ||
		d.desc.Get() != d.baseDesc.Get() ||
		d.instr.Get() != d.baseInstr.Get()
}

func (d *draft) revert() {
	d.model.Set(d.baseModel.Peek())
	d.desc.Set(d.baseDesc.Peek())
	d.instr.Set(d.baseInstr.Peek())
}

// New makes the page. open opens a location: a task in the panel, or a page
// in the middle.
func New(rem *remote.State, confirm *widget.Confirm, open func(loc string)) *Page {
	return &Page{
		rem:      rem,
		confirm:  confirm,
		open:     open,
		resetSeq: ui.NewSignal(0),
		form:     newForm(),
		draft:    newDraft(),
		effort:   newChoice[string](),
		limit:    newChoice[int](),
	}
}

func (p *Page) Reset() {
	p.form.clear("")
	p.draft.reset()
	p.effort.reset()
	p.limit.reset()
	p.resetSeq.Update(func(n int) int { return n + 1 })
}

type syncKey struct {
	rev            uint64
	reset          int
	id, legacyName string
}

type viewKey struct {
	id     string
	create bool
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavAgents())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	query := func(key string) string {
		if rt != nil && rt.Path() == route.Agents {
			return rt.Query(key)
		}
		return r.Query(key)
	}

	ui.Watch(func() syncKey {
		return syncKey{rev: rev.Get(), reset: p.resetSeq.Get(), id: query("id"), legacyName: query("name")}
	}, func(sk, _ syncKey) {
		if sk.id == "" {
			if sk.legacyName != "" && p.rem.Loaded() && rt != nil {
				if a, ok := p.rem.AgentByName(sk.legacyName); ok {
					rt.Replace(route.Agent(a.ID))
				} else {
					rt.Replace(route.Agents)
				}
			}
			return
		}
		a, ok := p.rem.AgentByID(sk.id)
		if !ok {
			if p.rem.Loaded() && rt != nil {
				rt.Replace(route.Agents)
			}
			return
		}
		p.draft.sync(a)
		p.effort.sync(a.ID, remote.Effort(a))
		p.limit.sync(a.ID, limitOf(a))
	})

	ui.Watch(func() string { return query("machine") }, func(machine, _ string) {
		if machine != "" {
			p.form.machine.Set(machine)
		}
	})

	ui.DynamicOn(func() viewKey {
		return viewKey{id: query("id"), create: query("new") != ""}
	}, func(k viewKey) {
		switch {
		case k.create:
			p.newView(rt, rev)
		case k.id != "":
			p.agentView(rt, rev, k.id)
		default:
			p.listView(rev)
		}
	})
}

// limitOf is the number of tasks that the daemon runs at the same time for the
// agent: its Max concurrent, and at least one.
func limitOf(a protocol.Agent) int { return max(a.MaxConcurrent, 1) }

const (
	modelW   = 140
	machineW = 120
	loadW    = 72
)

func (p *Page) listView(rev *ui.Signal[uint64]) {
	narrow := ui.NewMemo(widget.Narrow)
	widget.ShowPage(widget.PageSpec{
		Icon: icon.Agent, Title: locales.NavAgents(), Sub: locales.RosterHelp(),
		Count: func() string { _ = rev.Get(); return text.Count(len(p.rem.Agents())) },
		Actions: func() {
			widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
			widget.Button(locales.NewAgent(), widget.PrimaryButton, false, func() { p.open(route.NewAgent) })
		},
	}, func() {
		ui.Dynamic(func() {
			_ = rev.Get()
			agents := p.rem.Agents()
			if len(agents) == 0 {
				widget.Card(func() { widget.Note(locales.AgentsEmpty()) })
				return
			}
			load := p.load()
			wide := !narrow.Get()
			cols := []widget.Caption{{Text: locales.FieldModel(), W: modelW}}
			if wide {
				cols = append(cols, widget.Caption{Text: locales.FieldMachine(), W: machineW})
			}
			cols = append(cols, widget.Caption{Text: locales.ColRunning(), W: loadW, End: true})

			super := slices.DeleteFunc(slices.Clone(agents), func(a protocol.Agent) bool { return a.Role != "super" })
			workers := slices.DeleteFunc(slices.Clone(agents), func(a protocol.Agent) bool { return a.Role == "super" })
			if len(super) > 0 {
				widget.Group("solax", widget.GroupSpec{Title: locales.NavChat(), Cols: cols}, func() {
					for _, a := range super {
						p.item(a, load, wide)
					}
				})
				cols = nil
			}
			if len(workers) > 0 {
				widget.Group("workers", widget.GroupSpec{Title: locales.AgentsWorkers(), Count: text.Count(len(workers)), Cols: cols}, func() {
					for _, a := range workers {
						p.item(a, load, wide)
					}
				})
			}
		})
	})
}

// work counts the tasks of an agent that run now and that wait in its queue.
type work struct{ running, queued int }

func (p *Page) load() map[string]work {
	out := map[string]work{}
	for _, j := range p.rem.Tasks() {
		id := p.taskAgentID(j)
		w := out[id]
		switch j.State {
		case protocol.TaskRunning:
			w.running++
		case protocol.TaskQueued:
			w.queued++
		default:
			continue
		}
		out[id] = w
	}
	return out
}

func (p *Page) solaxBusy() bool {
	return slices.ContainsFunc(p.rem.Chats(), func(ch protocol.Chat) bool { return ch.Busy })
}

func (p *Page) item(a protocol.Agent, load map[string]work, wide bool) {
	label := p.rem.AgentLabel(a)
	widget.Item(a.ID, label, func() { p.open(route.Agent(a.ID)) }, func() {
		widget.Emblem(icon.Runtime(a.Runtime), a.Online, widget.EmblemRow)
		empty := locales.NoDescription()
		if a.Role == "super" {
			empty = locales.AgentRoleHelp()
		}
		name := a.Name
		if !wide {
			name = label
		}
		widget.Lines(name, func() {
			if a.Role == "super" {
				widget.Chip(locales.NavChat(), widget.MarkAccent)
			}
		}, a.Description, empty)
		widget.Cell(modelW, false, func() {
			widget.ModelText(widget.RuntimeModel{Runtime: a.Runtime, Model: a.Model, Effort: remote.Effort(a)})
		})
		if wide {
			widget.Cell(machineW, false, func() {
				ui.Icon(icon.Machine).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextFaint), s.NoShrink(true))
				widget.CellText(strings.TrimSuffix(machineLabel(p.rem.Machines(), a.MachineID), ".local"), true)
			})
		}
		widget.Cell(loadW, true, func() {
			switch {
			case !a.Online:
				widget.CellText(locales.Offline(), true)
			case a.Role == "super" && p.solaxBusy():
				widget.StatusIcon(string(protocol.TaskRunning), false, 11)
				widget.CellText(locales.AgentBusy(), false)
			case a.Role == "super":
				widget.CellText(locales.AgentIdle(), true)
			default:
				w, limit := load[a.ID], limitOf(a)
				widget.Slots(limit, w.running, false)
				widget.CellText(fmt.Sprintf("%d/%d", w.running, limit), false).Style(s.FontFeatures("tnum"))
			}
		})
	})
}

func (p *Page) agentView(rt *ui.Router, rev *ui.Signal[uint64], id string) {
	agent := func() protocol.Agent {
		_ = rev.Get()
		a, _ := p.rem.AgentByID(id)
		return a
	}
	label := func() string { return p.rem.AgentLabel(agent()) }
	super := ui.NewMemo(func() bool { return agent().Role == "super" })
	toList := func() { p.open(route.Agents) }

	widget.ShowPage(widget.PageSpec{
		Icon: icon.Agent, TitleFunc: label, Parent: locales.NavAgents(), ToParent: toList,
		Lead: func() {
			ui.Dynamic(func() {
				a := agent()
				widget.Emblem(icon.Runtime(a.Runtime), a.Online, widget.EmblemPage)
			})
		},
		Facts: func() {
			ui.Dynamic(func() {
				a := agent()
				facts := []func(){
					func() { widget.Fact(icon.Runtime(a.Runtime), string(a.Runtime), false) },
					func() { widget.FactLink(icon.Machine, a.Machine, func() { p.open(route.Machine(a.MachineID)) }) },
				}
				if a.Role == "super" {
					facts = append([]func(){func() { widget.Chip(locales.NavChat(), widget.MarkAccent) }}, facts...)
				}
				widget.Facts(a.Online, facts...)
			})
		},
		Actions: func() {
			ui.Show(func() bool { return !super.Get() }, func() {
				widget.Button(locales.AgentMakeSolax(), widget.PlainButton, false, func() { p.makeSuper(id) })
			})
		},
		Float: func() {
			ui.Show(p.draft.dirty, func() {
				widget.SaveBar(p.draft.busy.Get, p.draft.revert, func() { p.saveDraft(agent()) })
			})
		},
	}, func() {
		ui.Show(func() bool { return !super.Get() }, func() {
			p.nowView(rev, agent)
			widget.Section("routing", widget.SectionSpec{Title: locales.SectionRouting()}, func() {
				widget.StackRow("desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
					widget.TextArea(p.draft.desc, locales.FieldDescPlaceholder(), 52)
				})
			})
		})

		widget.Section("session", widget.SectionSpec{Title: locales.SectionSession(), Note: locales.SessionNote()}, func() {
			widget.Row("model", locales.FieldModel(), "", func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
					ui.Dynamic(func() {
						a := agent()
						models := p.rem.RuntimeModels(a.MachineID, a.Machine, a.Runtime)
						widget.ModelField(p.draft.model, models, locales.ModelDefault())
					})
				})
			})
			widget.Row("effort", locales.FieldEffort(), "", func() {
				ui.Dynamic(func() {
					a := agent()
					models := p.rem.RuntimeModels(a.MachineID, a.Machine, a.Runtime)
					curModel := strings.TrimSpace(p.draft.model.Get())
					ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
						widget.Choose(p.effort.value, effortChoices(a.Runtime, models, curModel, p.effort.base.Peek()), effortLabel, func(next string) {
							if next != p.effort.base.Peek() && !p.effort.busy.Peek() {
								p.saveEffort(agent())
							}
						})
					})
				})
			})
			widget.StackRow("instructions", locales.FieldInstructions(), locales.FieldInstructionsHelp(), func() {
				widget.TextArea(p.draft.instr, locales.FieldInstructionsPlaceholder(), 120)
			})
		})

		ui.Dynamic(func() {
			_ = rev.Get()
			_, ended := tasklist.Split(p.tasksOf(id))
			tasklist.Recent(ended, projectTag, p.open)
		})

		widget.Section("remove", widget.SectionSpec{}, func() {
			ui.Dynamic(func() {
				name := label()
				widget.Row("remove", locales.RemoveTitle(name), locales.AgentRemoveDetail(name), func() {
					widget.Button(locales.AgentRemove(), widget.RemoveButton, false, func() { p.askRemove(rt, id, name) })
				})
			})
		})
	})
}

func (p *Page) taskAgentID(j protocol.Task) string {
	if j.AgentID != "" {
		return j.AgentID
	}
	a, _ := p.rem.AgentByName(j.Agent)
	return a.ID
}

func (p *Page) tasksOf(id string) []protocol.Task {
	return slices.DeleteFunc(slices.Clone(p.rem.Tasks()), func(j protocol.Task) bool { return p.taskAgentID(j) != id })
}

func projectTag(j protocol.Task) (string, *ui.SVG) { return j.Project, icon.Folder }

// nowView shows how many tasks the agent runs out of its Max concurrent, sets
// the limit, and lists the tasks that run or wait.
func (p *Page) nowView(rev *ui.Signal[uint64], agent func() protocol.Agent) {
	active := func() []protocol.Task {
		_ = rev.Get()
		list, _ := tasklist.Split(p.tasksOf(agent().ID))
		return list
	}
	running := ui.NewMemo(func() bool { return tasklist.Running(active()) })
	tick := widget.Ticking(running.Get)

	widget.Section("now", widget.SectionSpec{Title: locales.SectionNow()}, func() {
		ui.Row().Key("load").Style(s.Gap(14), s.Align(s.Center), s.Padding(14, widget.SectionPad)).Children(func() {
			ui.Dynamic(func() {
				var w work
				for _, j := range active() {
					if j.State == protocol.TaskRunning {
						w.running++
					} else {
						w.queued++
					}
				}
				limit := p.limit.value.Get()
				widget.Slots(limit, w.running, true)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(locales.RunningOf(w.running, limit)).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.FontFeatures("tnum"))
					if w.queued > 0 {
						ui.Text(locales.QueuedTasks(w.queued)).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
					}
				})
			})
			ui.Text(locales.FieldMaxConcurrent()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.NoShrink(true))
			widget.Stepper(p.limit.value, 1, max(maxLimit, p.limit.base.Peek()), p.limit.busy.Get, func(int) {
				p.saveMaxConcurrent(agent())
			})
		})
		ui.Dynamic(func() { tasklist.Rows(active(), projectTag, tick, p.open) })
	})
}

func (p *Page) makeSuper(id string) {
	yes := true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		_, err := c.UpdateAgent(ctx, id, protocol.UpdateAgentRequest{Super: &yes})
		return p.rem.ReloadSetup, err
	}, nil)
}

func (p *Page) askRemove(rt *ui.Router, id, name string) {
	p.confirm.Ask(widget.Question{
		Title: locales.AgentRemoveQuestion(name), Detail: locales.AgentRemoveDetail(name),
		Action: locales.AgentRemove(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				return func() {
					if rt != nil && ui.Untrack(func() string { return rt.Query("id") }) == id {
						rt.Replace(route.Agents)
					}
					p.rem.ReloadSetup()
				}, c.DeleteAgent(ctx, id)
			}, nil)
		},
	})
}

func (p *Page) saveEffort(a protocol.Agent) {
	ef := &p.effort
	id, value := a.ID, ef.value.Peek()
	ef.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, id, protocol.UpdateAgentRequest{Effort: &value})
		return func() {
			p.rem.UpsertAgent(updated)
			if p.effort.agent == id {
				p.effort.base.Set(value)
				p.effort.value.Set(value)
			}
		}, err
	}, func(err error) {
		if p.effort.agent != id {
			return
		}
		p.effort.busy.Set(false)
		if err != nil {
			p.effort.value.Set(p.effort.base.Peek())
		}
	})
}

func (p *Page) saveMaxConcurrent(a protocol.Agent) {
	lim := &p.limit
	id, n := a.ID, lim.value.Peek()
	if n == lim.base.Peek() || lim.busy.Peek() {
		return
	}
	lim.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, id, protocol.UpdateAgentRequest{MaxConcurrent: &n})
		return func() {
			p.rem.UpsertAgent(updated)
			if p.limit.agent == id {
				p.limit.base.Set(n)
				p.limit.value.Set(n)
			}
		}, err
	}, func(err error) {
		if p.limit.agent != id {
			return
		}
		p.limit.busy.Set(false)
		if err != nil {
			p.limit.value.Set(p.limit.base.Peek())
		}
	})
}

func (p *Page) saveDraft(a protocol.Agent) {
	ed := &p.draft
	id := a.ID
	model := strings.TrimSpace(ed.model.Peek())
	desc := strings.TrimSpace(ed.desc.Peek())
	instr := strings.TrimSpace(ed.instr.Peek())
	var req protocol.UpdateAgentRequest
	if ed.model.Peek() != ed.baseModel.Peek() {
		req.Model = &model
	}
	if ed.desc.Peek() != ed.baseDesc.Peek() {
		req.Description = &desc
	}
	if ed.instr.Peek() != ed.baseInstr.Peek() {
		req.Instructions = &instr
	}
	ed.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, id, req)
		return func() {
			p.rem.UpsertAgent(updated)
			if p.draft.agent == id {
				p.draft.baseModel.Set(updated.Model)
				p.draft.model.Set(updated.Model)
				p.draft.baseDesc.Set(updated.Description)
				p.draft.desc.Set(updated.Description)
				p.draft.baseInstr.Set(updated.Instructions)
				p.draft.instr.Set(updated.Instructions)
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { p.draft.busy.Set(false) })
}

type formKey struct {
	rev              uint64
	machine, runtime string
}

func (p *Page) newView(rt *ui.Router, rev *ui.Signal[uint64]) {
	f := &p.form
	ui.Watch(func() formKey {
		return formKey{rev: rev.Get(), machine: f.machine.Get(), runtime: f.runtime.Get()}
	}, func(fk, _ formKey) {
		machines := approved(p.rem.Machines())
		machine := fk.machine
		if !slices.Contains(machines, machine) && len(machines) > 0 {
			machine = machines[0]
			f.machine.Set(machine)
		}
		runtimes := readyRuntimes(probesOf(p.rem.Machines(), machine))
		if !slices.Contains(runtimes, protocol.Kind(fk.runtime)) && len(runtimes) > 0 {
			f.runtime.Set(string(runtimes[0]))
		}
		models := p.rem.RuntimeModels(machine, "", protocol.Kind(f.runtime.Peek()))
		if !slices.Contains(effortChoices(protocol.Kind(f.runtime.Peek()), models, f.model.Peek(), ""), f.effort.Peek()) {
			f.effort.Set("")
		}
	})
	ready := func() bool {
		return !f.busy.Get() && strings.TrimSpace(f.name.Get()) != "" && f.machine.Get() != "" && f.runtime.Get() != ""
	}
	leave := func() {
		f.clear(f.machine.Peek())
		if rt != nil && rt.CanGoBack() {
			rt.Back()
			return
		}
		p.open(route.Agents)
	}

	widget.ShowPage(widget.PageSpec{
		Icon: icon.Agent, Title: locales.NewAgent(), Sub: locales.NewAgentHelp(),
		Parent: locales.NavAgents(), ToParent: func() { p.open(route.Agents) },
	}, func() {
		widget.Section("agent", widget.SectionSpec{}, func() {
			widget.Row("name", locales.FieldName(), locales.FieldNameHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.name, "coder") })
			})
			widget.StackRow("desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
				widget.TextArea(f.desc, locales.FieldDescPlaceholder(), 52)
			})
			widget.Row("super", locales.AgentMakeSolax(), locales.FieldSuperHelp(), func() {
				ui.Switch(f.super, "").Label(locales.AgentMakeSolax())
			})
		})

		widget.Section("where", widget.SectionSpec{Title: locales.WhereItRuns()}, func() {
			widget.Row("machine", locales.FieldMachine(), "", func() {
				ui.Dynamic(func() {
					_ = rev.Get()
					machines := approved(p.rem.Machines())
					if len(machines) == 0 {
						widget.ValueText(locales.NoMachinesYet(), false)
						return
					}
					ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
						widget.Choose(f.machine, machines, func(id string) string {
							return machineLabel(p.rem.Machines(), id)
						})
					})
				})
			})
			widget.StackRow("runtime", locales.FieldRuntime(), locales.FieldRuntimeHelp(), func() {
				ui.Row().Key("runtimes").Style(s.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						_ = rev.Get()
						for _, pr := range probesOf(p.rem.Machines(), f.machine.Get()) {
							runtimeTile(f.runtime, pr)
						}
					})
				})
			})
			ui.Show(func() bool { return !f.super.Get() }, func() {
				widget.Row("max-concurrent", locales.FieldMaxConcurrent(), locales.FieldMaxConcurrentHelp(), func() {
					widget.Stepper(f.limit, 1, maxLimit, nil, nil)
				})
			})
		})

		widget.Section("session", widget.SectionSpec{Title: locales.SectionSession(), Footer: func() {
			widget.Button(locales.Cancel(), widget.PlainButton, false, leave)
			widget.Button(locales.AgentAdd(), widget.PrimaryButton, func() bool { return !ready() }, func() { p.add(rt) })
		}}, func() {
			widget.Row("model", locales.FieldModel(), locales.FieldModelHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
					ui.Dynamic(func() {
						_ = rev.Get()
						models := p.rem.RuntimeModels(f.machine.Get(), "", protocol.Kind(f.runtime.Get()))
						widget.ModelField(f.model, models, locales.ModelDefault())
					})
				})
			})
			widget.Row("effort", locales.FieldEffort(), "", func() {
				ui.Dynamic(func() {
					_ = rev.Get()
					k := protocol.Kind(f.runtime.Get())
					models := p.rem.RuntimeModels(f.machine.Get(), "", k)
					curModel := strings.TrimSpace(f.model.Get())
					ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
						widget.Choose(f.effort, effortChoices(k, models, curModel, ""), effortLabel)
					})
				})
			})
			widget.StackRow("instructions", locales.FieldInstructions(), locales.FieldInstructionsHelp(), func() {
				widget.TextArea(f.instructions, locales.FieldInstructionsPlaceholder(), 72)
			})
		})
	})
}

// runtimeTile is one runtime that the machine reported. A runtime that the
// machine cannot run shows its problem and cannot be picked.
func runtimeTile(value *ui.Signal[string], pr protocol.RuntimeProbe) {
	k := string(pr.Kind)
	note := pr.Version
	if !pr.OK {
		note = pr.Problem
	}
	picked := func() bool { return value.Get() == k }
	b := ui.ButtonBase().Key(k).Label(k).Role(ui.RoleRadio).Checked(picked).Disabled(!pr.OK).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(10), s.Padding(8, 10), s.Radius(10), s.Align(s.Center),
		s.Disabled(s.Opacity(0.5)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			ring := s.BoxShadow{Spread: 1, Color: pal.Divider, Inset: true}
			if picked() {
				ring = s.BoxShadow{Spread: 1.5, Color: pal.Text, Inset: true}
			}
			return s.Of(s.Shadow(ring), s.Hover(s.Background(pal.RowHover)))
		}),
	).Children(func() {
		widget.Emblem(icon.Runtime(pr.Kind), false, widget.EmblemSmall)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(k).Style(theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true))
			if note != "" {
				attrs := []s.Attr{theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0)}
				if pr.OK {
					attrs = append(attrs, s.Font("monospace"))
				}
				ui.Text(note).Style(attrs...)
			}
		})
	})
	if pr.OK {
		b.OnClick(func() { value.Set(k) })
	}
}

func (p *Page) add(rt *ui.Router) {
	f := &p.form
	req := protocol.CreateAgentRequest{
		Machine: f.machine.Peek(), Name: strings.TrimSpace(f.name.Peek()), Runtime: protocol.Kind(f.runtime.Peek()),
		Model: strings.TrimSpace(f.model.Peek()), Effort: strings.TrimSpace(f.effort.Peek()),
		Description: strings.TrimSpace(f.desc.Peek()), Super: f.super.Peek(),
		Instructions: strings.TrimSpace(f.instructions.Peek()),
	}
	if !f.super.Peek() {
		req.MaxConcurrent = f.limit.Peek()
	}
	f.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		a, err := c.CreateAgent(ctx, req)
		return func() {
			f.clear(req.Machine)
			p.rem.UpsertAgent(a)
			if rt != nil && ui.Untrack(func() string { return rt.Query("new") }) != "" {
				rt.Replace(route.Agent(a.ID))
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { f.busy.Set(false) })
}

const (
	defaultLimit = 4
	maxLimit     = 8
)

func effortChoices(runtime protocol.Kind, models []protocol.ModelInfo, model, cur string) []string {
	out := append([]string{""}, protocol.ModelEfforts(runtime, models, model)...)
	if cur != "" && !slices.Contains(out, cur) {
		out = append(out, cur)
	}
	return out
}

func effortLabel(v string) string {
	if v == "" {
		return locales.EffortDefault()
	}
	return v
}

func approved(machines []protocol.Machine) []string {
	var out []string
	for _, m := range machines {
		if m.State == protocol.MachineApproved {
			out = append(out, m.ID)
		}
	}
	return out
}

func machineLabel(machines []protocol.Machine, id string) string {
	for _, m := range machines {
		if m.ID == id {
			if slices.ContainsFunc(machines, func(other protocol.Machine) bool {
				return other.ID != id && other.Name == m.Name && other.State == protocol.MachineApproved
			}) {
				return m.Name + " · " + id
			}
			return m.Name
		}
	}
	return id
}

func probesOf(machines []protocol.Machine, machineID string) []protocol.RuntimeProbe {
	for _, m := range machines {
		if m.ID == machineID && len(m.Runtimes) > 0 {
			return m.Runtimes
		}
	}
	out := make([]protocol.RuntimeProbe, len(protocol.BuiltinKinds))
	for i, k := range protocol.BuiltinKinds {
		out[i] = protocol.RuntimeProbe{Kind: k, OK: true}
	}
	return out
}

func readyRuntimes(probes []protocol.RuntimeProbe) []protocol.Kind {
	var out []protocol.Kind
	for _, pr := range probes {
		if pr.OK {
			out = append(out, pr.Kind)
		}
	}
	return out
}
