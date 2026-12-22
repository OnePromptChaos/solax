package chat

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem                *remote.State
	open               func(loc string)
	viewer             transcript.Viewer
	expanded, moreOpen *ui.Signal[bool]
}

func New(rem *remote.State, open func(loc string)) *Page {
	return &Page{
		rem: rem, open: open,
		viewer:   transcript.Viewer{Task: rem.Task, Run: rem.Run, Open: open, ReadOnly: true},
		expanded: ui.NewSignal(true), moreOpen: ui.NewSignal(false),
	}
}

func (p *Page) Reset() {
	p.expanded.Set(true)
	p.moreOpen.Set(false)
	p.viewer.Reset()
}

func (p *Page) View(r *ui.Route) {
	id := r.Param("id")
	if id == "" {
		if rt := widget.Router(); rt != nil {
			ui.Current().Post(func() {
				if ui.Untrack(rt.Path) == route.Chat {
					rt.Replace(route.Home)
				}
			})
		}
		return
	}

	rev := widget.Track(p.rem)
	selected := func() (protocol.Chat, bool) {
		_ = rev.Get()
		return p.rem.Chat(id)
	}
	title := func() string {
		ch, found := selected()
		switch {
		case !found && p.rem.Loaded():
			return locales.ChatNotFound()
		case ch.Title == "":
			return locales.ChatUntitled()
		default:
			return ch.Title
		}
	}
	r.Title(title)
	widget.Header(widget.PageSpec{
		TitleFunc: title, Sub: locales.ArchiveReadOnly(),
		Actions: func() {
			widget.Button(locales.ProjectNewSession(), widget.PlainButton, false, func() {
				p.open(route.Projects)
			})
		},
	})
	p.viewer.View(func() []transcript.Block {
		ch, found := selected()
		if !found {
			return nil
		}
		ses := p.rem.ChatSession(ch)
		return transcript.ChatBlocks(ses.Events, nil, false)
	}, func() {
		ui.Dynamic(func() {
			_, found := selected()
			switch {
			case !p.rem.Loaded():
				widget.Note(locales.Loading())
			case !found:
				widget.EmptyState(widget.EmptySpec{Icon: icon.Chat, Title: locales.ChatNotFound()})
			default:
				widget.EmptyState(widget.EmptySpec{Icon: icon.Chat, Title: locales.ArchiveEmpty()})
			}
		})
	})
}

// ArchivedListView renders the read-only archived chats list inside the
// Settings Editor Tab.
func (p *Page) ArchivedListView() {
	rev := widget.Track(p.rem)
	widget.EmbeddedPage(widget.PageSpec{
		Icon: icon.Chat, Title: locales.ArchivedChats(), Sub: locales.ArchiveHelp(),
		Count: func() string { _ = rev.Get(); return text.Count(len(p.rem.Chats())) },
	}, func() {
		ui.Dynamic(func() {
			_ = rev.Get()
			chats := p.rem.Chats()
			if len(chats) == 0 {
				widget.Card(func() { widget.Note(locales.ArchiveEmptyList()) })
				return
			}
			widget.Section("archived-chats", widget.SectionSpec{}, func() {
				for _, ch := range chats {
					id := ch.ID
					title := ch.Title
					if title == "" {
						title = locales.ChatUntitled()
					}
					at := ch.UpdatedAt
					widget.ListItem(id, nil, title, func() {
						if p.open != nil {
							p.open(route.ChatPath(id))
						}
					}, func() {
						ui.Icon(icon.Chat).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted), s.NoShrink(true))
						ui.Text(title).Style(theme.FontSize(13), s.TextColor(theme.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						widget.Chip(locales.ProjectFilesReadOnly(), widget.MarkQuiet)
						if !at.IsZero() {
							ui.Text(text.Ago(at)).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
						}
					})
				}
			})
		})
	})
}
