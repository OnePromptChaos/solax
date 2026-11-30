package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type projectForm struct {
	Name, Machine, Path, Desc string
	editing                   string
	managed                   bool
	open                      bool
	busy                      bool
}

func (d *desktop) projectsPage(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavProjects())
	pal := theme.For(c)
	rt := c.Router()
	projects := d.rem.Projects()
	id := r.Query("id")
	cur, ok, exact := pick(projects, func(p protocol.Project) bool { return p.ID == id })
	if id != "" && !exact && d.rem.Loaded() {
		rt.Replace(route.Projects())
	}
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Folder, Title: locales.NavProjects(), Sub: locales.ProjectsSubtitle()}, func() {
		widget.Section(c, "projects", widget.SectionSpec{
			Title: locales.NavProjects(), Count: text.Count(len(projects)),
			Desc: locales.ProjectsHelp(),
			Actions: func() {
				widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), d.rem.ReloadSetup)
				widget.IconButton(c, "new", icon.Plus, locales.NewProject(), func() { d.pform = projectForm{open: true} })
			},
		}, func() {
			if len(projects) == 0 {
				widget.Note(c, locales.ProjectsEmpty())
			}
			for _, p := range projects {
				d.projectItem(c, pal, rt, p, ok && !d.pform.open && p.ID == cur.ID)
			}
		})
		if ok && !d.pform.open {
			d.projectDetail(c, cur)
		} else {
			d.projectFormView(c, rt)
		}
	})
}

func (d *desktop) projectItem(c *ui.Context, pal *theme.Palette, rt *ui.Router, p protocol.Project, selected bool) {
	m, _ := widget.OnOff(p.Online)
	it := widget.ListItem(c, p.ID, selected, p.Name, func() {
		widget.Dot(c, m)
		ui.Text(c, p.Name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Shrink(0)
		ui.Text(c, p.Description).FontSize(13).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		widget.Chip(c, p.Machine, widget.MarkQuiet)
	})
	if it.Clicked() {
		d.pform.open = false
		rt.Replace(route.Project(p.ID))
	}
}

func (d *desktop) projectDetail(c *ui.Context, p protocol.Project) {
	m, word := widget.OnOff(p.Online)
	desc := p.Description
	if desc == "" {
		desc = locales.ProjectNoDesc()
	}
	widget.Section(c, "detail-"+p.ID, widget.SectionSpec{
		Title: p.Name, Count: p.Machine, Desc: desc,
		Lead: func() { widget.Avatar(c, icon.Folder, m) },
		Actions: func() {
			if widget.Button(c, "edit", locales.ProjectEdit(), widget.PlainButton, false) {
				d.pform = projectForm{Name: p.Name, Machine: p.Machine, Path: p.Path, Desc: p.Description,
					editing: p.ID, managed: p.Kind == "managed", open: true}
			}
			if widget.Button(c, "remove", locales.ProjectRemove(), widget.RemoveButton, false) {
				id, name := p.ID, p.Name
				d.confirm.Ask(widget.Question{
					Title: locales.ProjectRemoveQuestion(name), Detail: locales.ProjectRemoveDetail(name),
					Action: locales.ProjectRemove(), Destroy: true,
					Run: func() {
						d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
							return d.rem.ReloadSetup, c.DeleteProject(ctx, id)
						}, nil)
					},
				})
			}
		},
	}, func() {
		widget.Row(c, "status", locales.FieldStatus(), locales.ProjectStatusHelp(), func() {
			widget.Dot(c, m)
			widget.ValueText(c, word, false)
		})
		widget.Row(c, "machine", locales.FieldMachine(), "", func() { widget.ValueText(c, p.Machine, false) })
		help := ""
		if p.Kind == "managed" {
			help = locales.ProjectManagedHelp()
		}
		widget.Row(c, "path", locales.FieldPath(), help, func() { widget.ValueText(c, p.Path, true) })
	})
}

func (d *desktop) projectFormView(c *ui.Context, rt *ui.Router) {
	f := &d.pform
	editing := f.editing != ""
	machines := d.machineNames()
	if !editing && f.Machine == "" && len(machines) > 0 {
		f.Machine = machines[0]
	}
	ready := !f.busy && strings.TrimSpace(f.Name) != "" && f.Machine != "" && strings.TrimSpace(f.Path) != ""
	closable := editing || len(d.rem.Projects()) > 0
	svg, title, help, submit := icon.Plus, locales.NewProject(), locales.NewProjectHelp(), locales.ProjectAdd()
	if editing {
		svg, title, help, submit = icon.Pencil, locales.EditProject(), "", locales.Save()
	}
	widget.Section(c, "project-form", widget.SectionSpec{
		Title: title, Desc: help,
		Lead: func() { widget.Avatar(c, svg, widget.MarkAccent) },
		Actions: func() {
			if closable {
				widget.IconButton(c, "close", icon.Close, locales.Close(), func() { d.pform = projectForm{} })
			}
		},
		Footer: func() {
			if closable && widget.Button(c, "cancel", locales.Cancel(), widget.PlainButton, false) {
				d.pform = projectForm{}
			}
			if widget.Button(c, "save-project", submit, widget.PrimaryButton, !ready) {
				d.saveProject(rt)
			}
		},
	}, func() {
		widget.Row(c, "name", locales.FieldName(), locales.FieldProjectNameHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "name", &f.Name, "my-app") })
		})
		widget.Row(c, "machine", locales.FieldMachine(), locales.FieldProjectMachineHelp(), func() {
			switch {
			case editing:
				widget.ValueText(c, f.Machine, false)
			case len(machines) == 0:
				widget.ValueText(c, locales.NoMachinesYet(), false)
			default:
				ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "machine", &f.Machine, machines) })
			}
		})
		if f.managed {
			widget.Row(c, "path", locales.FieldPath(), locales.ProjectManagedHelp(), func() { widget.ValueText(c, f.Path, true) })
		} else {
			widget.Row(c, "path", locales.FieldPath(), locales.FieldPathHelp(), func() {
				ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "path", &f.Path, "~/src/my-app") })
			})
		}
		widget.StackRow(c, "desc", locales.FieldDesc(), locales.FieldProjectDescHelp(), func() {
			widget.TextArea(c, "desc", &f.Desc, "", 72)
		})
	})
}

func (d *desktop) saveProject(rt *ui.Router) {
	f := &d.pform
	name, path, desc := strings.TrimSpace(f.Name), strings.TrimSpace(f.Path), strings.TrimSpace(f.Desc)
	editing, machine := f.editing, f.Machine
	var old protocol.Project
	for _, p := range d.rem.Projects() {
		if p.ID == editing {
			old = p
		}
	}
	f.busy = true
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		var (
			p   protocol.Project
			err error
		)
		if editing == "" {
			p, err = c.CreateProject(ctx, protocol.CreateProjectRequest{Name: name, Description: desc, Machine: machine, Path: path})
		} else {
			p, err = c.UpdateProject(ctx, editing, projectPatch(old, name, path, desc))
		}
		return func() {
			d.pform = projectForm{}
			d.rem.UpsertProject(p)
			if rt.Path() == route.Projects() {
				rt.Replace(route.Project(p.ID))
			}
			d.rem.ReloadSetup()
		}, err
	}, func(error) { d.pform.busy = false })
}

func projectPatch(old protocol.Project, name, path, desc string) protocol.UpdateProjectRequest {
	var r protocol.UpdateProjectRequest
	if name != old.Name {
		r.Name = &name
	}
	if path != old.Path {
		r.Path = &path
	}
	if desc != old.Description {
		r.Description = &desc
	}
	return r
}
