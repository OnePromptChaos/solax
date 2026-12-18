package model

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

const SessionStopped protocol.SessionState = "stopped"

func (q *Queries) AddSessionEvent(ctx context.Context, e protocol.Event) (bool, error) {
	if e.Update == nil || e.Seq > math.MaxInt64 {
		return false, errs.ErrInvalid
	}
	n, err := q.InsertSessionEvent(ctx, string(e.SessionID), int64(e.Seq), e.Update.Tag(), EventPayload{e})
	return n > 0, err
}

func (q *Queries) LastSessionCommands(ctx context.Context, sessionID string) ([]command.Command, error) {
	e, err := q.LastSessionEvent(ctx, sessionID, acp.SessionUpdateAvailableCommandsUpdate{}.Tag())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u, _ := e.Update.(acp.SessionUpdateAvailableCommandsUpdate)
	return command.FromACP(u.AvailableCommands), nil
}

func (q *Queries) SaveFacts(ctx context.Context, sessionID string, facts []ListFactsRow) error {
	if err := q.ClearFacts(ctx, sessionID); err != nil {
		return err
	}
	for i, f := range facts {
		if err := q.AddFact(ctx, AddFactParams{SessionID: sessionID, Pos: int64(i), Object: f.Object, Label: f.Label, State: f.State}); err != nil {
			return err
		}
	}
	return nil
}
