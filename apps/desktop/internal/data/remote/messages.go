package remote

import (
	"slices"

	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *State) Chats() []protocol.Chat { return s.data.chats }

func (s *State) Chat(id string) (protocol.Chat, bool) {
	i := slices.IndexFunc(s.data.chats, func(c protocol.Chat) bool { return c.ID == id })
	if i < 0 {
		return protocol.Chat{}, false
	}
	return s.data.chats[i], true
}

func (s *State) normalizeChats() {
	d := &s.data
	d.chats = slices.DeleteFunc(d.chats, func(c protocol.Chat) bool { return c.ID == "" })
	slices.SortStableFunc(d.chats, func(a, b protocol.Chat) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
}
