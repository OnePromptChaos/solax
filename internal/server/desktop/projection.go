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
	"github.com/austiecodes/solax/internal/server/service"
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

func sessionInfo(s model.PublicSession, object protocol.ACPObject) (acp.SessionInfo, error) {
	object.Kind, object.ID = s.Kind, s.ObjectID
	object.ParentID, object.RootID = s.ParentID, s.RootID
	object.RuntimeID, object.ProjectID = s.RuntimeID, s.ProjectID
	object.ReadOnly = s.ReadOnly
	if s.Kind == "task" {
		object.Code = protocol.TaskCode(int(s.Number), "")
		object.State, object.CreatedAt = s.State, s.CreatedAt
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

func listSessionRoots(ctx context.Context, svc *service.Service, owner, parentID string, req acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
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
	rows, err := svc.PublicRoots(ctx, params)
	if err != nil {
		return out, err
	}
	if len(rows) > rootsPerPage {
		last := rows[rootsPerPage-1].PublicSession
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
		s := row.PublicSession
		s.ParentID, s.RootID = "", s.ID
		obj := protocol.ACPObject{TargetKind: protocol.TargetKind(row.TargetKind), BotID: row.BotID, Bot: row.BotName,
			MachineID: row.MachineID, Machine: row.MachineName, Runtime: protocol.Kind(row.Runtime), RequestedBy: row.RequestedBy}
		if out.Sessions[i], err = sessionInfo(s, obj); err != nil {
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

func projectSession(row model.PublicSession, bg []acp.BackgroundWork, target protocol.ACPObject) (sessionNode, error) {
	info, err := sessionInfo(row, target)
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

func projectRow(row model.PublicTreeRow, bg []acp.BackgroundWork) (sessionNode, error) {
	var target protocol.ACPObject
	if row.PublicSession.Kind == "task" {
		if row.TaskFound == "" {
			return sessionNode{}, errs.ErrNotFound
		}
		if row.MachineID != "" && row.MachineFound == "" {
			return sessionNode{}, errs.ErrNotFound
		}
		if row.BotID != "" && row.BotFound == "" {
			return sessionNode{}, errs.ErrNotFound
		}
		target = protocol.ACPObject{
			TargetKind:  protocol.TargetKind(row.TargetKind),
			BotID:       row.BotID,
			Bot:         row.BotName,
			MachineID:   row.MachineID,
			Machine:     row.MachineName,
			Runtime:     protocol.Kind(row.Runtime),
			RequestedBy: row.RequestedBy,
		}
	}
	n, err := projectSession(row.PublicSession, bg, target)
	if err != nil {
		return sessionNode{}, err
	}
	n.High = uint64(row.High)
	return n, nil
}

func getSessionNode(ctx context.Context, svc *service.Service, owner, parentID, id string) (sessionNode, error) {
	row, rows, err := svc.PublicSessionNode(ctx, owner, parentID, id)
	if err != nil {
		return sessionNode{}, err
	}
	return projectRow(row, backgroundChildren(rows)[id])
}
