package local

import "slices"

type sub struct {
	id uint64
	fn func()
}

type Subs struct {
	next uint64
	list []sub
}

func (s *Subs) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	s.next++
	id := s.next
	s.list = append(s.list, sub{id: id, fn: fn})
	return func() {
		s.list = slices.DeleteFunc(s.list, func(x sub) bool { return x.id == id })
	}
}

func (s *Subs) Has() bool { return len(s.list) > 0 }

func (s *Subs) Notify() {
	if len(s.list) == 0 {
		return
	}
	for _, x := range slices.Clone(s.list) {
		x.fn()
	}
}
