package inbox

import (
	"maps"
	"slices"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
)

const section = "inbox"

type saved struct {
	Unread []string  `json:"unread,omitempty"`
	SeenAt time.Time `json:"seenAt,omitzero"`
}

type subscription struct {
	id uint64
	fn func()
}

type State struct {
	store   *local.Store
	unread  map[string]bool
	seenAt  time.Time
	nextSub uint64
	subs    []subscription
}

func New(store *local.Store) *State {
	s := &State{store: store}
	s.Reload()
	return s
}

func (s *State) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	s.nextSub++
	id := s.nextSub
	s.subs = append(s.subs, subscription{id: id, fn: fn})
	return func() {
		s.subs = slices.DeleteFunc(s.subs, func(sub subscription) bool { return sub.id == id })
	}
}

func (s *State) notify() {
	if len(s.subs) == 0 {
		return
	}
	subs := slices.Clone(s.subs)
	for _, sub := range subs {
		sub.fn()
	}
}

func (s *State) Reload() {
	var v saved
	s.store.ReadProfile(section, &v)
	s.unread = make(map[string]bool, len(v.Unread))
	for _, id := range v.Unread {
		s.unread[id] = true
	}
	s.seenAt = v.SeenAt
	s.notify()
}

func (s *State) Unread(id string) bool {
	return s.unread[id]
}

func (s *State) MarkUnread(id string) bool {
	if s.unread[id] {
		return false
	}
	s.unread[id] = true
	s.save()
	return true
}

func (s *State) MarkRead(id string) bool {
	if !s.unread[id] {
		return false
	}
	delete(s.unread, id)
	s.save()
	return true
}

func (s *State) IDs() []string {
	return slices.Sorted(maps.Keys(s.unread))
}

func (s *State) Keep(keep func(id string) bool) bool {
	n := len(s.unread)
	maps.DeleteFunc(s.unread, func(id string, _ bool) bool { return !keep(id) })
	if len(s.unread) == n {
		return false
	}
	s.save()
	return true
}

func (s *State) SeenAt() time.Time {
	return s.seenAt
}

func (s *State) SetSeenAt(t time.Time) {
	s.seenAt = t
	s.save()
}

func (s *State) save() {
	s.store.WriteProfile(section, saved{Unread: s.IDs(), SeenAt: s.seenAt})
	s.notify()
}
