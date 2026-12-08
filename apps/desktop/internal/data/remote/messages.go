package remote

import (
	"cmp"
	"slices"

	"github.com/austiecodes/solax/pkg/protocol"
)

type Super struct {
	Session string
	Busy    bool
	Waiting bool
}

func (s *State) Messages() []protocol.Message { return s.data.messages }

func (s *State) AddMessage(m protocol.Message) {
	d := &s.data
	if slices.ContainsFunc(d.messages, func(x protocol.Message) bool { return x.ID == m.ID }) {
		return
	}
	d.messages = append(d.messages, m)
	slices.SortStableFunc(d.messages, func(a, b protocol.Message) int { return cmp.Compare(a.Seq, b.Seq) })
	s.notify()
}

func (s *State) RemoveMessage(id string) {
	d := &s.data
	n := len(d.messages)
	d.messages = slices.DeleteFunc(d.messages, func(m protocol.Message) bool { return m.ID == id })
	if len(d.messages) != n {
		s.notify()
	}
}

func (s *State) Super() Super { return s.data.super }

func (s *State) SetSuperWaiting(waiting bool) {
	if s.data.super.Waiting == waiting {
		return
	}
	s.data.super.Waiting = waiting
	s.notify()
}
