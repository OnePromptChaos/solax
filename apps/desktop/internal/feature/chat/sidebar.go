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

const superChatsShown = 4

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
	p.SidebarSection(shown)
}

func (p *Page) SidebarSection(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		sa, hasSuper := p.rem.SuperAgent()
		chats := p.rem.Chats()
		open := p.superOpen.Get()
		var extra func()
		if hasSuper {
			meta := sa.Name
			if sa.Machine != "" {
				meta += " · " + sa.Machine
			}
			extra = func() {
				ui.Text(meta).Style(
					theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			}
		}
		widget.AccordionHead("super", locales.SideSuperChat(), len(chats), open, extra, func() {
			p.superOpen.Set(!p.superOpen.Peek())
		})
		if !open {
			return
		}
		if len(chats) == 0 {
			widget.Note(locales.NoChatsYet())
			return
		}
		more := p.moreOpen.Get()
		limit := superChatsShown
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
			ui.ButtonBase().Key("more-super").Label(label).Style(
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
	selected := func() bool {
		if shown(target) {
			return true
		}
		if def, ok := p.rem.DefaultChat(); ok && def.ID == ch.ID && shown(route.Chat) {
			return true
		}
		return false
	}
	row := widget.SideRow("chat-"+ch.ID, selected).Label(title).Tooltip(title).Style(
		s.Height(30), s.Padding(0, 8), s.Align(s.Center),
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
