package remote

import (
	"context"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

const maxSessions = 20

type Live struct {
	Kind string
	Text string
}

type Session struct {
	Events []ir.Event
	Live   map[string]Live
}

type session struct {
	guard
	events []ir.Event
	live   map[string]Live
	upTo   uint64
	used   uint64
}

func (s *State) Session(id string) Session {
	d := &s.data
	ses := d.sessions[id]
	if ses == nil {
		if id == "" || !s.canLoad() {
			return Session{}
		}
		ses = s.addSession(id)
	}
	d.tick++
	ses.used = d.tick
	if s.canLoad() && ses.due() {
		s.loadSession(id, ses)
	}
	return Session{Events: ses.events, Live: ses.live}
}

func (s *State) loadSession(id string, ses *session) {
	var after uint64
	if ses.loaded {
		after = ses.upTo
	}
	ses.start()
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		evs, err := c.SessionEvents(ctx, id, int64(after))
		return func() { ses.merge(after, evs) }, err
	}, ses.settle)
}

func (ses *session) merge(after uint64, fetched []ir.Event) {
	last := max(after, lastSeq(fetched))
	evs := make([]ir.Event, 0, len(ses.events)+len(fetched))
	var newer []ir.Event
	for _, e := range ses.events {
		switch {
		case e.Seq <= after:
			evs = append(evs, e)
		case e.Seq > last:
			newer = append(newer, e)
		}
	}
	for _, e := range fetched {
		if e.Seq > after {
			evs = append(evs, e)
		}
	}
	evs = append(evs, newer...)
	ses.events = evs
	ses.prune(fetched, newer)
	ses.finish()
	ses.upTo = last
	if !ses.dirty {
		ses.upTo = max(last, lastSeq(evs))
	}
}

func (ses *session) prune(batches ...[]ir.Event) {
	var turn ir.EventType
	for _, evs := range batches {
		for _, e := range evs {
			switch e.Type {
			case ir.ItemCompleted:
				if e.Item != nil {
					delete(ses.live, e.Item.ID)
				}
			case ir.TurnStarted, ir.TurnCompleted, ir.SessionExitedEvent:
				turn = e.Type
			}
		}
	}
	if turn == ir.TurnCompleted || turn == ir.SessionExitedEvent {
		clear(ses.live)
	}
}

func (s *State) sessionEvent(n protocol.SessionEventNote) {
	d := &s.data
	e := n.Event
	if n.Super {
		if n.SessionID != "" {
			d.super.Session = n.SessionID
		}
		switch e.Type {
		case ir.TurnStarted:
			d.super.Busy = true
		case ir.TurnCompleted, ir.SessionExitedEvent:
			d.super.Busy, d.super.Waiting = false, false
		}
	}
	if n.SessionID == "" {
		return
	}
	ses := d.sessions[n.SessionID]
	if ses == nil || !(ses.loaded || ses.loading) {
		if n.SessionID != d.super.Session {
			return
		}
		if ses == nil {
			ses = s.addSession(n.SessionID)
		}
	}
	ses.add(e)
}

func (ses *session) add(e ir.Event) {
	if e.Type == ir.ItemDelta && e.Delta != nil {
		l, ok := ses.live[e.Delta.ItemID]
		if !ok {
			l.Kind = e.Delta.Kind
		}
		l.Text += e.Delta.Text
		ses.live[e.Delta.ItemID] = l
		return
	}
	if e.Type == ir.ItemCompleted && e.Item != nil {
		delete(ses.live, e.Item.ID)
	}
	if n := len(ses.events); n > 0 && ses.events[n-1].Seq >= e.Seq {
		return
	}
	ses.events = append(ses.events, e)
	if ses.inSync() {
		ses.upTo = e.Seq
	}
}

func (s *State) addSession(id string) *session {
	d := &s.data
	d.tick++
	ses := &session{live: map[string]Live{}, used: d.tick}
	d.sessions[id] = ses
	if len(d.sessions) > maxSessions {
		s.evict(id)
	}
	return ses
}

func (s *State) evict(keep string) {
	d := &s.data
	spare := d.activeSessions()
	spare[keep], spare[d.super.Session] = true, true
	victim, oldest := "", uint64(0)
	for id, ses := range d.sessions {
		if spare[id] || ses.loading {
			continue
		}
		if victim == "" || ses.used < oldest {
			victim, oldest = id, ses.used
		}
	}
	if victim != "" {
		delete(d.sessions, victim)
	}
}

func lastSeq(evs []ir.Event) uint64 {
	if n := len(evs); n > 0 {
		return evs[n-1].Seq
	}
	return 0
}
