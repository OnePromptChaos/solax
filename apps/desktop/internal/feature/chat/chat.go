package chat

import (
	"context"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem      *remote.State
	viewer   transcript.Viewer
	draft    *ui.Signal[string]
	sending  *ui.Signal[bool]
	stopping bool
}

func New(rem *remote.State, open func(loc string)) *Page {
	return &Page{
		rem:     rem,
		viewer:  transcript.Viewer{Task: rem.Task, Run: rem.Run, Open: open},
		draft:   ui.NewSignal(""),
		sending: ui.NewSignal(false),
	}
}

func (p *Page) Reset() {
	p.draft.Set("")
	p.viewer.Reset()
}

func (p *Page) Status() {
	rev := widget.Track(p.rem)
	ui.Show(func() bool {
		_ = rev.Get()
		return p.rem.Super().Busy
	}, func() {
		widget.StatusIcon("running", false, 12)
	})
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavChat())
	rev := widget.Track(p.rem)
	rt := widget.Router()

	ready := ui.NewMemo(func() bool {
		_ = rev.Get()
		_, ok := p.rem.SuperAgent()
		return ok
	})
	working := ui.NewMemo(func() bool {
		_ = rev.Get()
		sup := p.rem.Super()
		return sup.Waiting || sup.Busy
	})
	busy := ui.NewMemo(func() bool { return p.sending.Get() || working.Get() })

	widget.Header(widget.PageSpec{
		Title: locales.NavChat(),
		SubFunc: func() string {
			_ = rev.Get()
			switch {
			case !ready.Get():
				return locales.ChatNotSetUp()
			case busy.Get():
				return locales.ChatWorking()
			case len(p.rem.Messages()) > 0:
				return locales.ChatMessages(len(p.rem.Messages()))
			}
			return ""
		},
	})

	p.viewer.View(func() []transcript.Block {
		_ = rev.Get()
		sup := p.rem.Super()
		ses := p.rem.Session(sup.Session)
		return transcript.WithWorking(
			transcript.ChatBlocks(p.rem.Messages(), ses.Events, transcript.LiveItems(ses.Live), sup.Busy, ses.Inputs...),
			busy.Get(),
		)
	}, func() { p.empty(ready, rt) })

	widget.PendingTray(widget.PendingSpec{
		Inputs: func() []protocol.PendingInput {
			_ = rev.Get()
			return p.rem.Session(p.rem.Super().Session).Inputs
		},
		CanSteer: func() bool {
			_ = rev.Get()
			return p.rem.Super().Busy && p.rem.SuperCanSteer()
		},
		Steer:  func(id string) { p.steerInput(p.rem.Super().Session, id) },
		Cancel: func(id string) { p.cancelInput(p.rem.Super().Session, id) },
	})

	widget.Composer{
		Key:         "composer",
		Placeholder: locales.ChatPlaceholder(),
		Draft:       p.draft,
		Commands: func() []ir.Command {
			_ = rev.Get()
			return p.rem.SuperCommands()
		},
		Disabled: func() bool { return !ready.Get() },
		Busy:     p.sending.Get,
		CanStop:  func() bool { return working.Get() && ready.Get() },
		Focus:    true,
		Send:     p.send,
		Stop:     p.interrupt,
		Info: func() {
			ui.Show(ready, func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Icon(icon.Sparkles).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted))
					ui.Text(func() string {
						_ = rev.Get()
						sa, _ := p.rem.SuperAgent()
						return locales.ChatAgentOn(sa.Name, sa.Machine)
					}).Style(
						s.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
					)
				})
			})
		},
	}.View()
}

type suggestion struct {
	icon *ui.SVG
	text func() string
}

var suggestions = []suggestion{
	{icon.Pencil, locales.ChatSuggestionReadme},
	{icon.Agent, locales.ChatSuggestionDoing},
	{icon.Tasks, locales.ChatSuggestionFailed},
}

func (p *Page) empty(ready *ui.Memo[bool], rt *ui.Router) {
	ui.Show(func() bool { return !ready.Get() }, func() {
		widget.EmptyState(widget.EmptySpec{
			Icon: icon.Sparkles, Title: locales.ChatNoSolaxTitle(),
			Detail: locales.ChatNoSolaxDetail(),
			Action: locales.OpenAgents(), Run: func() {
				if rt != nil {
					rt.Push(route.Agents())
				}
			},
		})
	}, func() {
		ui.Column().Key("empty").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, widget.Gutter, 14, widget.Gutter),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
				ui.Icon(icon.Sparkles).Style(s.Width(28), s.Height(28), s.TextColor(theme.Text), s.Margin(0, 0, 6, 0))
				ui.Text(locales.ChatEmptyTitle()).Style(s.FontSize(26), s.FontWeight(600), s.TextColor(theme.Text), s.TextAlign(s.Center))
				ui.Text(locales.ChatEmptyDetail()).Style(
					s.FontSize(14), s.TextColor(theme.TextMuted), s.MaxWidth(440), s.TextAlign(s.Center), s.LineHeight(1.45),
				)
			})
			ui.Row().Style(s.Justify(s.Center)).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(widget.ReadW), s.Gap(10), s.Align(s.Stretch)).Children(func() {
					for i, sg := range suggestions {
						p.suggestionCard(i, sg)
					}
				})
			})
		})
	})
}

func (p *Page) suggestionCard(i int, sg suggestion) {
	txt := sg.text()
	ui.ButtonBase().Key(i).Label(txt).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Direction(s.Vertical),
		s.Align(s.Start), s.Justify(s.Start), s.Padding(12, 14), s.Gap(8), s.Radius(14),
		s.BorderWidth(1), s.BorderColor(theme.Divider),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(theme.For().RowHover))
		}),
	).Children(func() {
		ui.Icon(sg.icon).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted))
		ui.Text(txt).Style(
			s.FontSize(13), s.LineHeight(1.4), s.TextColor(theme.Text), s.TextAlign(s.Start),
			s.MaxLines(2), s.Ellipsis("…"),
		)
	}).OnClick(func() {
		p.draft.Set(txt)
	})
}

func (p *Page) send(text string) {
	wasBusy := p.rem.Super().Busy
	steer := wasBusy && p.rem.SuperCanSteer()
	p.sending.Set(true)
	p.rem.SetSuperWaiting(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		send := c.SendToSuper
		if steer {
			send = c.SteerSuper
		}
		m, err := send(ctx, text)
		return func() {
			p.draft.Set("")
			if !wasBusy {
				p.rem.AddMessage(m)
			}
		}, err
	}, func(err error) {
		p.sending.Set(false)
		if err != nil && !errors.Is(err, remote.ErrStale) {
			p.rem.SetSuperWaiting(false)
		}
	})
}

func (p *Page) steerInput(sessionID, inputID string) {
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		return nil, c.SteerSessionInput(ctx, sessionID, inputID)
	}, nil)
}

func (p *Page) cancelInput(sessionID, inputID string) {
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		return nil, c.CancelSessionInput(ctx, sessionID, inputID)
	}, nil)
}

func (p *Page) interrupt() {
	if p.stopping {
		return
	}
	p.stopping = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		err := c.InterruptSuper(ctx)
		return func() { p.rem.SetSuperWaiting(false) }, err
	}, func(error) { p.stopping = false })
}
