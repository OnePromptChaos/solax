package desktop

import (
	"context"
	"slices"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func readSessionTree(ctx context.Context, store *model.Store, owner, parentID, root string, after map[string]uint64) ([]sessionNode, error) {
	return loadSessionTree(ctx, store, owner, parentID, root, after, nil)
}

func loadSessionTree(ctx context.Context, store *model.Store, owner, parentID, root string, after map[string]uint64, previous map[string]sessionNode) ([]sessionNode, error) {
	var nodes []sessionNode
	err := store.Snapshot(ctx, func(tx *model.Queries) error {
		scope := root
		if parentID != "" {
			scope = parentID
		}
		rows, err := visibleSessions(ctx, tx, owner, parentID, scope)
		if err != nil {
			return err
		}
		var allowed map[acp.SessionID]bool
		if parentID != "" {
			rows = slices.DeleteFunc(rows, func(r model.PublicTreeRow) bool { return r.PublicSession.RootID != root })
			allowed = make(map[acp.SessionID]bool, len(rows))
			for _, row := range rows {
				allowed[acp.SessionID(row.PublicSession.ID)] = true
			}
		}
		if len(rows) == 0 || rows[0].PublicSession.ID != root || rows[0].PublicSession.ParentID != "" {
			return errs.ErrNotFound
		}
		background := backgroundChildren(rows)
		nodes = make([]sessionNode, len(rows))
		for i, row := range rows {
			id := row.PublicSession.ID
			n, err := project(ctx, tx, row.PublicSession, background[id], previous[id].target)
			if err != nil {
				return err
			}
			n.High = uint64(row.High)
			if after != nil && n.High > after[n.ID] {
				events, err := tx.ListPublicEvents(ctx, owner, n.ID, int64(after[n.ID]))
				if err != nil {
					return err
				}
				n.Events = make([]protocol.Event, 0, len(events))
				for _, e := range events {
					ev := e.Payload.Event
					if u, ok := ev.Update.(acp.SessionUpdateSessionMessage); ok && allowed != nil {
						if !allowed[u.SenderSessionID.Or("")] || !allowed[u.RecipientSessionID.Or("")] {
							continue
						}
					}
					ev.SessionID, ev.Seq = acp.SessionID(n.ID), uint64(e.Seq)
					n.Events = append(n.Events, ev)
				}
			}
			nodes[i] = n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return nodes, nil
}

func liveEvent(n sessionNode, e protocol.Event) (protocol.Event, bool) {
	if n.RuntimeID == "" || string(e.SessionID) != n.RuntimeID || protocol.ChannelOf(e.Update) != protocol.ChannelLive {
		return protocol.Event{}, false
	}
	out := protocol.NewEvent(e.TurnID, e.Update)
	out.SessionID, out.At = acp.SessionID(n.ID), e.At
	err := out.Meta.Set(protocol.ACPRuntimeKey, protocol.ACPRuntime{ID: n.RuntimeID, Seq: e.Seq})
	return out, err == nil
}
