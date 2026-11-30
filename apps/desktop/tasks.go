package main

import (
	"context"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *desktop) tasksPage(c *ui.Context, r *ui.Route) {
	id := r.Param("id")
	if id == "" {
		r.Title(locales.NavTasks())
		d.taskOverview(c)
		return
	}
	j, ok := d.rem.Task(id)
	if !ok {
		r.Title(id)
		d.absentView(c, absent{icon: icon.Tasks, id: id, gone: d.rem.TaskNotFound(id),
			title: locales.TaskNotFound(), back: locales.AllTasks(), list: route.Tasks()})
		return
	}
	r.Title(j.Title)
	d.taskDetail(c, j)
}

type absent struct {
	icon              *ui.SVG
	id                string
	gone              bool
	title, back, list string
}

func (d *desktop) absentView(c *ui.Context, a absent) {
	rt := c.Router()
	spec := widget.PageSpec{Icon: a.icon, Title: a.id}
	conn := d.rem.Conn()
	switch {
	case !d.rem.Loaded() && conn.State == remote.Disconnected:
		widget.Header(c, spec)
		detail := locales.OfflineDetail()
		if conn.Err != nil {
			detail = shell.ErrorText(conn.Err)
		}
		widget.EmptyState(c, widget.EmptySpec{Icon: a.icon, Title: locales.OfflineTitle(), Detail: detail,
			Action: locales.OpenSettings(), Run: func() { rt.Push(route.Settings()) }})
	case d.rem.Loaded() && a.gone:
		widget.Header(c, spec)
		widget.EmptyState(c, widget.EmptySpec{Icon: a.icon, Title: a.title, Detail: locales.NotFoundDetail(a.id),
			Action: a.back, Run: func() { rt.Replace(a.list) }})
	default:
		spec.Sub = locales.Loading()
		widget.Header(c, spec)
	}
}

func (d *desktop) taskOverview(c *ui.Context) {
	pal := theme.For(c)
	rt := c.Router()
	tasks := d.rem.Tasks()
	live := d.countTasks(func(j protocol.Task) bool { return j.State.Active() })
	spec := widget.PageSpec{Icon: icon.Tasks, Title: locales.NavTasks()}
	if len(tasks) > 0 {
		spec.Sub = locales.TasksCount(len(tasks), live)
	}
	if len(tasks) == 0 {
		widget.Header(c, spec)
		widget.EmptyState(c, widget.EmptySpec{
			Icon: icon.Tasks, Title: locales.TasksEmptyTitle(),
			Detail:  locales.TasksEmptyDetail(),
			Command: `solax task send coder "add a README"`,
			Action:  locales.ChatPlaceholder(), Run: func() { rt.Push(route.Chat()) },
		})
		return
	}
	widget.ShowPage(c, spec, func() {
		widget.Section(c, "tasks", widget.SectionSpec{Title: locales.AllTasks(), Count: text.Count(len(tasks))}, func() {
			for _, j := range tasks {
				d.taskListRow(c, pal, rt, j)
			}
		})
	})
}

func (d *desktop) taskListRow(c *ui.Context, pal *theme.Palette, rt *ui.Router, j protocol.Task) {
	row := widget.ListItem(c, j.ID, false, j.Title, func() {
		unread := d.inb.Unread(j.ID)
		widget.StatusIcon(c, string(j.State), unread, 15)
		t := ui.Text(c, j.Title).FontSize(13.5).TextColor(pal.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if unread {
			t.FontWeight(650)
		}
		widget.Chip(c, j.Agent, widget.MarkQuiet)
		ui.Text(c, text.Ago(j.CreatedAt)).FontSize(12).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().TextAlign(ui.End).Width(80).Shrink(0)
	})
	if row.Clicked() {
		rt.Push(route.Task(j.ID))
	}
}

func (d *desktop) taskDetail(c *ui.Context, j protocol.Task) {
	pal := theme.For(c)
	if d.followTask != j.ID {
		d.followTask, d.followDraft = j.ID, ""
	}
	widget.Header(c, widget.PageSpec{Title: j.Title, Sub: j.Agent + " · " + text.StateWord(string(j.State)), Actions: func() {
		if j.State.Active() && widget.Button(c, "cancel", locales.TaskCancel(), widget.PlainButton, false) {
			id := j.ID
			d.confirm.Ask(widget.Question{
				Title: locales.TaskCancelQuestion(), Detail: locales.TaskCancelDetail(j.Agent, j.Title),
				Action: locales.TaskCancel(), Keep: locales.TaskKeep(), Destroy: true,
				Run: func() {
					d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
						nj, err := c.CancelTask(ctx, id)
						return func() { d.rem.UpsertTask(nj) }, err
					}, nil)
				},
			})
		}
	}})
	ses := d.rem.Session(j.SessionID)
	blocks := transcript.WithWorking(transcript.TaskBlocks(j, ses.Events, liveItems(ses.Live)), j.State.Active())
	d.viewer.View(c, &d.taskList, blocks, nil)
	closed := j.State == protocol.TaskCancelled
	steer := j.State == protocol.TaskRunning
	placeholder := locales.TaskFollowUp(j.Agent)
	switch {
	case closed:
		placeholder = locales.TaskWasCancelled()
	case steer:
		placeholder = locales.TaskSteer(j.Agent)
	}
	cm := widget.Composer{
		Key: "follow-up", Placeholder: placeholder, Draft: &d.followDraft, Disabled: closed,
		Info: func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				d.taskPlace(c, pal, j)
			})
		},
		Send: func(text string) {
			id := j.ID
			d.followDraft = ""
			d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				send := c.FollowUp
				if steer {
					send = c.Steer
				}
				nj, err := send(ctx, id, text)
				return func() { d.rem.UpsertTask(nj) }, err
			}, nil)
		},
	}
	if steer {
		id := j.ID
		cm.Stop = func() { d.interruptTask(id) }
	}
	cm.View(c)
}

func (d *desktop) interruptTask(id string) {
	if d.taskStopping {
		return
	}
	d.taskStopping = true
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		nj, err := c.InterruptTask(ctx, id)
		return func() { d.rem.UpsertTask(nj) }, err
	}, func(error) { d.taskStopping = false })
}

func (d *desktop) taskPlace(c *ui.Context, pal *theme.Palette, j protocol.Task) {
	part := func(icon *ui.SVG, text string) {
		ui.Icon(c, icon).Size(13, 13).TextColor(pal.TextMuted).Shrink(0)
		ui.Text(c, text).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
	}
	part(icon.Agent, j.Agent)
	if j.Project != "" {
		part(icon.Folder, j.Project)
	}
	if a, ok := agentOf(j, d.rem.Agents()); ok && a.Machine != "" {
		part(icon.Machine, a.Machine)
	}
}
