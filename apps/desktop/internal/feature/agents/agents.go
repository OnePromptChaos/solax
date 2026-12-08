package agents

import (
	"context"
	"slices"
	"strconv"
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
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem      *remote.State
	confirm  *widget.Confirm
	resetSeq *ui.Signal[int]
	form     form
	draft    draft
	effort   choice
	limit    choice
}

type form struct {
	name, machine, runtime, model, effort, desc, instructions *ui.Signal[string]
	limit                                                     *ui.Signal[string]
	super                                                     *ui.Signal[bool]
	open                                                      *ui.Signal[bool]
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
		limit:        ui.NewSignal(strconv.Itoa(defaultLimit)),
		super:        ui.NewSignal(false),
		open:         ui.NewSignal(false),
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
	f.limit.Set(strconv.Itoa(defaultLimit))
	f.super.Set(false)
	f.open.Set(false)
	f.busy.Set(false)
}

type choice struct {
	agent string
	base  *ui.Signal[string]
	value *ui.Signal[string]
	busy  *ui.Signal[bool]
}

func newChoice() choice {
	return choice{
		base:  ui.NewSignal(""),
		value: ui.NewSignal(""),
		busy:  ui.NewSignal(false),
	}
}

func (ch *choice) reset() {
	ch.agent = ""
	ch.base.Set("")
	ch.value.Set("")
	ch.busy.Set(false)
}

func (ch *choice) sync(agentID, cur string) {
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

func New(rem *remote.State, confirm *widget.Confirm) *Page {
	return &Page{
		rem:      rem,
		confirm:  confirm,
		resetSeq: ui.NewSignal(0),
		form:     newForm(),
		draft:    newDraft(),
		effort:   newChoice(),
		limit:    newChoice(),
	}
}

func (p *Page) Reset() {
	p.form.clear("")
	p.draft.reset()
	p.effort.reset()
	p.limit.reset()
	p.resetSeq.Update(func(n int) int { return n + 1 })
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavAgents())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	queryName := func() string {
		if rt != nil && rt.Path() == route.Agents() {
			return rt.Query("name")
		}
		return r.Query("name")
	}

	type syncKey struct {
		rev   uint64
		reset int
		open  bool
		name  string
	}
	ui.Watch(func() syncKey {
		return syncKey{rev: rev.Get(), reset: p.resetSeq.Get(), open: p.form.open.Get(), name: queryName()}
	}, func(sk, _ syncKey) {
		agents := p.rem.Agents()
		cur, ok, exact := pick(agents, func(a protocol.Agent) bool { return a.Name == sk.name })
		if sk.name != "" && !exact && p.rem.Loaded() && rt != nil {
			rt.Replace(route.Agents())
		}
		if ok && !sk.open {
			p.draft.sync(cur)
			p.effort.sync(cur.ID, agentEffort(cur))
			p.limit.sync(cur.ID, strconv.Itoa(cur.MaxConcurrent))
		}
	})

	type formKey struct {
		rev     uint64
		open    bool
		machine string
		runtime string
	}
	ui.Watch(func() formKey {
		return formKey{
			rev:     rev.Get(),
			open:    p.form.open.Get(),
			machine: p.form.machine.Get(),
			runtime: p.form.runtime.Get(),
		}
	}, func(fk, _ formKey) {
		machines := approved(p.rem.Machines())
		machine := fk.machine
		if machine == "" && len(machines) > 0 {
			machine = machines[0]
			p.form.machine.Set(machine)
		}
		runtimes := runtimesOf(p.rem.Machines(), machine)
		runtime := fk.runtime
		if !slices.Contains(runtimes, runtime) && len(runtimes) > 0 {
			runtime = runtimes[0]
			p.form.runtime.Set(runtime)
		}
		efforts := effortChoices(ir.Kind(runtime), "")
		if !slices.Contains(efforts, p.form.effort.Peek()) {
			p.form.effort.Set("")
		}
	})

	widget.ShowPage(widget.PageSpec{Icon: icon.Agent, Title: locales.NavAgents(), Sub: locales.AgentsSubtitle()}, func() {
		widget.Section("roster", widget.SectionSpec{
			Title:     locales.Roster(),
			CountFunc: func() string { _ = rev.Get(); return text.Count(len(p.rem.Agents())) },
			Desc:      locales.RosterHelp(),
			Actions: func() {
				widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
				widget.IconButton(icon.Plus, locales.NewAgent(), func() { p.form.open.Set(true) })
			},
		}, func() {
			ui.Dynamic(func() {
				_ = rev.Get()
				agents := p.rem.Agents()
				if len(agents) == 0 {
					widget.Note(locales.AgentsEmpty())
					return
				}
				cur, ok, _ := pick(agents, func(a protocol.Agent) bool { return a.Name == queryName() })
				for _, a := range agents {
					ag := a
					p.item(rt, ag, func() bool { return ok && !p.form.open.Get() && ag.Name == cur.Name })
				}
			})
		})

		ui.Dynamic(func() {
			_ = rev.Get()
			agents := p.rem.Agents()
			cur, ok, _ := pick(agents, func(a protocol.Agent) bool { return a.Name == queryName() })
			if ok && !p.form.open.Get() {
				p.detail(cur)
			} else {
				p.formView(rt, rev)
			}
		})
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

func (p *Page) item(rt *ui.Router, a protocol.Agent, selected func() bool) {
	m, _ := widget.OnOff(a.Online)
	widget.ListItem(a.ID, selected, a.Name, func() {
		p.form.open.Set(false)
		if rt != nil {
			rt.Replace(route.Agent(a.Name))
		}
	}, func() {
		widget.Dot(m)
		ui.Text(a.Name).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
		if a.Role == "super" {
			widget.Chip(locales.NavChat(), widget.MarkAccent)
		}
		ui.Text(a.Description).Style(s.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		widget.Chip(string(a.Runtime), widget.MarkQuiet)
	})
}

func (p *Page) detail(a protocol.Agent) {
	svg, m := icon.Agent, widget.MarkQuiet
	if a.Role == "super" {
		svg, m = icon.Sparkles, widget.MarkAccent
	}
	desc := a.Description
	if desc == "" {
		desc = locales.AgentNoDesc()
	}
	spec := widget.SectionSpec{
		Title: a.Name, Count: string(a.Runtime), Desc: desc,
		Lead: func() { widget.Avatar(svg, m) },
		Actions: func() {
			if a.Role != "super" {
				widget.Button(locales.AgentMakeSolax(), widget.PlainButton, false, func() { p.makeSuper(a.Name) })
			}
			widget.Button(locales.AgentRemove(), widget.RemoveButton, false, func() { p.askRemove(a.Name) })
		},
		Footer: func() {
			ui.Show(p.draft.dirty, func() {
				widget.Button(locales.Cancel(), widget.PlainButton, p.draft.busy, p.draft.revert)
				widget.Button(locales.Save(), widget.PrimaryButton, p.draft.busy, func() { p.saveDraft(a) })
			})
		},
	}
	widget.Section("detail-"+a.ID, spec, func() {
		mk, word := widget.OnOff(a.Online)
		widget.Row("status", locales.FieldStatus(), locales.AgentStatusHelp(), func() {
			widget.Dot(mk)
			widget.ValueText(word, false)
		})
		widget.Row("machine", locales.FieldMachine(), "", func() { widget.ValueText(a.Machine, false) })
		widget.Row("model", locales.FieldModel(), locales.AgentModelHelp(), func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
				widget.TextField(p.draft.model, locales.ModelDefault())
			})
		})
		p.effortSelect(a)
		if a.Role != "super" {
			p.maxConcurrent(a)
		}
		if a.Role == "super" {
			widget.Row("role", locales.FieldRole(), locales.AgentRoleHelp(), func() { widget.Chip(locales.NavChat(), widget.MarkAccent) })
		}
		widget.StackRow("desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
			widget.TextArea(p.draft.desc, locales.FieldDescPlaceholder(), 72)
		})
		widget.StackRow("instructions", locales.FieldInstructions(), locales.AgentInstructionsHelp(), func() {
			widget.TextArea(p.draft.instr, locales.FieldInstructionsPlaceholder(), 120)
		})
	})
}

func (p *Page) makeSuper(name string) {
	yes := true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		_, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{Super: &yes})
		return p.rem.ReloadSetup, err
	}, nil)
}

func (p *Page) askRemove(name string) {
	p.confirm.Ask(widget.Question{
		Title: locales.AgentRemoveQuestion(name), Detail: locales.AgentRemoveDetail(name),
		Action: locales.AgentRemove(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				return p.rem.ReloadSetup, c.DeleteAgent(ctx, name)
			}, nil)
		},
	})
}

func (p *Page) effortSelect(a protocol.Agent) {
	cur := agentEffort(a)
	widget.Row("effort", locales.FieldEffort(), locales.AgentEffortHelp(), func() {
		ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
			widget.Choose(p.effort.value, effortChoices(a.Runtime, cur), effortLabel, func(next string) {
				if next != p.effort.base.Peek() && !p.effort.busy.Peek() {
					p.saveEffort(a)
				}
			})
		})
	})
}

func (p *Page) saveEffort(a protocol.Agent) {
	ef := &p.effort
	name, id, value := a.Name, a.ID, ef.value.Peek()
	ef.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{Effort: &value})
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

func (p *Page) maxConcurrent(a protocol.Agent) {
	widget.Row("max-concurrent", locales.FieldMaxConcurrent(), locales.FieldMaxConcurrentHelp(), func() {
		ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
			widget.Select(p.limit.value, limits(a.MaxConcurrent), func(next string) {
				if next != p.limit.base.Peek() && !p.limit.busy.Peek() {
					p.saveMaxConcurrent(a)
				}
			})
		})
	})
}

func (p *Page) saveMaxConcurrent(a protocol.Agent) {
	lim := &p.limit
	n, err := strconv.Atoi(lim.value.Peek())
	if err != nil {
		lim.value.Set(lim.base.Peek())
		return
	}
	name, id, value := a.Name, a.ID, lim.value.Peek()
	lim.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{MaxConcurrent: &n})
		return func() {
			p.rem.UpsertAgent(updated)
			if p.limit.agent == id {
				p.limit.base.Set(value)
				p.limit.value.Set(value)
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

func limits(cur int) []string {
	out := make([]string, 0, maxLimit+1)
	for n := 1; n <= maxLimit; n++ {
		out = append(out, strconv.Itoa(n))
	}
	if cur > maxLimit {
		out = append(out, strconv.Itoa(cur))
	}
	return out
}

func (p *Page) saveDraft(a protocol.Agent) {
	ed := &p.draft
	name, id := a.Name, a.ID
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
		updated, err := c.UpdateAgent(ctx, name, req)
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

func (p *Page) formView(rt *ui.Router, rev *ui.Signal[uint64]) {
	f := &p.form
	closable := func() bool { _ = rev.Get(); return len(p.rem.Agents()) > 0 }
	ready := func() bool {
		return !f.busy.Get() && strings.TrimSpace(f.name.Get()) != "" && f.machine.Get() != "" && f.runtime.Get() != ""
	}
	widget.Section("new-agent", widget.SectionSpec{
		Title: locales.NewAgent(), Desc: locales.NewAgentHelp(),
		Lead: func() { widget.Avatar(icon.Plus, widget.MarkAccent) },
		Actions: func() {
			ui.Show(closable, func() {
				widget.IconButton(icon.Close, locales.Close(), func() { f.open.Set(false) })
			})
		},
		Footer: func() {
			ui.Show(closable, func() {
				widget.Button(locales.Cancel(), widget.PlainButton, false, func() {
					f.clear(f.machine.Peek())
				})
			})
			widget.Button(locales.AgentAdd(), widget.PrimaryButton, func() bool { return !ready() }, func() {
				p.add(rt)
			})
		},
	}, func() {
		widget.Row("name", locales.FieldName(), locales.FieldNameHelp(), func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.name, "coder") })
		})
		widget.Row("machine", locales.FieldMachine(), locales.FieldMachineHelp(), func() {
			ui.Dynamic(func() {
				_ = rev.Get()
				machines := approved(p.rem.Machines())
				if len(machines) == 0 {
					widget.ValueText(locales.NoMachinesYet(), false)
					return
				}
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.Select(f.machine, machines) })
			})
		})
		widget.Row("runtime", locales.FieldRuntime(), locales.FieldRuntimeHelp(), func() {
			ui.Dynamic(func() {
				_ = rev.Get()
				runtimes := runtimesOf(p.rem.Machines(), f.machine.Get())
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.Select(f.runtime, runtimes) })
			})
		})
		widget.Row("model", locales.FieldModel(), locales.FieldModelHelp(), func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.model, "haiku") })
		})
		widget.Row("effort", locales.FieldEffort(), locales.FieldEffortHelp(), func() {
			ui.Dynamic(func() {
				efforts := effortChoices(ir.Kind(f.runtime.Get()), "")
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.Choose(f.effort, efforts, effortLabel) })
			})
		})
		ui.Show(func() bool { return !f.super.Get() }, func() {
			widget.Row("max-concurrent", locales.FieldMaxConcurrent(), locales.FieldMaxConcurrentHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.Select(f.limit, limits(defaultLimit)) })
			})
		})
		widget.StackRow("desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
			widget.TextArea(f.desc, locales.FieldDescPlaceholder(), 72)
		})
		widget.StackRow("instructions", locales.FieldInstructions(), locales.AgentInstructionsHelp(), func() {
			widget.TextArea(f.instructions, locales.FieldInstructionsPlaceholder(), 120)
		})
		widget.Row("super", locales.AgentMakeSolax(), locales.FieldSuperHelp(), func() {
			ui.Switch(f.super, locales.AgentMakeSolax())
		})
	})
}

func (p *Page) add(rt *ui.Router) {
	f := &p.form
	req := protocol.CreateAgentRequest{
		Machine: f.machine.Peek(), Name: strings.TrimSpace(f.name.Peek()), Runtime: ir.Kind(f.runtime.Peek()),
		Model: strings.TrimSpace(f.model.Peek()), Effort: strings.TrimSpace(f.effort.Peek()),
		Description: strings.TrimSpace(f.desc.Peek()), Super: f.super.Peek(),
		Instructions: strings.TrimSpace(f.instructions.Peek()),
	}
	if n, err := strconv.Atoi(f.limit.Peek()); err == nil && !f.super.Peek() {
		req.MaxConcurrent = n
	}
	f.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		a, err := c.CreateAgent(ctx, req)
		return func() {
			f.clear(req.Machine)
			p.rem.UpsertAgent(a)
			if rt != nil && ui.Untrack(rt.Path) == route.Agents() {
				rt.Replace(route.Agent(a.Name))
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { f.busy.Set(false) })
}

const (
	defaultLimit = 4
	maxLimit     = 8
)

func agentEffort(a protocol.Agent) string {
	if a.Effort != "" {
		return a.Effort
	}
	if v, ok := a.Options["effort"].(string); ok && v != "" {
		return v
	}
	if v, ok := a.Options["thinking"].(string); ok && v != "" {
		return v
	}
	return ""
}

func effortChoices(runtime ir.Kind, cur string) []string {
	var out []string
	switch runtime {
	case ir.KindPi:
		out = []string{"", "off", "minimal", "low", "medium", "high", "xhigh"}
	case ir.KindCodex:
		out = []string{"", "minimal", "low", "medium", "high", "xhigh"}
	default:
		out = []string{"", "low", "medium", "high", "xhigh", "max"}
	}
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
			out = append(out, m.Name)
		}
	}
	return out
}

func runtimesOf(machines []protocol.Machine, machine string) []string {
	for _, m := range machines {
		if m.Name != machine {
			continue
		}
		var out []string
		for _, dr := range m.Runtimes {
			if dr.OK {
				out = append(out, string(dr.Kind))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	out := make([]string, len(ir.BuiltinKinds))
	for i, k := range ir.BuiltinKinds {
		out[i] = string(k)
	}
	return out
}
