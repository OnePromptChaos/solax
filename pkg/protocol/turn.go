package protocol

import acp "github.com/austiecodes/solax/pkg/acp/v2"

// TurnCause tells why a turn started.
type TurnCause string

const (
	CauseInput TurnCause = "input"
	CauseAuto  TurnCause = "auto"
)

const (
	metaCause  = metaPrefix + "cause"
	metaAnswer = metaPrefix + "answer"
)

// Running starts a turn.
func Running(cause TurnCause) acp.SessionUpdate {
	return state(acp.StateUpdateRunning{Meta: meta(metaCause, cause)})
}

// EndTurn ends a turn that did its work. answer is the final answer of the
// turn, which becomes the result of a task.
func EndTurn(answer string, usage *acp.Usage) acp.SessionUpdate {
	return idle(acp.IdleStateUpdateEndTurn{Usage: usage, Meta: meta(metaAnswer, answer)})
}

// Cancelled ends a turn that the user interrupted.
func Cancelled(usage *acp.Usage) acp.SessionUpdate {
	return idle(acp.IdleStateUpdateCancelled{Usage: usage})
}

// EndCommand ends the turn of a slash command that a runtime ran without the
// model. The turn has no answer, so a task keeps its result.
func EndCommand() acp.SessionUpdate {
	return idle(acp.IdleStateUpdateEndTurn{})
}

// Failed ends a turn that failed with message.
func Failed(message string, usage *acp.Usage) acp.SessionUpdate {
	return idle(acp.IdleStateUpdateError{
		Error: &acp.Error{Code: acp.ErrorCodeInternalError, Message: message},
		Usage: usage,
	})
}

// StateOf returns the state in u, and nil if u is not a state update. A turn
// starts with acp.StateUpdateRunning and ends with acp.StateUpdateIdle.
func StateOf(u acp.SessionUpdate) acp.StateUpdateVariant {
	s, ok := u.As[acp.SessionUpdateStateUpdate]()
	if !ok {
		return nil
	}
	return s.Value.Variant()
}

func CauseOf(running acp.StateUpdateRunning) TurnCause {
	cause, _ := readMeta[TurnCause](running.Meta, metaCause)
	return cause
}

// Answer returns the final answer of a turn, and false if the agent did not
// report one.
func Answer(end acp.IdleStateUpdateEndTurn) (string, bool) {
	return readMeta[string](end.Meta, metaAnswer)
}

func state[T acp.StateUpdateVariants](v T) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateStateUpdate{Value: acp.NewStateUpdate(v)})
}

func idle[T acp.IdleStateUpdateVariants](v T) acp.SessionUpdate {
	return state(acp.StateUpdateIdle{Value: acp.NewIdleStateUpdate(v)})
}
