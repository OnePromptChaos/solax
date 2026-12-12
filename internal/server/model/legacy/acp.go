package legacy

import (
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

// The _meta keys of the first ACP layout that the current layout does not use.
const (
	metaItem      = "solax.dev/item"
	metaSession   = "solax.dev/session"
	metaLifecycle = "solax.dev/lifecycle"
	metaStarted   = "solax.dev/started"
	metaRequest   = "solax.dev/request"
	metaReason    = "solax.dev/reason"
	metaCode      = "solax.dev/code"
	metaCost      = "solax.dev/costUSD"
)

var acpLifecycle = map[string]protocol.LifecycleKind{
	"":        protocol.LifecycleUpdated,
	"started": protocol.LifecycleStarted,
	"reset":   protocol.LifecycleReset,
	"exited":  protocol.LifecycleExited,
}

// fromACP returns u, an update in the first ACP layout or in the current one,
// in the current layout.
func fromACP(u acp.SessionUpdate) []acp.SessionUpdate {
	if protocol.ChannelOf(u) == protocol.ChannelLive {
		return nil
	}
	switch v := u.Variant().(type) {
	case acp.SessionUpdateAvailableCommandsUpdate:
		info, _, _ := v.Meta.Get[sessionInfo](metaSession)
		info.Commands = command.FromACP(v.AvailableCommands)
		return info.updates(lifecycleKind(v.Meta))
	case acp.SessionUpdateSessionInfoUpdate:
		m := v.Meta.Or(nil)
		if info, ok, err := m.Get[sessionInfo](metaSession); ok && err == nil {
			return info.updates(lifecycleKind(m))
		}
	case acp.SessionUpdateUsageUpdate:
		return nil
	case acp.SessionUpdateStateUpdate:
		return fromState(u, v)
	case acp.SessionUpdateToolCallUpdate:
		facts, ok, err := v.Meta.Or(nil).Get[toolFacts](metaItem)
		if !ok || err != nil {
			break
		}
		return []acp.SessionUpdate{acp.NewSessionUpdate(facts.apply(v, protocol.ToolText(v.Content.Or(nil))))}
	case acp.SessionUpdateAgentMessage:
		v.Meta = withoutItem(v.Meta)
		return []acp.SessionUpdate{acp.NewSessionUpdate(v)}
	case acp.SessionUpdateAgentThought:
		v.Meta = withoutItem(v.Meta)
		return []acp.SessionUpdate{acp.NewSessionUpdate(v)}
	case acp.SessionUpdateUserMessage:
		v.Meta = withoutItem(v.Meta)
		return []acp.SessionUpdate{acp.NewSessionUpdate(v)}
	case acp.SessionUpdateCompactionUpdate:
		v.Meta = withoutItem(v.Meta)
		return []acp.SessionUpdate{acp.NewSessionUpdate(v)}
	case acp.SessionUpdatePlanUpdate:
		if _, ok := v.Meta[metaStarted]; ok {
			return nil
		}
		v.Meta = without(v.Meta, metaItem)
		return []acp.SessionUpdate{acp.NewSessionUpdate(v)}
	case acp.SessionUpdateNotice:
		return []acp.SessionUpdate{protocol.Notice(v.Severity, protocol.NoticeCode(v), v.Title)}
	}
	return []acp.SessionUpdate{u}
}

func lifecycleKind(m acp.Meta) protocol.LifecycleKind {
	name, _, _ := m.Get[string](metaLifecycle)
	return acpLifecycle[name]
}

// fromState drops the permission requests of the first ACP layout and the
// facts that it kept about the end of a turn: the reason of an interrupt, the
// code of an error and the cost.
func fromState(u acp.SessionUpdate, s acp.SessionUpdateStateUpdate) []acp.SessionUpdate {
	switch state := s.Value.Variant().(type) {
	case acp.StateUpdateRequiresAction:
		return nil
	case acp.StateUpdateRunning:
		if _, ok := state.Meta[metaRequest]; ok {
			return nil
		}
	case acp.StateUpdateIdle:
		switch end := state.Value.Variant().(type) {
		case acp.IdleStateUpdateEndTurn:
			end.Usage = withoutCost(end.Usage)
			return []acp.SessionUpdate{idle(end)}
		case acp.IdleStateUpdateCancelled:
			end.Usage, end.Meta = withoutCost(end.Usage), without(end.Meta, metaReason)
			return []acp.SessionUpdate{idle(end)}
		case acp.IdleStateUpdateError:
			end.Usage, end.Meta = withoutCost(end.Usage), without(end.Meta, metaCode)
			return []acp.SessionUpdate{idle(end)}
		}
	}
	return []acp.SessionUpdate{u}
}

// without returns m without key, and nil when m has no other key.
func without(m acp.Meta, key string) acp.Meta {
	delete(m, key)
	if len(m) == 0 {
		return nil
	}
	return m
}

func withoutItem(m optional.Value[acp.Meta]) optional.Value[acp.Meta] {
	if rest := without(m.Or(nil), metaItem); rest != nil {
		return optional.Of(rest)
	}
	return optional.Value[acp.Meta]{}
}

func withoutCost(u *acp.Usage) *acp.Usage {
	if u != nil {
		u.Meta = without(u.Meta, metaCost)
	}
	return u
}
