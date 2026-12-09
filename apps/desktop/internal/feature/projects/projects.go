package projects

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
	rem     *remote.State
	confirm *widget.Confirm
	form    form
}

type form struct {
	name, machine, path, desc *ui.Signal[string]
	editing                   *ui.Signal[string]
	managed                   *ui.Signal[bool]
	open                      *ui.Signal[bool]
	busy                      *ui.Signal[bool]
}

func newForm() form {
	return form{
		name:    ui.NewSignal(""),
		machine: ui.NewSignal(""),
		path:    ui.NewSignal(""),
		desc:    ui.NewSignal(""),
		editing: ui.NewSignal(""),
		managed: ui.NewSignal(false),
		open:    ui.NewSignal(false),
		busy:    ui.NewSignal(false),
	}
}

func (f *form) clear() {
	f.name.Set("")
	f.machine.Set("")
	f.path.Set("")
	f.desc.Set("")
	f.editing.Set("")
	f.managed.Set(false)
	f.open.Set(false)
	f.busy.Set(false)
}

func (f *form) openNew() {
	f.clear()
	f.open.Set(true)
}

func (f *form) openEdit(pr protocol.Project) {
	f.name.Set(pr.Name)
	f.machine.Set(pr.Machine)
	f.path.Set(pr.Path)
	f.desc.Set(pr.Description)
	f.editing.Set(pr.ID)
	f.managed.Set(pr.Kind == "managed")
	f.busy.Set(false)
	f.open.Set(true)
}

func New(rem *remote.State, confirm *widget.Confirm) *Page {
	return &Page{rem: rem, confirm: confirm, form: newForm()}
}

func (p *Page) Reset() { p.form.clear() }

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavProjects())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	queryID := func() string {
		if rt != nil && rt.Path() == route.Projects() {
			return rt.Query("id")
		}
		return r.Query("id")
	}

	type syncKey struct {
		rev uint64
		id  string
	}
	ui.Watch(func() syncKey { return syncKey{rev: rev.Get(), id: queryID()} }, func(sk, _ syncKey) {
		_, _, exact := pick(p.rem.Projects(), func(pr protocol.Project) bool { return pr.ID == sk.id })
		if sk.id != "" && !exact && p.rem.Loaded() && rt != nil {
			rt.Replace(route.Projects())
		}
	})

	type formWatch struct {
		rev     uint64
		open    bool
		editing string
		machine string
	}
	ui.Watch(func() formWatch {
		return formWatch{
			rev:     rev.Get(),
			open:    p.form.open.Get(),
			editing: p.form.editing.Get(),
			machine: p.form.machine.Get(),
		}
	}, func(fw, _ formWatch) {
		if fw.editing == "" && fw.machine == "" {
			if ms := approved(p.rem.Machines()); len(ms) > 0 {
				p.form.machine.Set(ms[0])
			}
		}
	})

	widget.ShowPage(widget.PageSpec{Icon: icon.Folder, Title: locales.NavProjects(), Sub: locales.ProjectsSubtitle()}, func() {
		widget.Section("projects", widget.SectionSpec{
			Title:     locales.NavProjects(),
			CountFunc: func() string { _ = rev.Get(); return text.Count(len(p.rem.Projects())) },
			Desc:      locales.ProjectsHelp(),
			Actions: func() {
				widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
				widget.IconButton(icon.Plus, locales.NewProject(), p.form.openNew)
			},
		}, func() {
			ui.Dynamic(func() {
				_ = rev.Get()
				projects := p.rem.Projects()
				if len(projects) == 0 {
					widget.Note(locales.ProjectsEmpty())
					return
				}
				cur, ok, _ := pick(projects, func(pr protocol.Project) bool { return pr.ID == queryID() })
				for _, pr := range projects {
					item := pr
					p.item(rt, item, func() bool { return ok && !p.form.open.Get() && item.ID == cur.ID })
				}
			})
		})

		ui.Dynamic(func() {
			_ = rev.Get()
			projects := p.rem.Projects()
			cur, ok, _ := pick(projects, func(pr protocol.Project) bool { return pr.ID == queryID() })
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

func (p *Page) item(rt *ui.Router, pr protocol.Project, selected func() bool) {
	m, _ := widget.OnOff(pr.Online)
	widget.ListItem(pr.ID, selected, pr.Name, func() {
		p.form.open.Set(false)
		if rt != nil {
			rt.Replace(route.Project(pr.ID))
		}
	}, func() {
		widget.Dot(m)
		ui.Text(pr.Name).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
		ui.Text(pr.Description).Style(s.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		widget.Chip(pr.Machine, widget.MarkQuiet)
	})
}

func (p *Page) detail(pr protocol.Project) {
	m, word := widget.OnOff(pr.Online)
	desc := pr.Description
	if desc == "" {
		desc = locales.ProjectNoDesc()
	}
	widget.Section("detail-"+pr.ID, widget.SectionSpec{
		Title: pr.Name, Count: pr.Machine, Desc: desc,
		Lead: func() { widget.Avatar(icon.Folder, m) },
		Actions: func() {
			widget.Button(locales.ProjectEdit(), widget.PlainButton, false, func() { p.form.openEdit(pr) })
			widget.Button(locales.ProjectRemove(), widget.RemoveButton, false, func() { p.askRemove(pr.ID, pr.Name) })
		},
	}, func() {
		widget.Row("status", locales.FieldStatus(), locales.ProjectStatusHelp(), func() {
			widget.Dot(m)
			widget.ValueText(word, false)
		})
		widget.Row("machine", locales.FieldMachine(), "", func() { widget.ValueText(pr.Machine, false) })
		help := ""
		if pr.Kind == "managed" {
			help = locales.ProjectManagedHelp()
		}
		widget.Row("path", locales.FieldPath(), help, func() { widget.ValueText(pr.Path, true) })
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

func (p *Page) formView(rt *ui.Router, rev *ui.Signal[uint64]) {
	f := &p.form
	editing := f.editing.Get() != ""
	closable := editing || len(p.rem.Projects()) > 0
	ready := func() bool {
		return !f.busy.Get() && strings.TrimSpace(f.name.Get()) != "" && f.machine.Get() != "" && strings.TrimSpace(f.path.Get()) != ""
	}
	svg, title, help, submit := icon.Plus, locales.NewProject(), locales.NewProjectHelp(), locales.ProjectAdd()
	if editing {
		svg, title, help, submit = icon.Pencil, locales.EditProject(), "", locales.Save()
	}
	widget.Section("project-form", widget.SectionSpec{
		Title: title, Desc: help,
		Lead: func() { widget.Avatar(svg, widget.MarkAccent) },
		Actions: func() {
			if closable {
				widget.IconButton(icon.Close, locales.Close(), f.clear)
			}
		},
		Footer: func() {
			if closable {
				widget.Button(locales.Cancel(), widget.PlainButton, false, f.clear)
			}
			widget.Button(submit, widget.PrimaryButton, func() bool { return !ready() }, func() { p.save(rt) })
		},
	}, func() {
		widget.Row("name", locales.FieldName(), locales.FieldProjectNameHelp(), func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.name, "my-app") })
		})
		widget.Row("machine", locales.FieldMachine(), locales.FieldProjectMachineHelp(), func() {
			if editing {
				widget.ValueText(f.machine, false)
				return
			}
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
		if f.managed.Get() {
			widget.Row("path", locales.FieldPath(), locales.ProjectManagedHelp(), func() { widget.ValueText(f.path, true) })
		} else {
			widget.Row("path", locales.FieldPath(), locales.FieldPathHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.path, "~/src/my-app") })
			})
		}
		widget.StackRow("desc", locales.FieldDesc(), locales.FieldProjectDescHelp(), func() {
			widget.TextArea(f.desc, "", 72)
		})
	})
}

func (p *Page) save(rt *ui.Router) {
	f := &p.form
	name, path, desc := strings.TrimSpace(f.name.Peek()), strings.TrimSpace(f.path.Peek()), strings.TrimSpace(f.desc.Peek())
	editing, machine := f.editing.Peek(), f.machine.Peek()
	var old protocol.Project
	for _, pr := range p.rem.Projects() {
		if pr.ID == editing {
			old = pr
		}
	}
	f.busy.Set(true)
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
			f.clear()
			p.rem.UpsertProject(pr)
			if rt != nil && ui.Untrack(rt.Path) == route.Projects() {
				rt.Replace(route.Project(pr.ID))
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { f.busy.Set(false) })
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
