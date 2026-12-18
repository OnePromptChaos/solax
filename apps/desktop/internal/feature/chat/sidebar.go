package chat

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) SidebarSubtitle() string {
	n := len(p.rem.Chats())
	if n == 0 {
		return ""
	}
	return locales.SideChatsSub(n)
}

func (p *Page) SidebarBusy() bool {
	return slices.ContainsFunc(p.rem.Chats(), func(c protocol.Chat) bool { return c.Busy })
}

func (p *Page) SidebarActions() {
	rev := widget.Track(p.rem)
	ui.Show(func() bool {
		_ = rev.Get()
		_, ok := p.rem.SuperAgent()
		return ok
	}, func() {
		widget.IconButton(icon.Plus, locales.ChatNew(), p.NewChat)
	})
}

func (p *Page) NewChat() {
	p.rem.CreateChat(func(ch protocol.Chat) {
		if p.open != nil {
			p.open(route.ChatPath(ch.ID))
		}
	})
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		sa, hasSuper := p.rem.SuperAgent()
		chats := p.rem.Chats()
		if hasSuper {
			ui.Row().Key("head-super").Style(
				s.Height(24), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Text(sa.Name).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
				ui.Spacer()
				ui.Text(string(sa.Runtime)+" · "+sa.Machine).Style(
					s.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})
		}
		if len(chats) == 0 {
			widget.Note(locales.NoChatsYet())
			return
		}
		for _, ch := range chats {
			p.sidebarRow(ch, shown)
		}
	})
}

func (p *Page) sidebarRow(ch protocol.Chat, shown func(loc string) bool) {
	title := ch.Title
	if title == "" {
		title = locales.ChatUntitled()
	}
	target := route.ChatPath(ch.ID)
	selected := func() bool {
		if shown(target) {
			return true
		}
		if def, ok := p.rem.DefaultChat(); ok && def.ID == ch.ID && shown(route.Chat) {
			return true
		}
		return false
	}
	sub := ""
	switch {
	case ch.Busy:
		sub = locales.ChatWorking()
	case ch.Queued:
		sub = locales.ChatQueued()
	default:
		if n := p.rem.CachedChatMessageCount(ch); n > 0 {
			sub = locales.ChatMessages(n)
		}
	}
	row := widget.SideRow("chat-"+ch.ID, selected).Label(title).Tooltip(title).Style(
		s.Height(0), s.MinHeight(42), s.Padding(6, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(15), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			if ch.Busy {
				widget.StatusIcon("running", false, 12)
				return
			}
			sym := icon.Chat
			if ch.Queued {
				sym = icon.Clock
			}
			ui.Icon(sym).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				if !ch.UpdatedAt.IsZero() {
					ui.Text(text.Since(ch.UpdatedAt)).Style(
						s.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
					)
				}
			})
			if sub != "" {
				ui.Text(sub).Style(
					s.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}
