package tasks

import (
	"context"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem     *remote.State
	confirm *widget.Confirm
	errText func(error) string
	open    func(loc string)

	viewer      transcript.Viewer
	list        ui.ListState
	followTask  string
	followDraft string
	stopping    bool
}

func New(rem *remote.State, confirm *widget.Confirm, errText func(error) string, open func(loc string)) *Page {
	return &Page{
		rem: rem, confirm: confirm, errText: errText, open: open,
		viewer: transcript.Viewer{Task: rem.Task, Run: rem.Run},
	}
}

func (p *Page) Reset() {
	p.followTask, p.followDraft = "", ""
	p.list = ui.ListState{}
	p.viewer.Reset()
}

func (p *Page) View(c *ui.Context, r *ui.Route) {
	id := r.Param("id")
	j, ok := p.rem.Task(id)
	if !ok {
		r.Title(id)
		conn := p.rem.Conn()
		widget.Missing(c, widget.MissingSpec{
			Icon: icon.Tasks, ID: id,
			Loaded: p.rem.Loaded(), Offline: conn.State == remote.Disconnected, Gone: p.rem.TaskNotFound(id), Error: p.errText(conn.Err),
			Title: locales.TaskNotFound(), Open: p.open,
		})
		return
	}
	title := j.Title
	if j.Number > 0 {
		title = j.Code() + " · " + j.Title
	}
	r.Title(title)
	p.detail(c, j)
}

func (p *Page) detail(c *ui.Context, j protocol.Task) {
	pal := theme.For(c)
	if p.followTask != j.ID {
		p.followTask, p.followDraft = j.ID, ""
	}
	sub := j.Agent + " · " + text.StateWord(string(j.State))
	if j.Number > 0 {
		sub = j.Code() + " · " + sub
	}
	widget.Header(c, widget.PageSpec{Title: j.Title, Sub: sub, Actions: func() {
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
		ui.Text(c, text).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Selectable()
	}
	part(icon.Agent, j.Agent)
	if j.Project != "" {
		part(icon.Folder, j.Project)
	}
	if a, ok := agentOf(j, p.rem.Agents()); ok && a.Machine != "" {
		part(icon.Machine, a.Machine)
	}
}

func agentOf(j protocol.Task, agents []protocol.Agent) (protocol.Agent, bool) {
	for _, a := range agents {
		if j.AgentID != "" && a.ID == j.AgentID {
			return a, true
		}
	}
	for _, a := range agents {
		if a.Name == j.Agent {
			return a, true
		}
	}
	return protocol.Agent{}, false
}
