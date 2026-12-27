package desktop

import (
	"context"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func readSessionTree(ctx context.Context, svc *service.Service, owner, parentID, root string, after map[string]uint64) ([]sessionNode, error) {
	entries, err := svc.PublicSessionTree(ctx, owner, parentID, root, after)
	if err != nil {
		return nil, err
	}
	rows := make([]model.PublicTreeRow, len(entries))
	for i, e := range entries {
		rows[i] = e.Row
	}
	background := backgroundChildren(rows)
	nodes := make([]sessionNode, len(entries))
	for i, e := range entries {
		n, err := projectRow(e.Row, background[e.Row.PublicSession.ID])
		if err != nil {
			return nil, err
		}
		n.Events = e.Events
		nodes[i] = n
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
