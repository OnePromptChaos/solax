package remote

import (
	"cmp"
	"maps"
	"slices"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type history struct {
	events          []protocol.Event
	replay          []protocol.Event
	messages        map[messageKey]int
	live            map[messageKey]string
	children        map[acp.SessionID]int
	cmds            []command.Command
	model           string
	effort          string
	hasModel        bool
	hasEffort       bool
	modelMeta       bool
	effortMeta      bool
	modelOverride   bool
	effortOverride  bool
	modelDefault    string
	effortDefault   string
	effortNoChoices bool
	kind            protocol.Kind
	loaded          bool
	upTo            uint64
	liveFrom        uint64
}

func (h *history) stageReplay(e protocol.Event) bool {
	if h.loaded {
		return h.add(e)
	}
	if _, ok := e.Update.(acp.SessionUpdateReplayComplete); !ok {
		h.replay = append(h.replay, e)
		return true
	}
	orderReplay(h.replay)
	for _, event := range h.replay {
		h.add(event)
	}
	h.replay = nil
	return h.add(e)
}

func orderReplay(events []protocol.Event) {
	sequenced := func(e protocol.Event) bool {
		return e.Seq != 0 && protocol.ChannelOf(e.Update) == protocol.ChannelReliable
	}
	var previous uint64
	for _, e := range events {
		if !sequenced(e) {
			continue
		}
		if e.Seq >= previous {
			previous = e.Seq
			continue
		}
		ordered := slices.DeleteFunc(slices.Clone(events), func(e protocol.Event) bool { return !sequenced(e) })
		slices.SortStableFunc(ordered, func(a, b protocol.Event) int { return cmp.Compare(a.Seq, b.Seq) })
		for i, item := range events {
			if sequenced(item) {
				events[i], ordered = ordered[0], ordered[1:]
			}
		}
		return
	}
}

type messageKey struct {
	kind string
	id   acp.MessageID
}

func (h *history) keepLive(prev history) {
	h.live = maps.Clone(prev.live)
	h.liveFrom = prev.upTo
}

func (h *history) restoreStreams(prev history) {
	for key := range h.live {
		if _, exists := h.messages[key]; exists {
			continue
		}
		if i, ok := prev.messages[key]; ok && message(prev.events[i].Update).Content.IsZero() {
			h.patch(prev.events[i])
		}
	}
}

func (h *history) streams() map[int]string {
	if len(h.live) == 0 {
		return nil
	}
	out := make(map[int]string, len(h.live))
	for key, text := range h.live {
		if i, ok := h.messages[key]; ok {
			out[i] = text
		}
	}
	return out
}

func (h *history) add(e protocol.Event) bool {
	if _, ok := e.Update.(acp.SessionUpdateReplayComplete); ok {
		h.loaded = true
		return true
	}
	if protocol.ChannelOf(e.Update) == protocol.ChannelLive {
		h.stream(e)
		return true
	}
	if e.Seq != 0 {
		if e.Seq <= h.upTo {
			return false
		}
		h.upTo = e.Seq
	}
	if busy, ok := busyAfter(e.Update); ok && !busy && (e.Seq == 0 || e.Seq > h.liveFrom) {
		clear(h.live)
	}
	h.applySession(e)
	switch u := e.Update.(type) {
	case acp.SessionUpdateSessionInfoUpdate, acp.SessionUpdateAvailableCommandsUpdate, acp.SessionUpdateConfigOptionUpdate:
		return true
	case acp.SessionUpdateSubagentUpdate:
		h.associate(e, u)
	case acp.SessionUpdateUserMessage, acp.SessionUpdateAgentMessage, acp.SessionUpdateAgentThought, acp.SessionUpdateSessionMessage:
		h.patch(e)
	default:
		h.events = append(h.events, e)
	}
	return true
}

func patchValue[T any](old, next optional.Value[T]) optional.Value[T] {
	if next.IsZero() {
		return old
	}
	return next
}

func (h *history) associate(e protocol.Event, sub acp.SessionUpdateSubagentUpdate) {
	if h.children == nil {
		h.children = map[acp.SessionID]int{}
	}
	i, ok := h.children[sub.SessionID]
	if !ok {
		h.children[sub.SessionID] = len(h.events)
		h.events = append(h.events, e)
		return
	}
	prev := h.events[i].Update.(acp.SessionUpdateSubagentUpdate)
	sub.Title = patchValue(prev.Title, sub.Title)
	sub.Description = patchValue(prev.Description, sub.Description)
	sub.Capabilities = patchValue(prev.Capabilities, sub.Capabilities)
	sub.State = patchValue(prev.State, sub.State)
	sub.Cwd = patchValue(prev.Cwd, sub.Cwd)
	sub.AdditionalDirectories = patchValue(prev.AdditionalDirectories, sub.AdditionalDirectories)
	sub.Meta = protocol.MergeMeta(prev.Meta, sub.Meta)
	h.events[i].Update = sub
}

func message(u acp.SessionUpdate) acp.SessionUpdateAgentMessage {
	switch m := u.(type) {
	case acp.SessionUpdateAgentMessage:
		return m
	case acp.SessionUpdateAgentThought:
		return acp.SessionUpdateAgentMessage(m)
	case acp.SessionUpdateUserMessage:
		return acp.SessionUpdateAgentMessage(m)
	case acp.SessionUpdateSessionMessage:
		return acp.SessionUpdateAgentMessage{MessageID: m.MessageID, Content: m.Content, Meta: m.Meta}
	}
	return acp.SessionUpdateAgentMessage{}
}

func (h *history) patch(e protocol.Event) {
	next := message(e.Update)
	key := messageKey{e.Update.Tag(), next.MessageID}
	if !next.Content.IsZero() && (e.Seq == 0 || e.Seq > h.liveFrom) {
		delete(h.live, key)
	}
	if h.messages == nil {
		h.messages = map[messageKey]int{}
	}
	i, exists := h.messages[key]
	if !exists {
		h.messages[key] = len(h.events)
		h.events = append(h.events, e)
		return
	}
	prev := message(h.events[i].Update)
	next.Content = patchValue(prev.Content, next.Content)
	next.Meta = protocol.MergeMeta(prev.Meta, next.Meta)
	switch m := e.Update.(type) {
	case acp.SessionUpdateSessionMessage:
		old := h.events[i].Update.(acp.SessionUpdateSessionMessage)
		m.SenderSessionID = patchValue(old.SenderSessionID, m.SenderSessionID)
		m.RecipientSessionID = patchValue(old.RecipientSessionID, m.RecipientSessionID)
		m.SenderMessageID = patchValue(old.SenderMessageID, m.SenderMessageID)
		m.RecipientMessageID = patchValue(old.RecipientMessageID, m.RecipientMessageID)
		m.Content, m.Meta = next.Content, next.Meta
		e.Update = m
	case acp.SessionUpdateAgentThought:
		e.Update = acp.SessionUpdateAgentThought(next)
		if prev.Content.IsZero() && !next.Content.IsZero() && !next.Content.IsNull() {
			h.messages[key] = len(h.events)
			h.events = append(h.events, e)
			return
		}
	case acp.SessionUpdateUserMessage:
		incoming := e.Update.(acp.SessionUpdateUserMessage)
		repositioned := !incoming.Content.IsZero() && !incoming.Content.IsNull() &&
			!prev.Content.IsZero() && !prev.Content.IsNull()
		e.Update = acp.SessionUpdateUserMessage(next)
		if repositioned {
			cleared := h.events[i].Update.(acp.SessionUpdateUserMessage)
			cleared.Content = optional.Null[[]acp.ContentBlock]()
			h.events[i].Update = cleared
			h.messages[key] = len(h.events)
			h.events = append(h.events, e)
			return
		}
	default:
		e.Update = next
	}
	h.events[i].Update = e.Update
}

func (h *history) stream(e protocol.Event) {
	var block acp.ContentBlock
	switch chunk := e.Update.(type) {
	case acp.SessionUpdateAgentMessageChunk:
		e.Update, block = acp.SessionUpdateAgentMessage{MessageID: chunk.MessageID}, chunk.Content
	case acp.SessionUpdateAgentThoughtChunk:
		e.Update, block = acp.SessionUpdateAgentThought{MessageID: chunk.MessageID}, chunk.Content
	case acp.SessionUpdateUserMessageChunk:
		e.Update, block = acp.SessionUpdateUserMessage{MessageID: chunk.MessageID}, chunk.Content
	case acp.SessionUpdateSessionMessageChunk:
		e.Update, block = acp.SessionUpdateSessionMessage{MessageID: chunk.MessageID}, chunk.Content
	default:
		return
	}
	key := messageKey{e.Update.Tag(), message(e.Update).MessageID}
	if _, ok := h.messages[key]; !ok {
		h.patch(e)
	}
	if h.live == nil {
		h.live = map[messageKey]string{}
	}
	h.live[key] += protocol.Text([]acp.ContentBlock{block})
}

func (h *history) setEvents(evs []protocol.Event) {
	*h = history{}
	for _, e := range evs {
		h.add(e)
	}
}

func (h *history) applySession(e protocol.Event) {
	switch u := e.Update.(type) {
	case acp.SessionUpdateAvailableCommandsUpdate:
		h.cmds = command.FromACP(u.AvailableCommands)
	case acp.SessionUpdateConfigOptionUpdate:
		h.applyConfigOptions(u.ConfigOptions)
	case acp.SessionUpdateCustom:
		l, _ := protocol.LifecycleOf(e.Update)
		if l.Ref != nil && l.Ref.Kind != "" {
			h.kind = l.Ref.Kind
		}
	}
}

func (h *history) applyConfigOptions(opts []acp.SessionConfigOption) {
	if v, meta, hasMeta, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel); ok {
		h.model, h.hasModel, h.modelMeta = v, true, hasMeta
		if hasMeta {
			h.modelOverride, h.modelDefault = meta.Override, meta.Default
		}
	}
	if v, meta, hasMeta, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); ok {
		h.effort, h.hasEffort, h.effortMeta = v, true, hasMeta
		if hasMeta {
			h.effortOverride, h.effortDefault = meta.Override, meta.Default
			h.effortNoChoices = hasNoEffortChoices(opts)
		} else {
			h.effortNoChoices = false
		}
	}
}

func hasNoEffortChoices(opts []acp.SessionConfigOption) bool {
	for _, o := range opts {
		sel, ok := o.(acp.SessionConfigOptionSelect)
		if !ok || sel.Category == nil || *sel.Category != acp.SessionConfigOptionCategoryThoughtLevel {
			continue
		}
		if choices, err := sel.Options.As[[]acp.SessionConfigSelectOption](); err == nil {
			for _, ch := range choices {
				if ch.Value != "" {
					return false
				}
			}
			return len(choices) > 0
		}
		return false
	}
	return false
}

func busyAfter(u acp.SessionUpdate) (busy, ok bool) {
	switch protocol.StateOf(u).(type) {
	case acp.StateUpdateRunning:
		return true, true
	case acp.StateUpdateIdle, acp.StateUpdateRequiresAction:
		return false, true
	}
	return false, u != nil && protocol.LifecycleKind(u.Tag()) == protocol.LifecycleExited
}
