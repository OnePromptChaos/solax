package protocol

import acp "github.com/austiecodes/solax/pkg/acp/v2"

type TurnCause string

const (
	CauseInput TurnCause = "input"
	CauseAuto  TurnCause = "auto"
)

const (
	metaCause  = metaPrefix + "cause"
	metaAnswer = metaPrefix + "answer"
)

func Running(cause TurnCause) acp.SessionUpdate {
	return acp.SessionUpdateStateUpdate{Value: acp.StateUpdateRunning{Meta: meta(metaCause, cause)}}
}

func EndTurn(answer string, usage *acp.Usage) acp.SessionUpdate {
	return idle(acp.IdleStateUpdateEndTurn{Usage: usage, Meta: meta(metaAnswer, answer)})
}

func Cancelled(usage *acp.Usage) acp.SessionUpdate {
	return idle(acp.IdleStateUpdateCancelled{Usage: usage})
}

func EndCommand() acp.SessionUpdate {
	return idle(acp.IdleStateUpdateEndTurn{})
}

func Failed(message string, usage *acp.Usage) acp.SessionUpdate {
	return idle(acp.IdleStateUpdateError{
		Error: &acp.Error{Code: acp.ErrorCodeInternalError, Message: message},
		Usage: usage,
	})
}

func StateOf(u acp.SessionUpdate) acp.StateUpdate {
	s, ok := u.(acp.SessionUpdateStateUpdate)
	if !ok {
		return nil
	}
	return s.Value
}

func CauseOf(running acp.StateUpdateRunning) TurnCause {
	cause, _ := readMeta[TurnCause](running.Meta, metaCause)
	return cause
}

func Answer(end acp.IdleStateUpdateEndTurn) (string, bool) {
	return readMeta[string](end.Meta, metaAnswer)
}

func idle(end acp.IdleStateUpdate) acp.SessionUpdate {
	return acp.SessionUpdateStateUpdate{Value: acp.StateUpdateIdle{Value: end}}
}
