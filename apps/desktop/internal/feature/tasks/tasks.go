package tasks

import (
	"context"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	prefsSection  = "tasks"
	closedSection = "closedGroups"
)

type prefs struct {
	TaskGroups string `json:"taskGroups,omitempty"`
}

type closedPrefs struct {
	ClosedGroups []string `json:"closedGroups,omitempty"`
}

type Page struct {
	rem     *remote.State
	inb     *inbox.State
	store   *local.Store
	confirm *widget.Confirm
	errText func(error) string

	viewer      transcript.Viewer
	list        ui.ListState
	followTask  string
	followDraft string
	stopping    bool

	grouping     string
	closedGroups []string
	lastOpenedID string
}

func New(rem *remote.State, inb *inbox.State, store *local.Store, confirm *widget.Confirm, errText func(error) string) *Page {
	p := &Page{
		rem: rem, inb: inb, store: store, confirm: confirm, errText: errText,
		viewer: transcript.Viewer{Task: rem.Task, Run: rem.Run},
	}
	var pr prefs
	store.Read(prefsSection, &pr)
	p.grouping = pr.TaskGroups
	if !validGrouping(p.grouping) {
		p.grouping = defaultGrouping
	}
	p.Reset()
	return p
}

func (p *Page) Reset() {
	var cp closedPrefs
	p.store.ReadProfile(closedSection, &cp)
	p.closedGroups, p.lastOpenedID = cp.ClosedGroups, ""
	p.followTask, p.followDraft = "", ""
	p.list = ui.ListState{}
	p.viewer.Reset()
}

func (p *Page) setGrouping(id string) {
	p.grouping = id
	p.store.Write(prefsSection, prefs{TaskGroups: id})
}

func active(j protocol.Task) bool { return j.State.Active() }

func (p *Page) count(is func(protocol.Task) bool) int {
	n := 0
	for _, j := range p.rem.Tasks() {
		if is(j) {
			n++
		}
	}
	return n
}

func (p *Page) Status(c *ui.Context) {
	if n := p.count(active); n > 0 {
		ui.Textf(c, "%d", n).FontSize(12).TextColor(theme.For(c).TextFaint).FontFeatures("tnum")
	}
}

func (p *Page) View(c *ui.Context, r *ui.Route) {
	id := r.Param("id")
	if id == "" {
		r.Title(locales.NavTasks())
		p.overview(c)
		return
	}
	j, ok := p.rem.Task(id)
	if !ok {
		r.Title(id)
		conn := p.rem.Conn()
		widget.Missing(c, widget.MissingSpec{
			Icon: icon.Tasks, ID: id,
			Loaded: p.rem.Loaded(), Offline: conn.State == remote.Disconnected, Gone: p.rem.TaskNotFound(id), Error: p.errText(conn.Err),
			Title: locales.TaskNotFound(), Back: locales.AllTasks(), List: route.Tasks(),
		})
		return
	}
	r.Title(j.Title)
	p.detail(c, j)
}

func (p *Page) overview(c *ui.Context) {
	pal := theme.For(c)
	rt := c.Router()
	tasks := p.rem.Tasks()
	spec := widget.PageSpec{Icon: icon.Tasks, Title: locales.NavTasks()}
	if len(tasks) > 0 {
		spec.Sub = locales.TasksCount(len(tasks), p.count(active))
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
				p.listRow(c, pal, rt, j)
			}
		})
	})
}

func (p *Page) listRow(c *ui.Context, pal *theme.Palette, rt *ui.Router, j protocol.Task) {
	row := widget.ListItem(c, j.ID, false, j.Title, func() {
		unread := p.inb.Unread(j.ID)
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

func (p *Page) detail(c *ui.Context, j protocol.Task) {
	pal := theme.For(c)
	if p.followTask != j.ID {
		p.followTask, p.followDraft = j.ID, ""
	}
	widget.Header(c, widget.PageSpec{Title: j.Title, Sub: j.Agent + " · " + text.StateWord(string(j.State)), Actions: func() {
		if j.State.Active() && widget.Button(c, "cancel", locales.TaskCancel(), widget.PlainButton, false) {
			p.askCancel(j)
		}
	}})
	ses := p.rem.Session(j.SessionID)
	blocks := transcript.WithWorking(transcript.TaskBlocks(j, ses.Events, transcript.LiveItems(ses.Live)), j.State.Active())
	p.viewer.View(c, &p.list, blocks, nil)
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
		Key: "follow-up", Placeholder: placeholder, Draft: &p.followDraft,
		Commands: p.rem.TaskCommands(j), Disabled: closed,
		Info: func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				p.place(c, pal, j)
			})
		},
		Send: func(text string) { p.followUp(j.ID, text, steer) },
	}
	if steer {
		id := j.ID
		cm.Stop = func() { p.interrupt(id) }
	}
	cm.View(c)
}

func (p *Page) askCancel(j protocol.Task) {
	id := j.ID
	p.confirm.Ask(widget.Question{
		Title: locales.TaskCancelQuestion(), Detail: locales.TaskCancelDetail(j.Agent, j.Title),
		Action: locales.TaskCancel(), Keep: locales.TaskKeep(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				nj, err := c.CancelTask(ctx, id)
				return func() { p.rem.UpsertTask(nj) }, err
			}, nil)
		},
	})
}

func (p *Page) followUp(id, text string, steer bool) {
	p.followDraft = ""
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		send := c.FollowUp
		if steer {
			send = c.Steer
		}
		nj, err := send(ctx, id, text)
		return func() { p.rem.UpsertTask(nj) }, err
	}, nil)
}

func (p *Page) interrupt(id string) {
	if p.stopping {
		return
	}
	p.stopping = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		nj, err := c.InterruptTask(ctx, id)
		return func() { p.rem.UpsertTask(nj) }, err
	}, func(error) { p.stopping = false })
}

func (p *Page) place(c *ui.Context, pal *theme.Palette, j protocol.Task) {
	part := func(svg *ui.SVG, text string) {
		ui.Icon(c, svg).Size(13, 13).TextColor(pal.TextMuted).Shrink(0)
		ui.Text(c, text).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
	}
	part(icon.Agent, j.Agent)
	if j.Project != "" {
		part(icon.Folder, j.Project)
	}
	if a, ok := agentOf(j, p.rem.Agents()); ok && a.Machine != "" {
		part(icon.Machine, a.Machine)
	}
}
