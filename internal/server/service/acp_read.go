package service

import (
	"context"
	"slices"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type PublicTreeEntry struct {
	Row    model.PublicTreeRow
	Events []protocol.Event
}

func (s *Service) PublicRoots(ctx context.Context, params model.ListPublicRootsParams) ([]model.ListPublicRootsRow, error) {
	rows, err := s.store.Read.ListPublicRoots(ctx, params)
	return rows, model.DBError(err)
}

func (s *Service) PublicWatermarks(ctx context.Context, ownerID string) (map[string]uint64, error) {
	rows, err := s.store.Read.SnapshotPublicWatermarks(ctx, ownerID)
	if err != nil {
		return nil, model.DBError(err)
	}
	out := make(map[string]uint64, len(rows))
	for _, row := range rows {
		out[row.SessionID] = uint64(row.High)
	}
	return out, nil
}

func (s *Service) PublicSession(ctx context.Context, ownerID, id string) (model.PublicSession, error) {
	row, err := s.store.Read.GetPublicSession(ctx, ownerID, id)
	return row, model.DBError(err)
}

func (s *Service) SessionSettingsEvents(ctx context.Context, runtimeID string) ([]protocol.Event, error) {
	var out []protocol.Event
	for _, kind := range []string{"config_option_update", "available_commands_update"} {
		if e, err := s.store.Read.LastSessionEvent(ctx, runtimeID, kind); err == nil {
			out = append(out, e.Event)
		}
	}
	return out, nil
}

func (s *Service) ACPDraftView(ctx context.Context, a model.Actor, id string) (model.GetACPDraftViewRow, error) {
	row, err := s.store.Read.GetACPDraftView(ctx, a.OwnerID, id)
	if err != nil {
		return model.GetACPDraftViewRow{}, model.DBError(err)
	}
	d := row.AcpDraft
	if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
		return model.GetACPDraftViewRow{}, errs.ErrNotFound
	}
	if d.MachineID != "" && row.MachineFound == "" {
		return model.GetACPDraftViewRow{}, errs.ErrNotFound
	}
	if d.BotID != "" && row.BotFound == "" {
		return model.GetACPDraftViewRow{}, errs.ErrNotFound
	}
	return row, nil
}

func (s *Service) PublicSessionNode(ctx context.Context, ownerID, parentID, id string) (model.PublicTreeRow, []model.PublicTreeRow, error) {
	var (
		found model.PublicTreeRow
		rows  []model.PublicTreeRow
	)
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		root := parentID
		if root == "" {
			row, err := tx.GetPublicSession(ctx, ownerID, id)
			if err != nil {
				return err
			}
			root = row.RootID
		}
		var err error
		rows, err = visiblePublicTree(ctx, tx, ownerID, parentID, root)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.PublicSession.ID == id {
				found = row
				return nil
			}
		}
		return errs.ErrNotFound
	})
	return found, rows, err
}

func (s *Service) PublicSessionTree(ctx context.Context, ownerID, parentID, root string, after map[string]uint64) ([]PublicTreeEntry, error) {
	var entries []PublicTreeEntry
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		scope := root
		if parentID != "" {
			scope = parentID
		}
		rows, err := visiblePublicTree(ctx, tx, ownerID, parentID, scope)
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
		entries = make([]PublicTreeEntry, len(rows))
		for i, row := range rows {
			entry := PublicTreeEntry{Row: row}
			id := row.PublicSession.ID
			if after != nil && uint64(row.High) > after[id] {
				events, err := tx.ListPublicEvents(ctx, ownerID, id, int64(after[id]))
				if err != nil {
					return err
				}
				entry.Events = make([]protocol.Event, 0, len(events))
				for _, e := range events {
					ev := e.Payload.Event
					if u, ok := ev.Update.(acp.SessionUpdateSessionMessage); ok && allowed != nil {
						if !allowed[u.SenderSessionID.Or("")] || !allowed[u.RecipientSessionID.Or("")] {
							continue
						}
					}
					ev.SessionID, ev.Seq = acp.SessionID(id), uint64(e.Seq)
					entry.Events = append(entry.Events, ev)
				}
			}
			entries[i] = entry
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func visiblePublicTree(ctx context.Context, tx *model.Queries, ownerID, parentID, root string) ([]model.PublicTreeRow, error) {
	rows, err := tx.PublicTree(ctx, ownerID, root)
	if err != nil || parentID == "" {
		return rows, err
	}
	roots := make(map[string]string, len(rows))
	visible := rows[:0]
	for _, row := range rows {
		s := &row.PublicSession
		if s.ParentID == parentID {
			s.ParentID, s.RootID = "", s.ID
		} else if id, ok := roots[s.ParentID]; ok {
			s.RootID = id
		} else {
			continue
		}
		roots[s.ID] = s.RootID
		visible = append(visible, row)
	}
	return visible, nil
}
