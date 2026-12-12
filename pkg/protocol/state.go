package protocol

import (
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

func stateUpdate[T acp.StateUpdateVariants](v T) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateStateUpdate{Value: acp.NewStateUpdate(v)})
}

func Running(cause TurnCause) acp.SessionUpdate {
	return stateUpdate(acp.StateUpdateRunning{Meta: metadata("cause", cause)})
}

func Idle(turn Turn) acp.SessionUpdate {
	usage := tokenCounts(turn.Usage)
	var extra acp.Meta
	if turn.Answer != nil {
		extra = metadata("answer", *turn.Answer)
	}
	var idle acp.IdleStateUpdate
	switch turn.Status {
	case TurnInterrupted:
		if turn.Error != nil {
			extra = metadata("reason", turn.Error.Message)
		}
		idle = acp.NewIdleStateUpdate(acp.IdleStateUpdateCancelled{Usage: usage, Meta: extra})
	case TurnFailed:
		failure := acp.IdleStateUpdateError{Usage: usage}
		if turn.Error != nil {
			failure.Error = &acp.Error{Code: acp.ErrorCodeInternalError, Message: turn.Error.Message}
			if turn.Error.Code != "" {
				failure.Meta = metadata("code", turn.Error.Code)
			}
		}
		idle = acp.NewIdleStateUpdate(failure)
	default:
		idle = acp.NewIdleStateUpdate(acp.IdleStateUpdateEndTurn{Usage: usage, Meta: extra})
	}
	return stateUpdate(acp.StateUpdateIdle{Value: idle})
}

func (e Event) Turn() *Turn {
	update, ok := e.Update.As[acp.SessionUpdateStateUpdate]()
	if !ok {
		return nil
	}
	switch state := update.Value.Variant().(type) {
	case acp.StateUpdateRunning:
		if e.Type() != TurnStarted {
			return nil
		}
		return &Turn{Cause: readMeta[TurnCause](state.Meta, "cause")}
	case acp.StateUpdateIdle:
		turn := Turn{Status: TurnOK}
		switch v := state.Value.Variant().(type) {
		case acp.IdleStateUpdateEndTurn:
			turn.Answer = readMeta[*string](v.Meta, "answer")
			turn.Usage = usageView(v.Usage)
		case acp.IdleStateUpdateCancelled:
			turn.Status, turn.Usage = TurnInterrupted, usageView(v.Usage)
			if reason := readMeta[string](v.Meta, "reason"); reason != "" {
				turn.Error = &Error{Message: reason}
			}
		case acp.IdleStateUpdateError:
			turn.Status, turn.Usage = TurnFailed, usageView(v.Usage)
			if v.Error != nil {
				turn.Error = &Error{Message: v.Error.Message, Code: readMeta[string](v.Meta, "code")}
			}
		default:
			turn.Status = TurnFailed
			turn.Error = &Error{Message: "agent stopped: " + state.Value.Tag()}
		}
		return &turn
	}
	return nil
}

func RequestState(kind EventType, r Request) acp.SessionUpdate {
	m := metadata("request", r)
	if kind == RequestResolved {
		return stateUpdate(acp.StateUpdateRunning{Meta: m})
	}
	return stateUpdate(acp.StateUpdateRequiresAction{Meta: m})
}

func (e Event) Request() *Request {
	update, ok := e.Update.As[acp.SessionUpdateStateUpdate]()
	if !ok {
		return nil
	}
	switch s := update.Value.Variant().(type) {
	case acp.StateUpdateRequiresAction:
		return readMeta[*Request](s.Meta, "request")
	case acp.StateUpdateRunning:
		return readMeta[*Request](s.Meta, "request")
	}
	return nil
}

func tokenCounts(u *Usage) *acp.Usage {
	if u == nil {
		return nil
	}
	a := &acp.Usage{InputTokens: uint64(max(0, u.Input)), OutputTokens: uint64(max(0, u.Output))}
	if u.CacheRead > 0 {
		a.CachedReadTokens = new(uint64(u.CacheRead))
	}
	if u.CacheWrite > 0 {
		a.CachedWriteTokens = new(uint64(u.CacheWrite))
	}
	a.TotalTokens = a.InputTokens + a.OutputTokens + uint64(max(0, u.CacheRead)) + uint64(max(0, u.CacheWrite))
	if u.CostUSD != 0 {
		a.Meta = metadata("costUSD", u.CostUSD)
	}
	return a
}

func usageView(a *acp.Usage) *Usage {
	if a == nil {
		return nil
	}
	u := &Usage{Input: int64(a.InputTokens), Output: int64(a.OutputTokens), CostUSD: readMeta[float64](a.Meta, "costUSD")}
	if a.CachedReadTokens != nil {
		u.CacheRead = int64(*a.CachedReadTokens)
	}
	if a.CachedWriteTokens != nil {
		u.CacheWrite = int64(*a.CachedWriteTokens)
	}
	return u
}

func TokenUsage(u Usage) acp.SessionUpdate {
	counts := tokenCounts(&u)
	counts.Meta = nil
	update := acp.SessionUpdateUsageUpdate{Meta: optional.Of(metadata("tokens", counts))}
	if u.CostUSD != 0 {
		update.Cost = optional.Of(acp.Cost{Amount: u.CostUSD, Currency: "USD"})
	}
	return acp.NewSessionUpdate(update)
}

func (e Event) Usage() *Usage {
	update, ok := e.Update.As[acp.SessionUpdateUsageUpdate]()
	if !ok {
		return nil
	}
	u := usageView(readMeta[*acp.Usage](update.Meta.Or(nil), "tokens"))
	if u == nil {
		u = &Usage{}
	}
	if cost, ok := update.Cost.Get(); ok && cost.Currency == "USD" {
		u.CostUSD = cost.Amount
	}
	return u
}
