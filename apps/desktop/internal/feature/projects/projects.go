package projects

import (
	"context"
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

// Page shows the projects: a list at /projects, the page of one project at
// /projects?id=, and the form for a new project at /projects?new=1.
type Page struct {
	rem      *remote.State
	confirm  *widget.Confirm
	open     func(loc string)
	resetSeq *ui.Signal[int]
	form     form
	draft    draft
}

type form struct {
	name, machine, path, desc *ui.Signal[string]
	busy                      *ui.Signal[bool]
}

func newForm() form {
	return form{
		name:    ui.NewSignal(""),
		machine: ui.NewSignal(""),
		path:    ui.NewSignal(""),
		desc:    ui.NewSignal(""),
		busy:    ui.NewSignal(false),
	}
}

func (f *form) clear() {
	f.name.Set("")
	f.machine.Set("")
	f.path.Set("")
	f.desc.Set("")
	f.busy.Set(false)
}

// field is a text of a project as the server has it (base) and as the user
// edits it (value).
type field struct{ base, value *ui.Signal[string] }

func newField() field { return field{base: ui.NewSignal(""), value: ui.NewSignal("")} }

func (f field) set(v string) {
	f.base.Set(v)
	f.value.Set(v)
}

// follow takes a new value from the server unless the user changed the field.
func (f field) follow(v string) {
	if f.value.Peek() == f.base.Peek() && f.base.Peek() != v {
		f.set(v)
	}
}

func (f field) dirty() bool { return f.value.Get() != f.base.Get() }

// draft holds the edits of the project that the page shows.
type draft struct {
	project          string
	name, path, desc field
	busy             *ui.Signal[bool]
}

func newDraft() draft {
	return draft{name: newField(), path: newField(), desc: newField(), busy: ui.NewSignal(false)}
}

func (d *draft) reset() {
	d.project = ""
	d.name.set("")
	d.path.set("")
	d.desc.set("")
	d.busy.Set(false)
}

func (d *draft) sync(pr protocol.Project) {
	if d.project != pr.ID {
		d.project = pr.ID
		d.name.set(pr.Name)
		d.path.set(pr.Path)
		d.desc.set(pr.Description)
		d.busy.Set(false)
		return
	}
	if d.busy.Peek() {
		return
	}
	d.name.follow(pr.Name)
	d.path.follow(pr.Path)
	d.desc.follow(pr.Description)
}

func (d *draft) dirty() bool { return d.name.dirty() || d.path.dirty() || d.desc.dirty() }

func (d *draft) revert() {
	for _, f := range []field{d.name, d.path, d.desc} {
		f.value.Set(f.base.Peek())
	}
}

// New makes the page. open opens a location: a task in the panel, or a page
// in the middle.
func New(rem *remote.State, confirm *widget.Confirm, open func(loc string)) *Page {
	return &Page{rem: rem, confirm: confirm, open: open, resetSeq: ui.NewSignal(0), form: newForm(), draft: newDraft()}
}

func (p *Page) Reset() {
	p.form.clear()
	p.draft.reset()
	p.resetSeq.Update(func(n int) int { return n + 1 })
}

type syncKey struct {
	rev   uint64
	reset int
	id    string
}

type viewKey struct {
	id     string
	create bool
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavProjects())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	query := func(key string) string {
		if rt != nil && rt.Path() == route.Projects {
			return rt.Query(key)
		}
		return r.Query(key)
	}

	ui.Watch(func() syncKey {
		return syncKey{rev: rev.Get(), reset: p.resetSeq.Get(), id: query("id")}
	}, func(sk, _ syncKey) {
		if sk.id == "" {
			return
		}
		pr, ok := find(p.rem.Projects(), sk.id)
		if !ok {
			if p.rem.Loaded() && rt != nil {
				rt.Replace(route.Projects)
			}
			return
		}
		p.draft.sync(pr)
	})

	ui.DynamicOn(func() viewKey {
		return viewKey{id: query("id"), create: query("new") != ""}
	}, func(k viewKey) {
		switch {
		case k.create:
			p.newView(rt, rev)
		case k.id != "":
			p.projectView(rt, rev, k.id)
		default:
			p.listView(rev)
		}
	})
}

func find(projects []protocol.Project, id string) (protocol.Project, bool) {
	i := slices.IndexFunc(projects, func(pr protocol.Project) bool { return pr.ID == id })
	if i < 0 {
		return protocol.Project{}, false
	}
	return projects[i], true
}

func (p *Page) tasksIn(pr protocol.Project) []protocol.Task {
	return slices.DeleteFunc(slices.Clone(p.rem.Tasks()), func(j protocol.Task) bool {
		if j.ProjectID != "" {
			return j.ProjectID != pr.ID
		}
		return j.Project != pr.Name
	})
}

const (
	pathW  = 220
	tasksW = 96
)

func (p *Page) listView(rev *ui.Signal[uint64]) {
	narrow := ui.NewMemo(widget.Narrow)
	widget.ShowPage(widget.PageSpec{
		Icon: icon.Folder, Title: locales.NavProjects(), Sub: locales.ProjectsHelp(),
		Count: func() string { _ = rev.Get(); return text.Count(len(p.rem.Projects())) },
		Actions: func() {
			widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
			widget.Button(locales.NewProject(), widget.PrimaryButton, false, func() { p.open(route.NewProject) })
		},
	}, func() {
		ui.Dynamic(func() {
			_ = rev.Get()
			projects := p.rem.Projects()
			if len(projects) == 0 {
				widget.Card(func() { widget.Note(locales.ProjectsEmpty()) })
				return
			}
			wide := !narrow.Get()
			var cols []widget.Caption
			if wide {
				cols = append(cols, widget.Caption{Text: locales.FieldPath(), W: pathW})
			}
			cols = append(cols, widget.Caption{Text: locales.ColTasks(), W: tasksW, End: true})

			var order []string
			byMachine := map[string][]protocol.Project{}
			for _, pr := range projects {
				if _, ok := byMachine[pr.Machine]; !ok {
					order = append(order, pr.Machine)
				}
				byMachine[pr.Machine] = append(byMachine[pr.Machine], pr)
			}
			for _, machine := range order {
				list := byMachine[machine]
				widget.Group("machine-"+machine, widget.GroupSpec{Icon: icon.Machine, Title: machine, Count: text.Count(len(list)), Cols: cols}, func() {
					for _, pr := range list {
						p.item(pr, wide)
					}
				})
				cols = nil
			}
		})
	})
}

func (p *Page) item(pr protocol.Project, wide bool) {
	tasks := p.tasksIn(pr)
	active, _ := tasklist.Split(tasks)
	running := len(slices.DeleteFunc(active, func(j protocol.Task) bool { return j.State != protocol.TaskRunning }))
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
		widget.Cell(tasksW, true, func() {
			if running > 0 {
				widget.StatusIcon(string(protocol.TaskRunning), false, 11)
				widget.CellText(locales.RunningCount(running), false)
				return
			}
			widget.CellText(locales.TaskCount(len(tasks)), true)
		})
	})
}

func agentTag(j protocol.Task) (string, *ui.SVG) { return j.Agent, icon.Agent }

func (p *Page) projectView(rt *ui.Router, rev *ui.Signal[uint64], id string) {
	project := func() protocol.Project {
		_ = rev.Get()
		pr, _ := find(p.rem.Projects(), id)
		return pr
	}
	managed := ui.NewMemo(func() bool { return project().Kind == "managed" })
	active := func() []protocol.Task {
		list, _ := tasklist.Split(p.tasksIn(project()))
		return list
	}
	running := ui.NewMemo(func() bool { return tasklist.Running(active()) })
	tick := widget.Ticking(running.Get)
	d := &p.draft

	widget.ShowPage(widget.PageSpec{
		Icon: icon.Folder, TitleFunc: func() string { return project().Name },
		Parent: locales.NavProjects(), ToParent: func() { p.open(route.Projects) },
		Lead: func() {
			ui.Dynamic(func() { widget.Emblem(icon.Folder, project().Online, widget.EmblemPage) })
		},
		Facts: func() {
			ui.Dynamic(func() {
				pr := project()
				facts := []func(){
					func() { widget.FactLink(icon.Machine, pr.Machine, func() { p.open(route.Machine(pr.MachineID)) }) },
					func() { widget.Fact(nil, locales.TaskCount(len(p.tasksIn(pr))), false) },
				}
				if pr.Kind == "managed" {
					facts = append(facts, func() { widget.Chip(locales.MadeBySolax(), widget.MarkQuiet) })
				}
				widget.Facts(pr.Online, facts...)
			})
		},
		Float: func() {
			ui.Show(d.dirty, func() {
				widget.SaveBar(d.busy.Get, d.revert, func() { p.saveDraft(project()) })
			})
		},
	}, func() {
		ui.Dynamic(func() {
			list := active()
			if len(list) == 0 {
				return
			}
			widget.Section("now", widget.SectionSpec{Title: locales.SectionNow()}, func() {
				tasklist.Rows(list, agentTag, tick, p.open)
			})
		})

		widget.Section("project", widget.SectionSpec{Title: locales.SectionProject()}, func() {
			widget.Row("name", locales.FieldName(), locales.FieldProjectNameHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(d.name.value, "my-app") })
			})
			ui.Show(managed.Get, func() {
				widget.Row("path", locales.FieldPath(), locales.ProjectManagedHelp(), func() { widget.ValueText(d.path.value, true) })
			}, func() {
				widget.Row("path", locales.FieldPath(), locales.FieldPathHelp(), func() {
					ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
						widget.TextField(d.path.value, "~/src/my-app").Style(s.Font("monospace"), theme.FontSize(12))
					})
				})
			})
			widget.StackRow("desc", locales.FieldDesc(), locales.FieldProjectDescHelp(), func() {
				widget.TextArea(d.desc.value, "", 52)
			})
		})

		ui.Dynamic(func() {
			_, ended := tasklist.Split(p.tasksIn(project()))
			tasklist.Recent(ended, agentTag, p.open)
		})

		ui.Dynamic(func() {
			name := project().Name
			widget.Section("remove", widget.SectionSpec{}, func() {
				widget.Row("remove", locales.RemoveTitle(name), locales.ProjectRemoveDetail(name), func() {
					widget.Button(locales.ProjectRemove(), widget.RemoveButton, false, func() { p.askRemove(rt, id, name) })
				})
			})
		})
	})
}

func (p *Page) saveDraft(old protocol.Project) {
	d := &p.draft
	id := old.ID
	name, path, desc := strings.TrimSpace(d.name.value.Peek()), strings.TrimSpace(d.path.value.Peek()), strings.TrimSpace(d.desc.value.Peek())
	req := patch(old, name, path, desc)
	d.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		pr, err := c.UpdateProject(ctx, id, req)
		return func() {
			p.rem.UpsertProject(pr)
			if p.draft.project == id {
				p.draft.name.set(pr.Name)
				p.draft.path.set(pr.Path)
				p.draft.desc.set(pr.Description)
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { d.busy.Set(false) })
}

func (p *Page) askRemove(rt *ui.Router, id, name string) {
	p.confirm.Ask(widget.Question{
		Title: locales.ProjectRemoveQuestion(name), Detail: locales.ProjectRemoveDetail(name),
		Action: locales.ProjectRemove(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				return func() {
					if rt != nil && ui.Untrack(func() string { return rt.Query("id") }) == id {
						rt.Replace(route.Projects)
					}
					p.rem.ReloadSetup()
				}, c.DeleteProject(ctx, id)
			}, nil)
		},
	})
}

type formKey struct {
	rev     uint64
	machine string
}

func (p *Page) newView(rt *ui.Router, rev *ui.Signal[uint64]) {
	f := &p.form
	ui.Watch(func() formKey { return formKey{rev: rev.Get(), machine: f.machine.Get()} }, func(fk, _ formKey) {
		machines := approved(p.rem.Machines())
		if !slices.Contains(machines, fk.machine) && len(machines) > 0 {
			f.machine.Set(machines[0])
		}
	})
	ready := func() bool {
		return !f.busy.Get() && strings.TrimSpace(f.name.Get()) != "" && f.machine.Get() != "" && strings.TrimSpace(f.path.Get()) != ""
	}
	leave := func() {
		f.clear()
		if rt != nil && rt.CanGoBack() {
			rt.Back()
			return
		}
		p.open(route.Projects)
	}

	widget.ShowPage(widget.PageSpec{
		Icon: icon.Folder, Title: locales.NewProject(), Sub: locales.NewProjectHelp(),
		Parent: locales.NavProjects(), ToParent: func() { p.open(route.Projects) },
	}, func() {
		widget.Section("project", widget.SectionSpec{Footer: func() {
			widget.Button(locales.Cancel(), widget.PlainButton, false, leave)
			widget.Button(locales.ProjectAdd(), widget.PrimaryButton, func() bool { return !ready() }, func() { p.add(rt) })
		}}, func() {
			widget.Row("name", locales.FieldName(), locales.FieldProjectNameHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.name, "my-app") })
			})
			widget.Row("machine", locales.FieldMachine(), locales.FieldProjectMachineHelp(), func() {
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
			widget.Row("path", locales.FieldPath(), locales.FieldPathHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
					widget.TextField(f.path, "~/src/my-app").Style(s.Font("monospace"), theme.FontSize(12))
				})
			})
			widget.StackRow("desc", locales.FieldDesc(), locales.FieldProjectDescHelp(), func() {
				widget.TextArea(f.desc, "", 52)
			})
		})
	})
}

func (p *Page) add(rt *ui.Router) {
	f := &p.form
	req := protocol.CreateProjectRequest{
		Name: strings.TrimSpace(f.name.Peek()), Description: strings.TrimSpace(f.desc.Peek()),
		Machine: f.machine.Peek(), Path: strings.TrimSpace(f.path.Peek()),
	}
	f.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		pr, err := c.CreateProject(ctx, req)
		return func() {
			f.clear()
			p.rem.UpsertProject(pr)
			if rt != nil && ui.Untrack(func() string { return rt.Query("new") }) != "" {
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
