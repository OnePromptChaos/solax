package projects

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
	rem     *remote.State
	confirm *widget.Confirm
	form    form
}

type form struct {
	name, machine, path, desc string
	editing                   string
	managed                   bool
	open                      bool
	busy                      bool
}

func New(rem *remote.State, confirm *widget.Confirm) *Page {
	return &Page{rem: rem, confirm: confirm}
}

func (p *Page) Reset() { p.form = form{} }

func (p *Page) View(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavProjects())
	pal := theme.For(c)
	rt := c.Router()
	projects := p.rem.Projects()
	id := r.Query("id")
	cur, ok, exact := pick(projects, func(pr protocol.Project) bool { return pr.ID == id })
	if id != "" && !exact && p.rem.Loaded() {
		rt.Replace(route.Projects())
	}
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Folder, Title: locales.NavProjects(), Sub: locales.ProjectsSubtitle()}, func() {
		widget.Section(c, "projects", widget.SectionSpec{
			Title: locales.NavProjects(), Count: text.Count(len(projects)),
			Desc: locales.ProjectsHelp(),
			Actions: func() {
				widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
				widget.IconButton(c, "new", icon.Plus, locales.NewProject(), func() { p.form = form{open: true} })
			},
		}, func() {
			if len(projects) == 0 {
				widget.Note(c, locales.ProjectsEmpty())
			}
			for _, pr := range projects {
				p.item(c, pal, rt, pr, ok && !p.form.open && pr.ID == cur.ID)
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

func (p *Page) item(c *ui.Context, pal *theme.Palette, rt *ui.Router, pr protocol.Project, selected bool) {
	m, _ := widget.OnOff(pr.Online)
	it := widget.ListItem(c, pr.ID, selected, pr.Name, func() {
		widget.Dot(c, m)
		ui.Text(c, pr.Name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Shrink(0)
		ui.Text(c, pr.Description).FontSize(13).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		widget.Chip(c, pr.Machine, widget.MarkQuiet)
	})
	if it.Clicked() {
		p.form.open = false
		rt.Replace(route.Project(pr.ID))
	}
}

func (p *Page) detail(c *ui.Context, pr protocol.Project) {
	m, word := widget.OnOff(pr.Online)
	desc := pr.Description
	if desc == "" {
		desc = locales.ProjectNoDesc()
	}
	widget.Section(c, "detail-"+pr.ID, widget.SectionSpec{
		Title: pr.Name, Count: pr.Machine, Desc: desc,
		Lead: func() { widget.Avatar(c, icon.Folder, m) },
		Actions: func() {
			if widget.Button(c, "edit", locales.ProjectEdit(), widget.PlainButton, false) {
				p.form = form{name: pr.Name, machine: pr.Machine, path: pr.Path, desc: pr.Description,
					editing: pr.ID, managed: pr.Kind == "managed", open: true}
			}
			if widget.Button(c, "remove", locales.ProjectRemove(), widget.RemoveButton, false) {
				p.askRemove(pr.ID, pr.Name)
			}
		},
	}, func() {
		widget.Row(c, "status", locales.FieldStatus(), locales.ProjectStatusHelp(), func() {
			widget.Dot(c, m)
			widget.ValueText(c, word, false)
		})
		widget.Row(c, "machine", locales.FieldMachine(), "", func() { widget.ValueText(c, pr.Machine, false) })
		help := ""
		if pr.Kind == "managed" {
			help = locales.ProjectManagedHelp()
		}
		widget.Row(c, "path", locales.FieldPath(), help, func() { widget.ValueText(c, pr.Path, true) })
	})
}

func (p *Page) askRemove(id, name string) {
	p.confirm.Ask(widget.Question{
		Title: locales.ProjectRemoveQuestion(name), Detail: locales.ProjectRemoveDetail(name),
		Action: locales.ProjectRemove(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				return p.rem.ReloadSetup, c.DeleteProject(ctx, id)
			}, nil)
		},
	})
}

func (p *Page) formView(c *ui.Context, rt *ui.Router) {
	f := &p.form
	editing := f.editing != ""
	machines := approved(p.rem.Machines())
	if !editing && f.machine == "" && len(machines) > 0 {
		f.machine = machines[0]
	}
	ready := !f.busy && strings.TrimSpace(f.name) != "" && f.machine != "" && strings.TrimSpace(f.path) != ""
	closable := editing || len(p.rem.Projects()) > 0
	svg, title, help, submit := icon.Plus, locales.NewProject(), locales.NewProjectHelp(), locales.ProjectAdd()
	if editing {
		svg, title, help, submit = icon.Pencil, locales.EditProject(), "", locales.Save()
	}
	widget.Section(c, "project-form", widget.SectionSpec{
		Title: title, Desc: help,
		Lead: func() { widget.Avatar(c, svg, widget.MarkAccent) },
		Actions: func() {
			if closable {
				widget.IconButton(c, "close", icon.Close, locales.Close(), func() { p.form = form{} })
			}
		},
		Footer: func() {
			if closable && widget.Button(c, "cancel", locales.Cancel(), widget.PlainButton, false) {
				p.form = form{}
			}
			if widget.Button(c, "save-project", submit, widget.PrimaryButton, !ready) {
				p.save(rt)
			}
		},
	}, func() {
		widget.Row(c, "name", locales.FieldName(), locales.FieldProjectNameHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "name", &f.name, "my-app") })
		})
		widget.Row(c, "machine", locales.FieldMachine(), locales.FieldProjectMachineHelp(), func() {
			switch {
			case editing:
				widget.ValueText(c, f.machine, false)
			case len(machines) == 0:
				widget.ValueText(c, locales.NoMachinesYet(), false)
			default:
				ui.Row(c).Width(widget.FieldW).Children(func() { widget.Select(c, "machine", &f.machine, machines) })
			}
		})
		if f.managed {
			widget.Row(c, "path", locales.FieldPath(), locales.ProjectManagedHelp(), func() { widget.ValueText(c, f.path, true) })
		} else {
			widget.Row(c, "path", locales.FieldPath(), locales.FieldPathHelp(), func() {
				ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "path", &f.path, "~/src/my-app") })
			})
		}
		widget.StackRow(c, "desc", locales.FieldDesc(), locales.FieldProjectDescHelp(), func() {
			widget.TextArea(c, "desc", &f.desc, "", 72)
		})
	})
}

func (p *Page) save(rt *ui.Router) {
	f := &p.form
	name, path, desc := strings.TrimSpace(f.name), strings.TrimSpace(f.path), strings.TrimSpace(f.desc)
	editing, machine := f.editing, f.machine
	var old protocol.Project
	for _, pr := range p.rem.Projects() {
		if pr.ID == editing {
			old = pr
		}
	}
	f.busy = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		var (
			pr  protocol.Project
			err error
		)
		if editing == "" {
			pr, err = c.CreateProject(ctx, protocol.CreateProjectRequest{Name: name, Description: desc, Machine: machine, Path: path})
		} else {
			pr, err = c.UpdateProject(ctx, editing, patch(old, name, path, desc))
		}
		return func() {
			p.form = form{}
			p.rem.UpsertProject(pr)
			if rt.Path() == route.Projects() {
				rt.Replace(route.Project(pr.ID))
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { p.form.busy = false })
}

func patch(old protocol.Project, name, path, desc string) protocol.UpdateProjectRequest {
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

func approved(machines []protocol.Machine) []string {
	var out []string
	for _, m := range machines {
		if m.State == protocol.MachineApproved {
			out = append(out, m.Name)
		}
	}
	return out
}
