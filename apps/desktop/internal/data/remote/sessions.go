package remote

import (
	"context"
	"errors"
	"net/http"
	"slices"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

const maxSessions = 20

// Live is the text of a message or a thought that the agent still streams.
type Live struct {
	Thought bool
	Text    string
}

type Session struct {
	Events []protocol.Event
	Live   map[string]Live
	Inputs []protocol.PendingInput
	Model  string
}

type session struct {
	guard
	events    []protocol.Event
	cmds      []command.Command
	caps      *protocol.Caps
	kind      protocol.Kind
	model     string
	live      map[string]Live
	inputs    []protocol.PendingInput
	inputsGen uint64
	upTo      uint64
	used      uint64
}

func (s *State) Session(id string) Session {
	ses := s.touch(id)
	if ses == nil {
		return Session{}
	}
	return Session{Events: ses.events, Live: ses.live, Inputs: ses.inputs, Model: ses.model}
}

func (s *State) touch(id string) *session {
	d := &s.data
	ses := d.sessions[id]
	if ses == nil {
		if id == "" || !s.canLoad() {
			return nil
		}
		ses = s.addSession(id)
	}
	d.tick++
	ses.used = d.tick
	if s.canLoad() && ses.due() {
		s.loadSession(id, ses)
	}
	return ses
}

func (s *State) SuperCommands(sessionID string) []command.Command {
	ag, ok := s.SuperAgent()
	if !ok {
		return nil
	}
	return command.Filter(s.commandsFor(ag, sessionID), command.ScopeSuper)
}

func (s *State) TaskCommands(j protocol.Task) []command.Command {
	ag, ok := s.taskAgent(j)
	if !ok {
		return command.Filter(s.sessionCommands(j.SessionID), command.ScopeAll)
	}
	return command.Filter(s.commandsFor(ag, j.SessionID), command.ScopeAll)
}

func (s *State) taskAgent(j protocol.Task) (protocol.Agent, bool) {
	i := slices.IndexFunc(s.data.agents, func(a protocol.Agent) bool {
		return (j.AgentID != "" && a.ID == j.AgentID) || a.Name == j.Agent
	})
	if i < 0 {
		return protocol.Agent{}, false
	}
	return s.data.agents[i], true
}

func (s *State) commandsFor(ag protocol.Agent, sessionID string) []command.Command {
	if cmds := s.sessionCommands(sessionID); len(cmds) > 0 {
		return cmds
	}
	for _, m := range s.data.machines {
		if (ag.MachineID != "" && m.ID == ag.MachineID) || (ag.MachineID == "" && m.Name == ag.Machine) {
			for _, rt := range m.Runtimes {
				if rt.Kind == ag.Runtime {
					return rt.Commands
				}
			}
		}
	}
	return nil
}

func (s *State) sessionCommands(id string) []command.Command {
	if ses := s.touch(id); ses != nil {
		return ses.cmds
	}
	return nil
}

func (s *State) SuperCanSteer(sessionID string) bool {
	ag, ok := s.SuperAgent()
	if !ok {
		return false
	}
	return s.capsFor(ag, sessionID).Native[protocol.ModeSteer]
}

func (s *State) TaskCanSteer(j protocol.Task) bool {
	ag, ok := s.taskAgent(j)
	if !ok {
		if ses := s.touch(j.SessionID); ses != nil && ses.caps != nil {
			return ses.caps.Native[protocol.ModeSteer]
		}
		return false
	}
	return s.capsFor(ag, j.SessionID).Native[protocol.ModeSteer]
}

func (s *State) capsFor(ag protocol.Agent, sessionID string) protocol.Caps {
	if ses := s.touch(sessionID); ses != nil && ses.caps != nil {
		return *ses.caps
	}
	for _, m := range s.data.machines {
		if (ag.MachineID != "" && m.ID == ag.MachineID) || (ag.MachineID == "" && m.Name == ag.Machine) {
			for _, rt := range m.Runtimes {
				if rt.Kind == ag.Runtime {
					return rt.Caps
				}
			}
		}
	}
	return protocol.Caps{}
}

func (ses *session) setEvents(evs []protocol.Event) {
	ses.events, ses.cmds, ses.caps, ses.kind, ses.model = evs, nil, nil, "", ""
	for _, e := range evs {
		ses.applySession(e)
	}
}

func (ses *session) applySession(e protocol.Event) {
	switch u := e.Update.Variant().(type) {
	case acp.SessionUpdateAvailableCommandsUpdate:
		if len(u.AvailableCommands) > 0 {
			ses.cmds = command.FromACP(u.AvailableCommands)
		}
	case acp.SessionUpdateCustom:
		l, _ := protocol.LifecycleOf(e.Update)
		if l.Caps != nil {
			ses.caps = l.Caps
		}
		if l.Ref != nil && l.Ref.Kind != "" {
			ses.kind = l.Ref.Kind
		}
		if l.Model != "" {
			ses.model = l.Model
		}
	}
}

func (s *State) loadSession(id string, ses *session) {
	var after uint64
	if ses.loaded {
		after = ses.upTo
	}
	gen := ses.inputsGen
	ses.start()
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		evs, err := c.SessionEvents(ctx, id, int64(after))
		if err != nil {
			return nil, err
		}
		ins, ierr := c.SessionInputs(ctx, id)
		if ierr != nil {
			var ce *client.Error
			if !errors.As(ierr, &ce) || ce.Status != http.StatusNotFound {
				return nil, ierr
			}
			ins = nil
		}
		return func() {
			ses.merge(after, evs)
			if ses.inputsGen == gen {
				ses.inputs = ins
			}
			s.syncPlaceholderBusy(id, ses.events)
		}, nil
	}, ses.settle)
}

func (ses *session) merge(after uint64, fetched []protocol.Event) {
	last := max(after, lastSeq(fetched))
	evs := make([]protocol.Event, 0, len(ses.events)+len(fetched))
	var newer []protocol.Event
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
	ses.setEvents(evs)
	ses.prune(fetched, newer)
	ses.finish()
	ses.upTo = last
	if !ses.dirty {
		ses.upTo = max(last, lastSeq(evs))
	}
}

func (ses *session) prune(batches ...[]protocol.Event) {
	ended := false
	for _, evs := range batches {
		for _, e := range evs {
			if id, ok := liveDone(e.Update); ok {
				delete(ses.live, id)
			}
			if busy, ok := busyAfter(e.Update); ok {
				ended = !busy
			}
		}
	}
	if ended {
		clear(ses.live)
	}
}

func (s *State) sessionEvent(n protocol.SessionEventNote) {
	d := &s.data
	e := n.Event
	if n.Super {
		s.bindPlaceholder(n.SessionID)
		busy, set := busyAfter(e.Update)
		for i := range d.chats {
			if set && d.chats[i].SessionID == n.SessionID {
				d.chats[i].Busy = busy
			}
		}
	}
	if n.SessionID == "" {
		if n.Super {
			s.notify()
		}
		return
	}
	ses := d.sessions[n.SessionID]
	if ses == nil || !(ses.loaded || ses.loading) {
		if !n.Super && !s.chatSession(n.SessionID) {
			return
		}
		if ses == nil {
			ses = s.addSession(n.SessionID)
		}
	}
	ses.add(e)
	s.notify()
}

func (s *State) chatSession(id string) bool {
	return slices.ContainsFunc(s.data.chats, func(c protocol.Chat) bool { return c.SessionID == id })
}

func (s *State) bindPlaceholder(sessionID string) {
	if sessionID == "" {
		return
	}
	for i := range s.data.chats {
		if c := &s.data.chats[i]; c.ID == "" && c.SessionID == "" {
			c.SessionID = sessionID
		}
	}
}

func (s *State) sessionInputs(n protocol.SessionInputsNote) {
	d := &s.data
	if n.Super {
		s.bindPlaceholder(n.SessionID)
	}
	if n.SessionID == "" {
		if n.Super {
			s.notify()
		}
		return
	}
	ses := d.sessions[n.SessionID]
	if ses == nil {
		if !n.Super && !s.chatSession(n.SessionID) {
			return
		}
		ses = s.addSession(n.SessionID)
	}
	ses.inputs = slices.Clone(n.Inputs)
	ses.inputsGen++
	s.notify()
}

func (ses *session) add(e protocol.Event) {
	if protocol.ChannelOf(e.Update) == protocol.ChannelLive {
		ses.stream(e.Update)
		return
	}
	if id, ok := liveDone(e.Update); ok {
		delete(ses.live, id)
	}
	if n := len(ses.events); n > 0 && ses.events[n-1].Seq >= e.Seq {
		return
	}
	if busy, ok := busyAfter(e.Update); ok && !busy {
		clear(ses.live)
	}
	ses.events = append(ses.events, e)
	ses.applySession(e)
	if ses.inSync() {
		ses.upTo = e.Seq
	}
}

// stream adds a chunk of a message or a thought to its live text.
func (ses *session) stream(u acp.SessionUpdate) {
	var id string
	var l Live
	switch c := u.Variant().(type) {
	case acp.SessionUpdateAgentMessageChunk:
		id, l = string(c.MessageID), Live{Text: protocol.Text([]acp.ContentBlock{c.Content})}
	case acp.SessionUpdateAgentThoughtChunk:
		id, l = string(c.MessageID), Live{Thought: true, Text: protocol.Text([]acp.ContentBlock{c.Content})}
	default:
		return
	}
	if prev, ok := ses.live[id]; ok {
		l.Text = prev.Text + l.Text
	}
	ses.live[id] = l
}

// liveDone returns the ID of the streamed message or thought that u
// completes.
func liveDone(u acp.SessionUpdate) (string, bool) {
	switch c := u.Variant().(type) {
	case acp.SessionUpdateAgentMessage:
		return string(c.MessageID), !c.Content.IsZero()
	case acp.SessionUpdateAgentThought:
		return string(c.MessageID), !c.Content.IsZero()
	}
	return "", false
}

// busyAfter reports whether the agent is busy after u. ok is false when u
// does not change it.
func busyAfter(u acp.SessionUpdate) (busy, ok bool) {
	switch protocol.StateOf(u).(type) {
	case acp.StateUpdateRunning:
		return true, true
	case acp.StateUpdateIdle:
		return false, true
	}
	switch protocol.LifecycleKind(u.Tag()) {
	case protocol.LifecycleCommandDone, protocol.LifecycleExited:
		return false, true
	}
	return false, false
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
	spare[keep] = true
	for i, c := range d.chats {
		if i == 0 || c.Busy || c.Queued {
			spare[c.SessionID] = true
		}
	}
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

func lastSeq(evs []protocol.Event) uint64 {
	if n := len(evs); n > 0 {
		return evs[n-1].Seq
	}
	return 0
}
