package main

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

func (d *desktop) chatPage(c *ui.Context, r *ui.Route) {
	r.Title(locales.NavChat())
	pal := theme.For(c)
	sa, ready := d.rem.SuperAgent()
	sup := d.rem.Super()
	msgs := d.rem.Messages()
	working := sup.Waiting || sup.Busy
	busy := d.sending || working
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

	ses := d.rem.Session(sup.Session)
	blocks := transcript.WithWorking(transcript.ChatBlocks(msgs, ses.Events, liveItems(ses.Live), sup.Busy), busy)
	d.viewer.View(c, &d.chatList, blocks, func() { d.chatEmpty(c, pal, ready) })

	cm := widget.Composer{
		Key: "composer", Placeholder: locales.ChatPlaceholder(), Draft: &d.draft,
		Disabled: !ready, Busy: d.sending, Focus: true, Send: d.send,
		Info: func() {
			if !ready {
				return
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Icon(c, icon.Sparkles).Size(13, 13).TextColor(pal.TextMuted)
				ui.Text(c, locales.ChatAgentOn(sa.Name, sa.Machine)).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
			})
		},
	}
	if working && ready {
		cm.Stop = d.interruptSuper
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

func (d *desktop) chatEmpty(c *ui.Context, pal *theme.Palette, ready bool) {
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
					d.suggestionCard(c, pal, i, s)
				}
			})
		})
	})
}

func (d *desktop) suggestionCard(c *ui.Context, pal *theme.Palette, i int, s suggestion) {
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
		d.draft = text
	}
}

func (d *desktop) send(text string) {
	d.sending = true
	d.rem.SetSuperWaiting(true)
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		m, err := c.SendToSuper(ctx, text)
		return func() {
			d.draft = ""
			d.rem.AddMessage(m)
		}, err
	}, func(err error) {
		d.sending = false
		if err != nil && !errors.Is(err, remote.ErrStale) {
			d.rem.SetSuperWaiting(false)
		}
	})
}

func (d *desktop) interruptSuper() {
	if d.chatStopping {
		return
	}
	d.chatStopping = true
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		err := c.InterruptSuper(ctx)
		return func() { d.rem.SetSuperWaiting(false) }, err
	}, func(error) { d.chatStopping = false })
}
