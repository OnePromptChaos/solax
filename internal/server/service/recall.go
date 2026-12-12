package service

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

func Recall(ctx context.Context, a model.Actor, kind string, id model.ID) (protocol.Object, error) {
	var obj protocol.Object
	err := model.Snapshot(ctx, func(tx *sql.Tx) error {
		var err error
		obj, err = recall(ctx, tx, a, kind, id)
		return err
	})
	return obj, err
}

func recall(ctx context.Context, db model.Querier, a model.Actor, kind string, id model.ID) (protocol.Object, error) {
	obj := protocol.Object{ID: string(id), Type: kind}
	switch kind {
	case "message":
		m, err := model.GetMessage(ctx, db, id)
		if err != nil {
			return obj, err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return obj, err
		}
		if err := requireManager(a); err != nil {
			return obj, errs.ErrNotFound
		}
		obj.Summary = fmt.Sprintf("%s by %s:%s: %s", m.Kind, m.Author.Kind, m.Author.ID, clip(m.Text, 600))
		if m.Author.ID != "" {
			obj.Links = map[string]string{"author": string(m.Author.ID)}
		}
	case "agent":
		ag, err := model.GetAgent(ctx, db, id)
		if err != nil {
			return obj, err
		}
		m, err := model.GetMachine(ctx, db, ag.MachineID)
		if err != nil {
			return obj, err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return obj, err
		}
		obj.Summary = fmt.Sprintf("Agent %s@%s (%s, %s).", ag.Name, m.Name, ag.Runtime, onlineWord(m.Online))
		obj.Links = map[string]string{"machine": string(m.ID)}
	case "machine":
		m, err := model.GetMachine(ctx, db, id)
		if err != nil {
			return obj, err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return obj, err
		}
		obj.Summary = fmt.Sprintf("Machine %q (%s, %s).", m.Name, m.State, onlineWord(m.Online))
	case "project":
		p, err := model.GetProject(ctx, db, id)
		if err != nil {
			return obj, err
		}
		if err := owned(a, p.OwnerID); err != nil {
			return obj, err
		}
		obj.Summary = fmt.Sprintf("Project %q (%s %s).", p.Name, p.Source.Kind, p.Source.Path)
		if p.Source.MachineID != "" {
			obj.Links = map[string]string{"machine": string(p.Source.MachineID)}
		}
	default:
		return obj, fmt.Errorf("%w: unknown object type %q", errs.ErrInvalid, kind)
	}
	return obj, nil
}

func onlineWord(on bool) string {
	if on {
		return "online"
	}
	return "offline"
}
