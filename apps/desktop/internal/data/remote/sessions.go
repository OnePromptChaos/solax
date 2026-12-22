package remote

import (
	"cmp"
	"context"
	"slices"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

const maxSessions = 20

type Session struct {
	Events []protocol.Event
	Live   map[int]string
	Inputs []protocol.PendingInput
	Model  string
	Effort string
}

func (ses Session) MessageCount() int {
	n := 0
	for _, e := range ses.Events {
		switch e.Update.(type) {
		case acp.SessionUpdateUserMessage, acp.SessionUpdateAgentMessage, acp.SessionUpdateSessionMessage:
			if len(message(e.Update).Content.Or(nil)) > 0 {
				n++
			}
		}
	}
	return n
}

type session struct {
	history
	requested bool
	queue     guard
	runtime   string
	inputs    []protocol.PendingInput
	inputsGen uint64
	used      uint64
}

func (s *State) Session(id string) Session {
	ses := s.data.sessions[id]
	if ses == nil {
		return Session{}
	}
	return Session{Events: ses.events, Live: ses.streams(), Inputs: ses.inputs, Model: ses.model, Effort: ses.effort}
}

type objectKey struct {
	kind string
	id   string
}

func (d *data) bind(id string, obj protocol.ACPObject) {
	key := objectKey{obj.Kind, obj.ID}
	if old := d.ids[key]; old != "" && old != id {
		if ses := d.sessions[old]; ses != nil && d.sessions[id] == nil {
			d.sessions[id] = ses
		}
		delete(d.sessions, old)
		delete(d.objects, old)
	}
	d.objects[id] = obj
	d.ids[key] = id

}

func (s *State) publicID(kind, id string) string {
	return cmp.Or(s.data.ids[objectKey{kind, id}], protocol.PublicSessionID(kind, id))
}

func (s *State) parentSession(parent, chatID string) string {
	if parent == "" && chatID != "" {
		return s.publicID("chat", chatID)
	}
	return parent
}

func (s *State) readOnlySession(id string) bool {
	obj := s.data.objects[id]
	return obj.ReadOnly || obj.Kind == "chat" || strings.HasPrefix(id, "chat/")
}

func (s *State) key(kind, id, runtime string) string {
	if s.client == nil || id == "" {
		return runtime
	}
	return s.publicID(kind, id)
}

func (s *State) ChatSession(ch protocol.Chat) Session {
	id := s.key("chat", ch.ID, ch.SessionID)
	if ch.ID != "" {
		s.selectSession("chat", ch.ID, id, "")
	}
	return s.Session(id)
}

func (s *State) TaskSession(j protocol.Task) Session {
	id := s.key("task", j.ID, j.SessionID)
	s.selectSession("task", j.ID, s.taskRoot(j), j.SessionID)
	return s.Session(id)
}

func (s *State) selectSession(kind, objectID, root, runtime string) {
	if s.link == nil || !s.link.ready || objectID == "" || root == "" {
		return
	}
	id := s.publicID(kind, objectID)
	if _, ok := s.data.objects[id]; !ok {
		obj := protocol.ACPObject{Kind: kind, ID: objectID, RootID: root, RuntimeID: runtime}
		if root != id {
			obj.ParentID = root
		}
		s.data.bind(id, obj)
	}
	ses := s.data.sessions[id]
	if ses == nil {
		ses = s.addSession(id)
	}
	s.data.tick++
	ses.used = s.data.tick
	if !ses.requested {
		ses.requested = true
		s.resume(root, !ses.loaded, nil)
	}
	if !s.readOnlySession(root) && !s.readOnlySession(id) {
		s.watchQueue(ses, runtime)
	}
}

func (s *State) watchQueue(ses *session, runtime string) {
	if ses.runtime != runtime {
		ses.runtime, ses.inputs, ses.queue = runtime, nil, guard{}
		ses.inputsGen++
	}
	if runtime == "" || !ses.queue.due() {
		return
	}
	gen := ses.inputsGen
	ses.queue.start()
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		ins, err := c.SessionInputs(ctx, runtime)
		if notFound(err) {
			err = nil
		}
		return func() {
			if ses.inputsGen == gen {
				ses.inputs = ins
			}
		}, err
	}, func(err error) {
		if ses.runtime != runtime {
			return
		}
		if err != nil {
			ses.queue.settle(err)
		} else {
			ses.queue.finish()
		}
	})
}

func (s *State) sessionInputs(n protocol.SessionInputsNote) {
	for _, ses := range s.data.sessions {
		if n.SessionID != "" && n.SessionID == ses.runtime {
			ses.inputs = slices.Clone(n.Inputs)
			ses.inputsGen++
			s.notify()
			return
		}
	}
}

func (s *State) TaskCommands(j protocol.Task) []command.Command {
	sid := s.key("task", j.ID, j.SessionID)
	if cmds := s.sessionCommands(sid); len(cmds) > 0 {
		return command.Filter(cmds, command.ScopeAll)
	}
	rt := s.TaskRuntime(j)
	if m, ok := s.TaskMachine(j); ok && rt != "" {
		for _, pr := range m.Runtimes {
			if pr.Kind == rt {
				return command.Filter(pr.Commands, command.ScopeAll)
			}
		}
	}
	return nil
}

func (s *State) sessionCommands(id string) []command.Command {
	if ses := s.data.sessions[id]; ses != nil {
		return ses.cmds
	}
	return nil
}

func (s *State) TaskCanSteer(j protocol.Task) bool {
	rt := s.TaskRuntime(j)
	m, ok := s.TaskMachine(j)
	if !ok || rt == "" {
		return false
	}
	for _, pr := range m.Runtimes {
		if pr.Kind == rt {
			return pr.Caps.Native[protocol.ModeSteer]
		}
	}
	return false
}

func (s *State) addSession(id string) *session {
	d := &s.data
	d.tick++
	ses := &session{used: d.tick}
	d.sessions[id] = ses
	if len(d.sessions) > maxSessions {
		s.evict(id)
	}
	return ses
}

func (s *State) evict(keep string) {
	d := &s.data
	spare := s.activeSessions()
	spare[keep] = true
	victim, oldest := "", uint64(0)
	for id, ses := range d.sessions {
		if spare[id] || ses.queue.loading {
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
