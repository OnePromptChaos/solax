package main

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *desktop) openTask(id string) {
	d.page, d.taskSel, d.followDraft, d.status = pageTasks, id, "", ""
	if d.inb.MarkRead(id) {
		d.updateBadge()
	}
	d.openGroupOf(id)
	d.savePrefs()
}

func (d *desktop) tasksPage(c *ui.Context) {
	if j, ok := d.rem.Task(d.taskSel); ok {
		d.taskDetail(c, j)
		return
	}
	pal := paletteFor(c)
	tasks := d.rem.Tasks()
	live := d.countTasks(func(j protocol.Task) bool { return j.State.Active() })
	spec := pageSpec{icon: tasksIcon, title: locales.NavTasks()}
	if len(tasks) > 0 {
		spec.sub = locales.TasksCount(len(tasks), live)
	}
	if len(tasks) == 0 {
		d.header(c, spec)
		emptyState(c, pal, emptySpec{
			icon: tasksIcon, title: locales.TasksEmptyTitle(),
			detail:  locales.TasksEmptyDetail(),
			command: `solax task send coder "add a README"`,
			action:  locales.ChatPlaceholder(), run: func() { d.goTo(pageChat) },
		})
		return
	}
	d.showPage(c, spec, func() {
		section(c, "tasks", sectionSpec{title: locales.AllTasks(), count: countText(len(tasks)), rows: listRows}, func() {
			for _, j := range tasks {
				d.taskListRow(c, pal, j)
			}
		})
	})
}

func (d *desktop) taskListRow(c *ui.Context, pal *palette, j protocol.Task) {
	row := listItem(c, j.ID, false, j.Title, func() {
		unread := d.inb.Unread(j.ID)
		statusIcon(c, pal, string(j.State), unread, 15)
		t := ui.Text(c, j.Title).FontSize(13.5).TextColor(pal.text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if unread {
			t.FontWeight(650)
		}
		chip(c, j.Agent, markQuiet)
		ui.Text(c, ago(j.CreatedAt)).FontSize(12).TextColor(pal.textFaint).FontFeatures("tnum").SingleLine().TextAlign(ui.End).Width(80).Shrink(0)
	})
	if row.Clicked() {
		d.openTask(j.ID)
	}
}

func (d *desktop) taskDetail(c *ui.Context, j protocol.Task) {
	pal := paletteFor(c)
	d.header(c, pageSpec{title: j.Title, sub: j.Agent + " · " + stateWord(string(j.State)), actions: func() {
		if j.State.Active() && button(c, "cancel", locales.TaskCancel(), plainButton, false) {
			id := j.ID
			d.ask(locales.TaskCancelQuestion(), locales.TaskCancelDetail(j.Agent, j.Title), locales.TaskCancel(), true, func() {
				d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
					nj, err := c.CancelTask(ctx, id)
					return func() { d.rem.UpsertTask(nj) }, err
				}, nil)
			}).keep = locales.TaskKeep()
		}
	}})
	ses := d.rem.Session(j.SessionID)
	blocks := withWorking(taskBlocks(j, ses.Events, ses.Live), j.State.Active())
	d.transcriptView(c, pal, &d.taskList, blocks, nil)
	closed := j.State == protocol.TaskCancelled
	steer := j.State == protocol.TaskRunning
	placeholder := locales.TaskFollowUp(j.Agent)
	switch {
	case closed:
		placeholder = locales.TaskWasCancelled()
	case steer:
		placeholder = locales.TaskSteer(j.Agent)
	}
	cm := composer{
		key: "follow-up", placeholder: placeholder, draft: &d.followDraft, disabled: closed,
		info: func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				d.taskPlace(c, pal, j)
			})
		},
		send: func(text string) {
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
		cm.stop = func() { d.interruptTask(id) }
	}
	cm.view(c, pal)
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

func ago(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return locales.AgoNow()
	case d < time.Hour:
		return locales.AgoMinutes(int(d.Minutes()))
	case d < 24*time.Hour:
		return locales.AgoHours(int(d.Hours()))
	}
	return at.Local().Format(locales.AgoLayout())
}

func since(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return locales.SinceNow()
	case d < time.Hour:
		return locales.SinceMinutes(int(d.Minutes()))
	case d < 24*time.Hour:
		return locales.SinceHours(int(d.Hours()))
	case d < 7*24*time.Hour:
		return locales.SinceDays(int(d.Hours() / 24))
	}
	return at.Local().Format(locales.SinceLayout())
}

func (d *desktop) taskPlace(c *ui.Context, pal *palette, j protocol.Task) {
	part := func(icon *ui.SVG, text string) {
		ui.Icon(c, icon).Size(13, 13).TextColor(pal.textMuted).Shrink(0)
		ui.Text(c, text).FontSize(12.5).TextColor(pal.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
	}
	part(agentIcon, j.Agent)
	if j.Project != "" {
		part(folderIcon, j.Project)
	}
	if a, ok := agentOf(j, d.rem.Agents()); ok && a.Machine != "" {
		part(machineIcon, a.Machine)
	}
}
