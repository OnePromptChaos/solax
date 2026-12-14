package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

type sessionNode struct {
	ID         string
	OwnerID    string
	ParentID   string
	RootID     string
	RuntimeID  string
	Kind       string
	ObjectID   string
	ReadOnly   bool
	Info       acp.SessionInfo
	State      acp.StateUpdate
	Background []acp.BackgroundWork
	High       uint64
	Events     []protocol.Event
}

func sessionInfo(s model.PublicSession) (acp.SessionInfo, error) {
	object := protocol.ACPObject{
		Kind: s.Kind, ID: s.ObjectID, ParentID: s.ParentID, RootID: s.RootID,
		RuntimeID: s.RuntimeID, ProjectID: s.ProjectID, Default: s.IsDefault, ReadOnly: s.ReadOnly,
		Busy: s.Busy, Queued: s.Queued,
	}
	if s.Kind == "task" {
		object.Code = protocol.TaskCode(int(s.Number), "")
	}
	at := s.UpdatedAt.UTC().Format(time.RFC3339Nano)
	info := acp.SessionInfo{SessionID: acp.SessionID(s.ID), Cwd: acp.AbsolutePath(s.Cwd), Title: &s.Title, UpdatedAt: &at}
	err := info.Meta.Set(protocol.ACPObjectKey, object)
	return info, err
}

const rootsPerPage = 100

type rootCursor struct {
	LastAt time.Time
	LastID string
}

func listSessionRoots(ctx context.Context, owner, parentID string, req acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	var out acp.ListSessionsResponse
	params := model.ListPublicRootsParams{OwnerID: owner, ParentID: parentID, PageSize: rootsPerPage + 1}
	if req.Cwd != nil {
		params.Cwd = string(*req.Cwd)
		if !strings.HasPrefix(params.Cwd, "/") {
			return out, fmt.Errorf("%w: cwd must be an absolute path", errs.ErrInvalid)
		}
	}
	if req.Cursor != nil {
		raw, err := base64.RawURLEncoding.DecodeString(string(*req.Cursor))
		var cursor rootCursor
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.LastID == "" {
			return out, fmt.Errorf("%w: invalid list cursor", errs.ErrInvalid)
		}
		params.LastAt, params.LastID = cursor.LastAt.UTC(), cursor.LastID
	}
	rows, err := model.Read.ListPublicRoots(ctx, params)
	if err != nil {
		return out, model.DBError(err)
	}
	if len(rows) > rootsPerPage {
		last := rows[rootsPerPage-1]
		raw, err := json.Marshal(rootCursor{last.UpdatedAt.UTC(), last.ID})
		if err != nil {
			return out, err
		}
		next := acp.SessionListCursor(base64.RawURLEncoding.EncodeToString(raw))
		out.NextCursor = &next
		rows = rows[:rootsPerPage]
	}
	out.Sessions = make([]acp.SessionInfo, len(rows))
	for i, row := range rows {
		row.ParentID, row.RootID = "", row.ID
		if out.Sessions[i], err = sessionInfo(row); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (n sessionNode) association(replay bool) acp.SessionUpdateSubagentUpdate {
	u := acp.SessionUpdateSubagentUpdate{
		SessionID: acp.SessionID(n.ID), Cwd: optional.Of(n.Info.Cwd), Meta: optional.Of(n.Info.Meta),
	}
	if n.Info.Title != nil {
		u.Title = optional.Of(*n.Info.Title)
	}
	if !replay {
		caps := acp.SubagentSessionCapabilities{}
		if !n.ReadOnly {
			caps.Cancel = &acp.SessionCancelCapabilities{}
		}
		u.Capabilities = optional.Of(caps)
		u.State = optional.Of(n.State)
	}
	return u
}

func (n sessionNode) stateEvent() protocol.Event {
	ev := protocol.NewEvent("", acp.SessionUpdateStateUpdate{Value: n.State})
	ev.SessionID = acp.SessionID(n.ID)
	return ev
}

func foreground(row model.PublicSession, background []acp.BackgroundWork) acp.StateUpdate {
	switch row.State {
	case "running", "queued":
		return acp.StateUpdateRunning{Background: background}
	case "waiting", "pending":
		return acp.StateUpdateRequiresAction{Background: background}
	case "failed":
		failure := acp.IdleStateUpdateError{Background: background}
		if row.Error != "" {
			failure.Error = &acp.Error{Code: acp.ErrorCodeInternalError, Message: row.Error}
		}
		return acp.StateUpdateIdle{Value: failure}
	case "cancelled":
		return acp.StateUpdateIdle{Value: acp.IdleStateUpdateCancelled{Background: background}}
	case "done", "idle":
		return acp.StateUpdateIdle{Value: acp.IdleStateUpdateEndTurn{Background: background}}
	default:
		return acp.StateUpdateUnknown{Background: background}
	}
}

func backgroundChildren(rows []model.PublicTreeRow) map[string][]acp.BackgroundWork {
	children := make(map[string][]acp.BackgroundWork)
	for _, row := range rows {
		s := row.PublicSession
		if s.ParentID == "" || s.Awaited {
			continue
		}
		switch s.State {
		case "running", "queued", "waiting", "pending":
			child := acp.BackgroundWorkSubagent{SessionID: acp.SessionID(s.ID)}
			children[s.ParentID] = append(children[s.ParentID], child)
		}
	}
	return children
}

func project(row model.PublicSession, bg []acp.BackgroundWork) (sessionNode, error) {
	info, err := sessionInfo(row)
	if err != nil {
		return sessionNode{}, err
	}
	if bg == nil {
		bg = []acp.BackgroundWork{}
	}
	return sessionNode{
		ID: row.ID, OwnerID: row.OwnerID, ParentID: row.ParentID, RootID: row.RootID,
		RuntimeID: row.RuntimeID, Kind: row.Kind, ObjectID: row.ObjectID, ReadOnly: row.ReadOnly,
		Info: info, State: foreground(row, bg), Background: bg,
	}, nil
}

func getSessionNode(ctx context.Context, owner, parentID, id string) (sessionNode, error) {
	var node sessionNode
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		root := parentID
		if root == "" {
			row, err := tx.GetPublicSession(ctx, owner, id)
			if err != nil {
				return err
			}
			root = row.RootID
		}
		rows, err := visibleSessions(ctx, tx, owner, parentID, root)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.PublicSession.ID == id {
				node, err = project(row.PublicSession, backgroundChildren(rows)[id])
				return err
			}
		}
		return errs.ErrNotFound
	})
	return node, err
}

func visibleSessions(ctx context.Context, tx *model.Queries, owner, parentID, root string) ([]model.PublicTreeRow, error) {
	rows, err := tx.PublicTree(ctx, owner, root)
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
