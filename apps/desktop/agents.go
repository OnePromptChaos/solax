package main

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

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

func (d *desktop) agentsPage(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavAgents())
	pal := theme.For(c)
	rt := c.Router()
	agents := d.rem.Agents()
	name := r.Query("name")
	cur, ok, exact := pick(agents, func(a protocol.Agent) bool { return a.Name == name })
	if name != "" && !exact && d.rem.Loaded() {
		rt.Replace(route.Agents())
	}
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Agent, Title: locales.NavAgents(), Sub: locales.AgentsSubtitle()}, func() {
		widget.Section(c, "roster", widget.SectionSpec{
			Title: locales.Roster(), Count: text.Count(len(agents)),
			Desc: locales.RosterHelp(),
			Actions: func() {
				widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), d.rem.ReloadSetup)
				widget.IconButton(c, "new", icon.Plus, locales.NewAgent(), func() { d.form.open = true })
			},
		}, func() {
			if len(agents) == 0 {
				widget.Note(c, locales.AgentsEmpty())
			}
			for _, a := range agents {
				d.agentItem(c, pal, rt, a, ok && !d.form.open && a.Name == cur.Name)
			}
		})
		if ok && !d.form.open {
			d.agentDetail(c, cur)
		} else {
			d.agentFormView(c, rt)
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

func (d *desktop) agentItem(c *ui.Context, pal *theme.Palette, rt *ui.Router, a protocol.Agent, selected bool) {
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
		d.form.open = false
		rt.Replace(route.Agent(a.Name))
	}
}

func (d *desktop) agentDetail(c *ui.Context, a protocol.Agent) {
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
				name, yes := a.Name, true
				d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
					_, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{Super: &yes})
					return d.rem.ReloadSetup, err
				}, nil)
			}
			if widget.Button(c, "remove", locales.AgentRemove(), widget.RemoveButton, false) {
				name := a.Name
				d.confirm.Ask(widget.Question{
					Title: locales.AgentRemoveQuestion(name), Detail: locales.AgentRemoveDetail(name),
					Action: locales.AgentRemove(), Destroy: true,
					Run: func() {
						d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
							return d.rem.ReloadSetup, c.DeleteAgent(ctx, name)
						}, nil)
					},
				})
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
		if a.Role == "super" {
			widget.Row(c, "role", locales.FieldRole(), locales.AgentRoleHelp(), func() { widget.Chip(c, locales.NavChat(), widget.MarkAccent) })
		}
		d.instructionsView(c, a)
	})
}

func (d *desktop) instructionsView(c *ui.Context, a protocol.Agent) {
	ed := &d.instr
	if ed.agent != a.ID || (ed.text == ed.base && ed.base != a.Instructions && !ed.busy) {
		*ed = instrDraft{agent: a.ID, base: a.Instructions, text: a.Instructions}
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
				d.saveInstructions(a)
			}
		})
	})
}

func (d *desktop) saveInstructions(a protocol.Agent) {
	ed := &d.instr
	name, id, text := a.Name, a.ID, strings.TrimSpace(ed.text)
	ed.busy = true
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateAgent(ctx, name, protocol.UpdateAgentRequest{Instructions: &text})
		return func() {
			d.rem.UpsertAgent(updated)
			if d.instr.agent == id {
				d.instr = instrDraft{agent: id, base: text, text: text}
			}
			d.rem.ReloadSetup()
		}, err
	}, func(error) { d.instr.busy = false })
}

func (d *desktop) agentFormView(c *ui.Context, rt *ui.Router) {
	f := &d.form
	machines := d.machineNames()
	if f.Machine == "" && len(machines) > 0 {
		f.Machine = machines[0]
	}
	runtimes := d.runtimesOf(f.Machine)
	if !slices.Contains(runtimes, f.Runtime) && len(runtimes) > 0 {
		f.Runtime = runtimes[0]
	}
	ready := !f.busy && strings.TrimSpace(f.Name) != "" && f.Machine != "" && f.Runtime != ""
	closable := len(d.rem.Agents()) > 0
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
				d.form = agentForm{Machine: f.Machine}
			}
			if widget.Button(c, "add-agent", locales.AgentAdd(), widget.PrimaryButton, !ready) {
				d.addAgent(rt)
			}
		},
	}, func() {
		widget.Row(c, "name", locales.FieldName(), locales.FieldNameHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "name", &f.Name, "coder") })
		})
		widget.Row(c, "machine", locales.FieldMachine(), locales.FieldMachineHelp(), func() {
			if len(machines) == 0 {
				widget.ValueText(c, locales.NoMachinesYet(), false)
				return
			}
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "machine", &f.Machine, machines) })
		})
		widget.Row(c, "runtime", locales.FieldRuntime(), locales.FieldRuntimeHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "runtime", &f.Runtime, runtimes) })
		})
		widget.Row(c, "model", locales.FieldModel(), locales.FieldModelHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "model", &f.Model, "haiku") })
		})
		widget.StackRow(c, "desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
			widget.TextArea(c, "desc", &f.Desc, locales.FieldDescPlaceholder(), 72)
		})
		widget.StackRow(c, "instructions", locales.FieldInstructions(), locales.FieldInstructionsHelp(), func() {
			widget.TextArea(c, "instructions", &f.Instructions, locales.FieldInstructionsPlaceholder(), 120)
		})
		widget.Row(c, "super", locales.AgentMakeSolax(), locales.FieldSuperHelp(), func() {
			ui.Switch(c, &f.Super).Label(locales.AgentMakeSolax())
		})
	})
}

func (d *desktop) addAgent(rt *ui.Router) {
	f := &d.form
	req := protocol.CreateAgentRequest{
		Machine: f.Machine, Name: strings.TrimSpace(f.Name), Runtime: ir.Kind(f.Runtime),
		Model: strings.TrimSpace(f.Model), Description: strings.TrimSpace(f.Desc), Super: f.Super,
		Instructions: strings.TrimSpace(f.Instructions),
	}
	f.busy = true
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		a, err := c.CreateAgent(ctx, req)
		return func() {
			d.form = agentForm{Machine: req.Machine}
			d.rem.UpsertAgent(a)
			if rt.Path() == route.Agents() {
				rt.Replace(route.Agent(a.Name))
			}
			d.rem.ReloadSetup()
		}, err
	}, func(error) { d.form.busy = false })
}

func (d *desktop) machineNames() []string {
	var out []string
	for _, m := range d.rem.Machines() {
		if m.State == protocol.MachineApproved {
			out = append(out, m.Name)
		}
	}
	return out
}

func (d *desktop) runtimesOf(machine string) []string {
	for _, m := range d.rem.Machines() {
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
