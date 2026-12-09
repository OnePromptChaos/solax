package chat

import (
	"context"
	"errors"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
)

type Page struct {
	rem      *remote.State
	viewer   transcript.Viewer
	list     ui.ListState
	draft    string
	sending  bool
	stopping bool
}

func New(rem *remote.State, open func(loc string)) *Page {
	return &Page{rem: rem, viewer: transcript.Viewer{Task: rem.Task, Run: rem.Run, Open: open}}
}

func (p *Page) Reset() {
	p.draft, p.list = "", ui.ListState{}
	p.viewer.Reset()
}

func (p *Page) Status(c *ui.Context) {
	if p.rem.Super().Busy {
		widget.StatusIcon(c, "running", false, 12)
	}
}

func (p *Page) View(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavChat())
	pal := theme.For(c)
	sa, ready := p.rem.SuperAgent()
	sup := p.rem.Super()
	msgs := p.rem.Messages()
	working := sup.Waiting || sup.Busy
	busy := p.sending || working
	sub := ""
	switch {
	case !ready:
		sub = locales.ChatNotSetUp()
	case busy:
		sub = locales.ChatWorking()
	case len(msgs) > 0:
		sub = locales.ChatMessages(len(msgs))
	}
	widget.Header(c, widget.PageSpec{Title: locales.NavChat(), Sub: sub})

	ses := p.rem.Session(sup.Session)
	blocks := transcript.WithWorking(transcript.ChatBlocks(msgs, ses.Events, transcript.LiveItems(ses.Live), sup.Busy), busy)
	p.viewer.View(c, &p.list, blocks, func() { p.empty(c, pal, ready) })

	cm := widget.Composer{
		Key: "composer", Placeholder: locales.ChatPlaceholder(), Draft: &p.draft,
		Commands: p.rem.SuperCommands(),
		Disabled: !ready, Busy: p.sending, Focus: true, Send: p.send,
		Info: func() {
			if !ready {
				return
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Icon(c, icon.Sparkles).Size(13, 13).TextColor(pal.TextMuted)
				ui.Text(c, locales.ChatAgentOn(sa.Name, sa.Machine)).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Selectable()
			})
		},
	}
	if working && ready {
		cm.Stop = p.interrupt
	}
	cm.View(c)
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

func (p *Page) empty(c *ui.Context, pal *theme.Palette, ready bool) {
	if !ready {
		rt := c.Router()
		widget.EmptyState(c, widget.EmptySpec{
			Icon: icon.Sparkles, Title: locales.ChatNoSolaxTitle(),
			Detail: locales.ChatNoSolaxDetail(),
			Action: locales.OpenAgents(), Run: func() { rt.Push(route.Agents()) },
		})
		return
	}
	ui.Column(c.Key("empty")).Fill().Padding(0, widget.Gutter, 14, widget.Gutter).Children(func() {
		ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
			ui.Icon(c, icon.Sparkles).Size(28, 28).TextColor(pal.Text).Margin(0, 0, 6, 0)
			ui.Text(c, locales.ChatEmptyTitle()).FontSize(26).FontWeight(600).TextColor(pal.Text).TextAlign(ui.Center)
			ui.Text(c, locales.ChatEmptyDetail()).
				FontSize(14).TextColor(pal.TextMuted).MaxWidth(440).TextAlign(ui.Center).LineHeight(1.45)
		})
		ui.Row(c).Justify(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).MaxWidth(widget.ReadW).Gap(10).AlignItems(ui.Stretch).Children(func() {
				for i, s := range suggestions {
					p.suggestionCard(c, pal, i, s)
				}
			})
		})
	})
}

func (p *Page) suggestionCard(c *ui.Context, pal *theme.Palette, i int, s suggestion) {
	text := s.text()
	b := ui.ButtonBase(c.Key(i)).Grow(1).Basis(0).MinWidth(0).Column().AlignItems(ui.Start).Justify(ui.Start).Padding(12, 14).Gap(8).Radius(14).Label(text).
		Border(1, pal.Divider)
	if b.Hovered() {
		b.Background(pal.RowHover)
	}
	b.Children(func() {
		ui.Icon(c, s.icon).Size(14, 14).TextColor(pal.TextMuted)
		ui.Text(c, text).FontSize(13).LineHeight(1.4).TextColor(pal.Text).TextAlign(ui.Start).MaxLines(2).Ellipsis("…")
	})
	if b.Clicked() {
		p.draft = text
	}
}

func (p *Page) send(text string) {
	p.sending = true
	p.rem.SetSuperWaiting(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		m, err := c.SendToSuper(ctx, text)
		return func() {
			p.draft = ""
			p.rem.AddMessage(m)
		}, err
	}, func(err error) {
		p.sending = false
		if err != nil && !errors.Is(err, remote.ErrStale) {
			p.rem.SetSuperWaiting(false)
		}
	})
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
