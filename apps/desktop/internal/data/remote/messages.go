package remote

import (
	"context"
	"errors"
	"slices"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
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

func (s *State) DefaultChat() (protocol.Chat, bool) {
	if id := s.data.firstChat; id != "" {
		if ch, ok := s.Chat(id); ok {
			return ch, true
		}
	}
	if len(s.data.chats) == 0 {
		return protocol.Chat{}, false
	}
	ch := s.data.chats[0]
	for _, other := range s.data.chats[1:] {
		if !other.CreatedAt.IsZero() && (ch.CreatedAt.IsZero() || other.CreatedAt.Before(ch.CreatedAt) || other.CreatedAt.Equal(ch.CreatedAt) && other.ID < ch.ID) {
			ch = other
		}
	}
	return ch, true
}

func (s *State) CreatingChat() bool { return s.data.creating }

func (s *State) CreateChat(created func(protocol.Chat)) {
	if s.data.creating {
		return
	}
	s.data.creating = true
	connID := s.conn.ID
	s.notify()
	s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
		out, err := newSession(ctx, wire, protocol.ACPSetup{Kind: "chat"})
		if err != nil {
			return nil, err
		}
		result, _, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
		if err != nil || result.Chat == nil || result.Chat.ID == "" {
			return nil, errors.New("missing chat in ACP session result")
		}
		return func() {
			s.register(out)
			s.UpsertChat(*result.Chat)
			if created != nil {
				created(*result.Chat)
			}
		}, nil
	}, func(err error) {
		if s.conn.ID == connID {
			s.data.creating = false
		}
	})
}

func (s *State) RenameChat(id, title string, done func(error)) {
	root := s.publicID("chat", id)
	s.withRoot(root, done, func() {
		s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
			out, err := wire.SetTitle(ctx, acp.SessionID(root), title)
			return func() {
				if ch, ok := s.Chat(id); ok {
					ch.Title = out.Title
					s.UpsertChat(ch)
				}
			}, err
		}, done)
	})
}

func (s *State) UpsertChat(c protocol.Chat) {
	d := &s.data
	if c.ID == "" {
		return
	}
	if i := slices.IndexFunc(d.chats, func(x protocol.Chat) bool { return x.ID == c.ID }); i >= 0 {
		if d.chats[i].UpdatedAt.After(c.UpdatedAt) {
			return
		}
		d.chats[i] = c
	} else {
		d.chats = append(d.chats, c)
	}
	s.normalizeChats()
	s.notify()
}

func (s *State) normalizeChats() {
	d := &s.data
	d.chats = slices.DeleteFunc(d.chats, func(c protocol.Chat) bool { return c.ID == "" })
	if len(d.chats) > 0 {
		slices.SortStableFunc(d.chats, func(a, b protocol.Chat) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
		return
	}
	if a, ok := s.SuperAgent(); ok {
		d.chats = []protocol.Chat{{SessionID: a.SessionID}}
	}
}
