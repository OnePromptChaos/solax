package remote

import (
	"cmp"
	"context"
	"slices"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

const chatPage = 500

type chatLog struct {
	guard
	msgs []protocol.Message
}

func (s *State) Chats() []protocol.Chat { return s.data.chats }

func (s *State) Chat(id string) (protocol.Chat, bool) {
	i := slices.IndexFunc(s.data.chats, func(c protocol.Chat) bool { return c.ID == id })
	if i < 0 {
		return protocol.Chat{}, false
	}
	return s.data.chats[i], true
}

func (s *State) DefaultChat() (protocol.Chat, bool) {
	if len(s.data.chats) == 0 {
		return protocol.Chat{}, false
	}
	return s.data.chats[0], true
}

func (s *State) CreatingChat() bool { return s.data.creating }

func (s *State) CreateChat(created func(protocol.Chat)) {
	d := &s.data
	if d.creating {
		return
	}
	d.creating = true
	s.notify()
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		ch, err := c.CreateSuperChat(ctx, "")
		return func() {
			s.UpsertChat(ch)
			if created != nil {
				created(ch)
			}
		}, err
	}, func(error) {
		d.creating = false
		s.notify()
	})
}

func (s *State) UpsertChat(c protocol.Chat) {
	d := &s.data
	if c.ID == "" {
		return
	}
	if i := slices.IndexFunc(d.chats, func(x protocol.Chat) bool { return x.ID == c.ID }); i >= 0 {
		d.chats[i] = c
	} else {
		d.chats = append(d.chats, c)
	}
	s.normalizeChats()
	s.notify()
}

// normalizeChats sorts the chats by the last update. When the server
// sends no chats, it adds one placeholder chat with no ID on the Super
// Agent session.
func (s *State) normalizeChats() {
	d := &s.data
	var placeholder protocol.Chat
	if i := slices.IndexFunc(d.chats, func(c protocol.Chat) bool { return c.ID == "" }); i >= 0 {
		placeholder = d.chats[i]
	}
	d.chats = slices.DeleteFunc(d.chats, func(c protocol.Chat) bool { return c.ID == "" })
	if len(d.chats) > 0 {
		slices.SortStableFunc(d.chats, func(a, b protocol.Chat) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
		return
	}
	a, ok := s.SuperAgent()
	if !ok {
		d.chats = nil
		return
	}
	if a.SessionID != "" && a.SessionID != placeholder.SessionID {
		placeholder = protocol.Chat{SessionID: a.SessionID}
	}
	d.chats = []protocol.Chat{placeholder}
}

func (s *State) MessagesInChat(chatID string) []protocol.Message {
	if log := s.chatLog(chatID); log != nil {
		return log.msgs
	}
	return nil
}

func (s *State) chatLog(chatID string) *chatLog {
	d := &s.data
	log := d.logs[chatID]
	if log == nil {
		if !s.canLoad() {
			return nil
		}
		log = &chatLog{}
		d.logs[chatID] = log
	}
	if s.canLoad() && log.due() {
		s.loadChat(chatID, log)
	}
	return log
}

func (s *State) loadChat(chatID string, log *chatLog) {
	log.start()
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		msgs, err := c.LatestSuperChatMessages(ctx, chatID, chatPage)
		return func() {
			log.msgs = withNewer(msgs, log.msgs)
			log.finish()
		}, err
	}, log.settle)
}

// withNewer returns a fetched page plus the pushed messages that are
// newer than the page.
func withNewer(fetched, local []protocol.Message) []protocol.Message {
	var last int64
	if n := len(fetched); n > 0 {
		last = fetched[n-1].Seq
	}
	for _, m := range local {
		if m.Seq > last {
			fetched = append(fetched, m)
		}
	}
	return fetched
}

func (d *data) seedLogs(msgs []protocol.Message) {
	clear(d.logs)
	for _, m := range msgs {
		log := d.logs[m.ChatID]
		if log == nil {
			log = &chatLog{}
			d.logs[m.ChatID] = log
		}
		log.msgs = append(log.msgs, m)
	}
	for _, log := range d.logs {
		slices.SortStableFunc(log.msgs, bySeq)
		log.finish()
	}
}

func (s *State) AddMessage(m protocol.Message) {
	d := &s.data
	log := d.logs[m.ChatID]
	if log == nil {
		log = &chatLog{}
		d.logs[m.ChatID] = log
	}
	if slices.ContainsFunc(log.msgs, func(x protocol.Message) bool { return x.ID == m.ID }) {
		return
	}
	log.msgs = append(log.msgs, m)
	slices.SortStableFunc(log.msgs, bySeq)
	s.notify()
}

func (s *State) RemoveMessage(id string) {
	removed := false
	for _, log := range s.data.logs {
		n := len(log.msgs)
		log.msgs = slices.DeleteFunc(log.msgs, func(m protocol.Message) bool { return m.ID == id })
		removed = removed || len(log.msgs) != n
	}
	if removed {
		s.notify()
	}
}

func bySeq(a, b protocol.Message) int { return cmp.Compare(a.Seq, b.Seq) }

// syncPlaceholderBusy sets the busy state of the placeholder chat from
// the events of its session.
func (s *State) syncPlaceholderBusy(sessionID string, evs []ir.Event) {
	d := &s.data
	i := slices.IndexFunc(d.chats, func(c protocol.Chat) bool { return c.ID == "" && c.SessionID == sessionID })
	if i < 0 {
		return
	}
	for j := len(evs) - 1; j >= 0; j-- {
		switch evs[j].Type {
		case ir.TurnStarted:
			d.chats[i].Busy = true
			return
		case ir.TurnCompleted, ir.CommandCompleted, ir.SessionExitedEvent:
			d.chats[i].Busy = false
			return
		}
	}
}
