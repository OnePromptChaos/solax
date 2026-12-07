package agents

import (
	"context"
	"slices"
	"strconv"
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
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem     *remote.State
	confirm *widget.Confirm
	form    form
	draft   draft
	limit   limit
}

type form struct {
	name, machine, runtime, model, desc, instructions string
	limit                                             string
	super                                             bool
	open                                              bool
	busy                                              bool
}

type limit struct {
	agent       string
	base, value string
	busy        bool
}

type draft struct {
	agent      string
	base, text string
	busy       bool
}

func New(rem *remote.State, confirm *widget.Confirm) *Page {
	return &Page{rem: rem, confirm: confirm}
}

func (p *Page) Reset() { p.form, p.draft, p.limit = form{}, draft{}, limit{} }

func (p *Page) View(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavAgents())
	pal := theme.For(c)
	rt := c.Router()
	agents := p.rem.Agents()
	name := r.Query("name")
	cur, ok, exact := pick(agents, func(a protocol.Agent) bool { return a.Name == name })
	if name != "" && !exact && p.rem.Loaded() {
		rt.Replace(route.Agents())
	}
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Agent, Title: locales.NavAgents(), Sub: locales.AgentsSubtitle()}, func() {
		widget.Section(c, "roster", widget.SectionSpec{
			Title: locales.Roster(), Count: text.Count(len(agents)),
			Desc: locales.RosterHelp(),
			Actions: func() {
				widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
				widget.IconButton(c, "new", icon.Plus, locales.NewAgent(), func() { p.form.open = true })
			},
		}, func() {
			if len(agents) == 0 {
				widget.Note(c, locales.AgentsEmpty())
			}
			for _, a := range agents {
				p.item(c, pal, rt, a, ok && !p.form.open && a.Name == cur.Name)
			}
		})
		if ok && !p.form.open {
			p.detail(c, cur)
		} else {
			p.formView(c, rt)
		}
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

func (p *Page) item(c *ui.Context, pal *theme.Palette, rt *ui.Router, a protocol.Agent, selected bool) {
	m, _ := widget.OnOff(a.Online)
	it := widget.ListItem(c, a.ID, selected, a.Name, func() {
		widget.Dot(c, m)
		ui.Text(c, a.Name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Shrink(0)
		if a.Role == "super" {
			widget.Chip(c, locales.NavChat(), widget.MarkAccent)
		}
		ui.Text(c, a.Description).FontSize(13).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		widget.Chip(c, string(a.Runtime), widget.MarkQuiet)
	})
	if it.Clicked() {
		p.form.open = false
		rt.Replace(route.Agent(a.Name))
	}
}

func (p *Page) detail(c *ui.Context, a protocol.Agent) {
	svg, m := icon.Agent, widget.MarkQuiet
	if a.Role == "super" {
		svg, m = icon.Sparkles, widget.MarkAccent
	}
	desc := a.Description
	if desc == "" {
		desc = locales.AgentNoDesc()
	}
	widget.Section(c, "detail-"+a.ID, widget.SectionSpec{
		Title: a.Name, Count: string(a.Runtime), Desc: desc,
		Lead: func() { widget.Avatar(c, svg, m) },
		Actions: func() {
			if a.Role != "super" && widget.Button(c, "make-super", locales.AgentMakeSolax(), widget.PlainButton, false) {
				p.makeSuper(a.Name)
			}
			if widget.Button(c, "remove", locales.AgentRemove(), widget.RemoveButton, false) {
				p.askRemove(a.Name)
			}
		},
	}, func() {
		m, word := widget.OnOff(a.Online)
		widget.Row(c, "status", locales.FieldStatus(), locales.AgentStatusHelp(), func() {
			widget.Dot(c, m)
			widget.ValueText(c, word, false)
		})
		widget.Row(c, "machine", locales.FieldMachine(), "", func() { widget.ValueText(c, a.Machine, false) })
		model := a.Model
		if model == "" {
			model = locales.ModelDefault()
		}
		widget.Row(c, "model", locales.FieldModel(), "", func() { widget.ValueText(c, model, a.Model != "") })
		if a.Role != "super" {
			p.maxConcurrent(c, a)
		}
		if a.Role == "super" {
			widget.Row(c, "role", locales.FieldRole(), locales.AgentRoleHelp(), func() { widget.Chip(c, locales.NavChat(), widget.MarkAccent) })
		}
		p.instructions(c, a)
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

func (p *Page) maxConcurrent(c *ui.Context, a protocol.Agent) {
	lim := &p.limit
	cur := strconv.Itoa(a.MaxConcurrent)
	if lim.agent != a.ID || (lim.value == lim.base && lim.base != cur && !lim.busy) {
		*lim = limit{agent: a.ID, base: cur, value: cur}
	}
	widget.Row(c, "max-concurrent", locales.FieldMaxConcurrent(), locales.FieldMaxConcurrentHelp(), func() {
		ui.Row(c).Width(widget.FieldW).Children(func() {
			widget.Select(c, "max-concurrent", &lim.value, limits(a.MaxConcurrent))
		})
	})
	if lim.value != lim.base && !lim.busy {
		p.saveMaxConcurrent(a)
	}
}

func (p *Page) saveMaxConcurrent(a protocol.Agent) {
	lim := &p.limit
	n, err := strconv.Atoi(lim.value)
	if err != nil {
		lim.value = lim.base
		return
	}
	name, id, value := a.Name, a.ID, lim.value
	lim.busy = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{MaxConcurrent: &n})
		return func() {
			p.rem.UpsertAgent(updated)
			if p.limit.agent == id {
				p.limit = limit{agent: id, base: value, value: value}
			}
		}, err
	}, func(err error) {
		if p.limit.agent != id {
			return
		}
		p.limit.busy = false
		if err != nil {
			p.limit.value = p.limit.base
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

func (p *Page) instructions(c *ui.Context, a protocol.Agent) {
	ed := &p.draft
	if ed.agent != a.ID || (ed.text == ed.base && ed.base != a.Instructions && !ed.busy) {
		*ed = draft{agent: a.ID, base: a.Instructions, text: a.Instructions}
	}
	widget.StackRow(c, "instructions", locales.FieldInstructions(), locales.AgentInstructionsHelp(), func() {
		widget.TextArea(c, "instructions", &ed.text, locales.FieldInstructionsPlaceholder(), 120)
		if ed.text == ed.base {
			return
		}
		ui.Row(c.Key("instructions-actions")).Gap(8).Justify(ui.End).Children(func() {
			if widget.Button(c, "instructions-cancel", locales.Cancel(), widget.PlainButton, ed.busy) {
				ed.text = ed.base
			}
			if widget.Button(c, "instructions-save", locales.Save(), widget.PrimaryButton, ed.busy) {
				p.saveInstructions(a)
			}
		})
	})
}

func (p *Page) saveInstructions(a protocol.Agent) {
	ed := &p.draft
	name, id, text := a.Name, a.ID, strings.TrimSpace(ed.text)
	ed.busy = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{Instructions: &text})
		return func() {
			p.rem.UpsertAgent(updated)
			if p.draft.agent == id {
				p.draft = draft{agent: id, base: text, text: text}
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { p.draft.busy = false })
}

func (p *Page) formView(c *ui.Context, rt *ui.Router) {
	f := &p.form
	machines := approved(p.rem.Machines())
	if f.machine == "" && len(machines) > 0 {
		f.machine = machines[0]
	}
	runtimes := runtimesOf(p.rem.Machines(), f.machine)
	if !slices.Contains(runtimes, f.runtime) && len(runtimes) > 0 {
		f.runtime = runtimes[0]
	}
	ready := !f.busy && strings.TrimSpace(f.name) != "" && f.machine != "" && f.runtime != ""
	closable := len(p.rem.Agents()) > 0
	widget.Section(c, "new-agent", widget.SectionSpec{
		Title: locales.NewAgent(), Desc: locales.NewAgentHelp(),
		Lead: func() { widget.Avatar(c, icon.Plus, widget.MarkAccent) },
		Actions: func() {
			if closable {
				widget.IconButton(c, "close", icon.Close, locales.Close(), func() { f.open = false })
			}
		},
		Footer: func() {
			if closable && widget.Button(c, "cancel", locales.Cancel(), widget.PlainButton, false) {
				p.form = form{machine: f.machine}
			}
			if widget.Button(c, "add-agent", locales.AgentAdd(), widget.PrimaryButton, !ready) {
				p.add(rt)
			}
		},
	}, func() {
		widget.Row(c, "name", locales.FieldName(), locales.FieldNameHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "name", &f.name, "coder") })
		})
		widget.Row(c, "machine", locales.FieldMachine(), locales.FieldMachineHelp(), func() {
			if len(machines) == 0 {
				widget.ValueText(c, locales.NoMachinesYet(), false)
				return
			}
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "machine", &f.machine, machines) })
		})
		widget.Row(c, "runtime", locales.FieldRuntime(), locales.FieldRuntimeHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "runtime", &f.runtime, runtimes) })
		})
		widget.Row(c, "model", locales.FieldModel(), locales.FieldModelHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "model", &f.model, "haiku") })
		})
		if !f.super {
			if f.limit == "" {
				f.limit = "1"
			}
			widget.Row(c, "max-concurrent", locales.FieldMaxConcurrent(), locales.FieldMaxConcurrentHelp(), func() {
				ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "max-concurrent", &f.limit, limits(1)) })
			})
		}
		widget.StackRow(c, "desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
			widget.TextArea(c, "desc", &f.desc, locales.FieldDescPlaceholder(), 72)
		})
		widget.StackRow(c, "instructions", locales.FieldInstructions(), locales.FieldInstructionsHelp(), func() {
			widget.TextArea(c, "instructions", &f.instructions, locales.FieldInstructionsPlaceholder(), 120)
		})
		widget.Row(c, "super", locales.AgentMakeSolax(), locales.FieldSuperHelp(), func() {
			ui.Switch(c, &f.super).Label(locales.AgentMakeSolax())
		})
	})
}

func (p *Page) add(rt *ui.Router) {
	f := &p.form
	req := protocol.CreateAgentRequest{
		Machine: f.machine, Name: strings.TrimSpace(f.name), Runtime: ir.Kind(f.runtime),
		Model: strings.TrimSpace(f.model), Description: strings.TrimSpace(f.desc), Super: f.super,
		Instructions: strings.TrimSpace(f.instructions),
	}
	if n, err := strconv.Atoi(f.limit); err == nil && !f.super {
		req.MaxConcurrent = n
	}
	f.busy = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		a, err := c.CreateAgent(ctx, req)
		return func() {
			p.form = form{machine: req.Machine}
			p.rem.UpsertAgent(a)
			if rt.Path() == route.Agents() {
				rt.Replace(route.Agent(a.Name))
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { p.form.busy = false })
}

const maxLimit = 8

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
