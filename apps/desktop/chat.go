package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *desktop) chatPage(c *ui.Context) {
	pal := paletteFor(c)
	sa := d.superAgent()
	working := d.superWaiting || d.superBusy
	busy := d.sending || working
	sub := ""
	switch {
	case sa == nil:
		sub = locales.ChatNotSetUp()
	case busy:
		sub = locales.ChatWorking()
	case len(d.messages) > 0:
		sub = locales.ChatMessages(len(d.messages))
	}
	d.header(c, pageSpec{title: locales.NavChat(), sub: sub})

	blocks := withWorking(chatBlocks(d.messages, d.events[d.superSes], d.live[d.superSes], d.superBusy), busy)
	d.transcriptView(c, pal, &d.chatList, blocks, func() { d.chatEmpty(c, pal, sa != nil) })

	cm := composer{
		key: "composer", placeholder: locales.ChatPlaceholder(), draft: &d.draft,
		disabled: sa == nil, busy: d.sending, focus: true, send: d.send,
		info: func() {
			if sa == nil {
				return
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Icon(c, sparklesIcon).Size(13, 13).TextColor(pal.textMuted)
				ui.Text(c, locales.ChatAgentOn(sa.Name, sa.Machine)).FontSize(12.5).TextColor(pal.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
			})
		},
	}
	if working && sa != nil {
		cm.stop = d.interruptSuper
	}
	cm.view(c, pal)
}

type suggestion struct {
	icon *ui.SVG
	text func() string
}

var suggestions = []suggestion{
	{pencilIcon, locales.ChatSuggestionReadme},
	{agentIcon, locales.ChatSuggestionDoing},
	{tasksIcon, locales.ChatSuggestionFailed},
}

func (d *desktop) chatEmpty(c *ui.Context, pal *palette, ready bool) {
	if !ready {
		emptyState(c, pal, emptySpec{
			icon: sparklesIcon, title: locales.ChatNoSolaxTitle(),
			detail: locales.ChatNoSolaxDetail(),
			action: locales.OpenAgents(), run: func() { d.goTo(pageAgents) },
		})
		return
	}
	ui.Column(c.Key("empty")).Fill().Padding(0, gutter, 14, gutter).Children(func() {
		ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
			ui.Icon(c, sparklesIcon).Size(28, 28).TextColor(pal.text).Margin(0, 0, 6, 0)
			ui.Text(c, locales.ChatEmptyTitle()).FontSize(26).FontWeight(600).TextColor(pal.text).TextAlign(ui.Center)
			ui.Text(c, locales.ChatEmptyDetail()).
				FontSize(14).TextColor(pal.textMuted).MaxWidth(440).TextAlign(ui.Center).LineHeight(1.45)
		})
		ui.Row(c).Justify(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).MaxWidth(readW).Gap(10).AlignItems(ui.Stretch).Children(func() {
				for i, s := range suggestions {
					d.suggestionCard(c, pal, i, s)
				}
			})
		})
	})
}

func (d *desktop) suggestionCard(c *ui.Context, pal *palette, i int, s suggestion) {
	text := s.text()
	b := ui.ButtonBase(c.Key(i)).Grow(1).Basis(0).MinWidth(0).Column().AlignItems(ui.Start).Justify(ui.Start).Padding(12, 14).Gap(8).Radius(14).Label(text).
		Border(1, pal.divider)
	if b.Hovered() {
		b.Background(pal.rowHover)
	}
	b.Children(func() {
		ui.Icon(c, s.icon).Size(14, 14).TextColor(pal.textMuted)
		ui.Text(c, text).FontSize(13).LineHeight(1.4).TextColor(pal.text).TextAlign(ui.Start).MaxLines(2).Ellipsis("…")
	})
	if b.Clicked() {
		d.draft = text
	}
}

func (d *desktop) send(text string) {
	d.sending, d.superWaiting = true, true
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		m, err := c.SendToSuper(ctx, text)
		if err != nil {
			d.update(func() { d.sending, d.superWaiting = false, false })
			return nil, err
		}
		return func() {
			d.sending = false
			d.draft = ""
			d.addMessage(m)
		}, nil
	})
	if _, err := d.api(); err != nil {
		d.sending, d.superWaiting = false, false
	}
}

func (d *desktop) interruptSuper() {
	if d.stopping {
		return
	}
	d.stopping = true
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		if err := c.InterruptSuper(ctx); err != nil {
			d.update(func() { d.stopping = false })
			return nil, err
		}
		return func() { d.stopping, d.superWaiting = false, false }, nil
	})
	if _, err := d.api(); err != nil {
		d.stopping = false
	}
}

func (d *desktop) superAgent() *protocol.Agent {
	for i := range d.agents {
		if d.agents[i].Role == "super" {
			return &d.agents[i]
		}
	}
	return nil
}

type chatEvent struct {
	kind     string
	id       string
	name     string
	state    string
	question string
}

func parseEvent(text string) (chatEvent, bool) {
	var ev chatEvent
	rest, ok := strings.CutPrefix(text, "[")
	if !ok {
		return ev, false
	}
	ev.kind, rest, ok = strings.Cut(rest, " ")
	if !ok || (ev.kind != "task" && ev.kind != "workflow") {
		return ev, false
	}
	ev.id, rest, ok = strings.Cut(rest, "] ")
	if !ok || ev.id == "" {
		return ev, false
	}
	if ev.kind == "task" {
		if rest, ok = strings.CutPrefix(rest, "agent "); !ok {
			return ev, false
		}
	}
	if name, q, ok := strings.Cut(rest, ": asks: "); ok && ev.kind == "workflow" {
		ev.name, ev.state, ev.question = name, "waiting", q
		return ev, true
	}
	i := strings.LastIndex(rest, ": ")
	if i < 0 {
		return ev, false
	}
	ev.name, ev.state = rest[:i], rest[i+2:]
	if strings.HasPrefix(ev.state, "cancelled") {
		ev.state = "cancelled"
	}
	return ev, true
}
