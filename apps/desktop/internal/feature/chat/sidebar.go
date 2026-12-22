package chat

import (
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

const chatsShown = 4

func (p *Page) SidebarSection(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		chats := p.rem.Chats()
		if len(chats) == 0 {
			return
		}
		expanded := p.expanded.Get()
		widget.AccordionHead("archive", locales.ArchivedChats(), len(chats), expanded, nil, func() {
			p.expanded.Set(!p.expanded.Peek())
		})
		if !expanded {
			return
		}
		more := p.moreOpen.Get()
		limit := chatsShown
		for i, ch := range chats {
			if i == limit && !more {
				break
			}
			p.sidebarRow(ch, shown)
		}
		if len(chats) > limit {
			label := locales.ShowMore(len(chats) - limit)
			if more {
				label = locales.ShowLess()
			}
			ui.ButtonBase().Key("more-archive").Label(label).Style(
				s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.TextColor(pal.TextMuted)))
				}),
			).Children(func() {
				ui.Text(label).Style(theme.FontSize(11.5))
			}).OnClick(func() { p.moreOpen.Set(!p.moreOpen.Peek()) })
		}
	})
}

func (p *Page) sidebarRow(ch protocol.Chat, shown func(loc string) bool) {
	title := ch.Title
	if title == "" {
		title = locales.ChatUntitled()
	}
	target := route.ChatPath(ch.ID)
	selected := func() bool { return shown(target) }
	row := widget.SideRow("chat-"+ch.ID, selected).Label(title).Tooltip(title).Style(
		s.Height(30), s.Padding(0, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(15), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Chat).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint))
		})
		ui.Text(title).Style(
			theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		if !ch.UpdatedAt.IsZero() {
			ui.Text(text.Since(ch.UpdatedAt)).Style(
				theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			)
		}
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}
