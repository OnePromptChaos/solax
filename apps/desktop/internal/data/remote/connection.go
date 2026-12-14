package remote

import (
	"cmp"
	"context"
	"errors"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type connection struct {
	wire    *client.ACP
	ready   bool
	roots   map[string]*attachment
	cancel  map[string]bool
	forms   map[protocol.ACPQuestion]*form
	answers map[protocol.ACPQuestion]chan error
}

type attachment struct {
	replay  map[string]*history
	waiters []func(error)
	failed  bool
}

func newConnection() *connection {
	return &connection{
		roots:   map[string]*attachment{},
		cancel:  map[string]bool{},
		forms:   map[protocol.ACPQuestion]*form{},
		answers: map[protocol.ACPQuestion]chan error{},
	}
}

func (l *connection) dial(ctx context.Context, c *client.Client, s *State, id uint64) error {
	post := func(fn func()) {
		s.on(id, func() {
			if s.link == l {
				fn()
			}
		})
	}
	wire, err := c.DialACP(ctx, client.ACPHandlers{
		Version: s.Version,
		Update:  func(e protocol.Event) { post(func() { s.afterSync(func() { s.update(e) }) }) },
		Push:    func(p protocol.Push) { post(func() { s.push(p) }) },
		Form: func(ctx context.Context, req acp.CreateElicitationRequestFormSession) (acp.CreateElicitationResponse, error) {
			return s.question(ctx, req, post)
		},
		Answer: func(result protocol.ACPAnswerResult) { post(func() { s.answered(result) }) },
	})
	l.wire = wire
	return err
}

func (s *State) unlink() {
	l := s.link
	if l == nil {
		return
	}
	s.link, s.drop = nil, nil
	s.data.gen++
	s.data.syncing, s.data.held = false, nil
	for _, ses := range s.data.sessions {
		clear(ses.live)
		ses.loaded, ses.requested = false, false
	}
	for _, a := range l.roots {
		a.finish(ErrStale)
	}
	for _, ack := range l.answers {
		close(ack)
	}
}

func (a *attachment) finish(err error) {
	waiters := a.waiters
	a.waiters, a.replay, a.failed = nil, nil, err != nil
	for _, fn := range waiters {
		fn(err)
	}
}

func (s *State) resume(root string, reload bool, done func(error)) {
	l := s.link
	if l == nil || !l.ready || root == "" {
		if done != nil {
			s.fail(ErrNoClient)
			done(ErrNoClient)
		}
		return
	}
	if a := l.roots[root]; a != nil {
		if a.replay != nil {
			if done != nil {
				a.waiters = append(a.waiters, done)
			}
			return
		}
		if !reload && !a.failed {
			if done != nil {
				done(nil)
			}
			return
		}
		if a.failed && done == nil {
			return
		}
	}
	a := &attachment{replay: map[string]*history{}}
	if done != nil {
		a.waiters = append(a.waiters, done)
	}
	l.roots[root] = a
	req := acp.ResumeSessionRequest{
		SessionID:  acp.SessionID(root),
		Cwd:        cmp.Or(s.data.cwds[root], "/"),
		ReplayFrom: acp.ReplayFromStart{},
	}
	var resumed acp.ResumeSessionResponse
	s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
		var err error
		resumed, err = wire.Resume(ctx, req)
		return nil, err
	}, func(err error) {
		if s.link != l {
			return
		}
		s.afterSync(func() {
			if err == nil {
				err = s.commitReplay(root, a)
				if err != nil {
					s.fail(err)
				} else if len(resumed.ConfigOptions) > 0 {
					if ses := s.data.sessions[root]; ses != nil {
						ses.applyConfigOptions(resumed.ConfigOptions)
					}
				}
			}
			a.finish(err)
		})
	})
}

func (s *State) commitReplay(root string, a *attachment) error {
	if h := a.replay[root]; h == nil || !h.loaded {
		return errors.New("missing ACP root replay marker")
	}
	for _, h := range a.replay {
		if !h.loaded {
			return errors.New("missing ACP child replay marker")
		}
	}
	d := &s.data
	for id, h := range a.replay {
		ses := d.sessions[id]
		if ses == nil {
			if len(d.sessions) >= maxSessions {
				continue
			}
			ses = s.addSession(id)
		}
		h.restoreStreams(ses.history)
		ses.history = *h
	}
	return nil
}

func (s *State) stage(a *attachment, id string) *history {
	if h := a.replay[id]; h != nil {
		return h
	}
	h := &history{}
	if old := s.data.sessions[id]; old != nil {
		h.keepLive(old.history)
	}
	a.replay[id] = h
	return h
}

func (s *State) update(e protocol.Event) {
	d := &s.data
	id := string(e.SessionID)
	root := cmp.Or(d.objects[id].RootID, id)
	a := s.link.roots[root]
	if a == nil || a.failed {
		return
	}
	var h *history
	if a.replay != nil {
		h = s.stage(a, id)
	} else if ses := d.sessions[id]; ses != nil {
		h = &ses.history
	}
	if h != nil && !h.add(e) {
		return
	}
	switch u := e.Update.(type) {
	case acp.SessionUpdateSubagentUpdate:
		childID := string(u.SessionID)
		if obj, ok, err := u.Meta.Or(nil).Get[protocol.ACPObject](protocol.ACPObjectKey); ok && err == nil && obj.ID != "" {
			d.bind(childID, obj)
		} else if _, ok := d.objects[childID]; !ok {
			d.objects[childID] = protocol.ACPObject{ParentID: id, RootID: root}
		}
		if a.replay != nil && a.replay[childID] == nil {
			parent := a.replay[root]
			s.stage(a, childID).loaded = parent != nil && parent.loaded
		}
		if !u.Capabilities.IsZero() {
			caps, _ := u.Capabilities.Get()
			s.link.cancel[childID] = caps.Cancel != nil
		}
	case acp.SessionUpdateSessionInfoUpdate:
		if obj, ok, err := u.Meta.Or(nil).Get[protocol.ACPObject](protocol.ACPObjectKey); ok && err == nil && obj.ID != "" {
			d.bind(id, obj)
		}
		if obj := d.objects[id]; obj.Kind == "chat" {
			for i := range d.chats {
				ch := &d.chats[i]
				if ch.ID != obj.ID {
					continue
				}
				if !u.Title.IsZero() {
					ch.Title = u.Title.Or("")
				}
				if !u.UpdatedAt.IsZero() {
					ch.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u.UpdatedAt.Or(""))
				}
				if _, ok := u.Meta.Or(nil)[protocol.ACPObjectKey]; ok {
					ch.SessionID, ch.Busy, ch.Queued = obj.RuntimeID, obj.Busy, obj.Queued
				}
				s.normalizeChats()
				break
			}
		}
	case acp.SessionUpdateStateUpdate:
		if obj := d.objects[id]; obj.Kind == "chat" {
			if busy, ok := busyAfter(u); ok {
				s.setChatBusy(obj.ID, busy)
			}
		}
	}
	if a.replay == nil {
		s.notify()
	}
}

func (s *State) setChatBusy(id string, busy bool) {
	for i := range s.data.chats {
		ch := &s.data.chats[i]
		if ch.ID == id {
			if !busy {
				ch.Queued = false
			}
			ch.Busy = busy && (ch.Busy || !ch.Queued)
			return
		}
	}
}
