package service

import (
	"context"
	"fmt"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *Service) Recall(ctx context.Context, a model.Actor, kind, id string) (protocol.Object, error) {
	if err := requireManager(a); err != nil {
		return protocol.Object{}, err
	}
	var obj protocol.Object
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		var err error
		obj, err = recall(ctx, tx, a, kind, id)
		return err
	})
	return obj, err
}

func recall(ctx context.Context, db *model.Queries, a model.Actor, kind, id string) (protocol.Object, error) {
	obj := protocol.Object{ID: id, Type: kind}
	switch kind {
	case "bot":
		bot, err := db.GetBot(ctx, id)
		if err != nil {
			return obj, err
		}
		m, err := db.GetMachine(ctx, bot.MachineID)
		if err != nil {
			return obj, err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return obj, err
		}
		obj.Summary = fmt.Sprintf("Bot %s@%s (%s, %s).", bot.Name, m.Name, bot.Runtime, onlineWord(m.Online))
		obj.Links = map[string]string{"machine": m.ID}
	case "machine":
		m, err := db.GetMachine(ctx, id)
		if err != nil {
			return obj, err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return obj, err
		}
		obj.Summary = fmt.Sprintf("Machine %q (%s, %s).", m.Name, m.State, onlineWord(m.Online))
	case "project":
		p, err := db.GetProject(ctx, id)
		if err != nil {
			return obj, err
		}
		if err := owned(a, p.OwnerID); err != nil {
			return obj, err
		}
		obj.Summary = fmt.Sprintf("Project %q (%s %s).", p.Name, p.Kind, p.Path)
		if p.MachineID != "" {
			obj.Links = map[string]string{"machine": p.MachineID}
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
