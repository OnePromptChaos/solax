package remote

import (
	"cmp"
	"slices"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *data) indexListedTask(info acp.SessionInfo, obj protocol.ACPObject) {
	j := protocol.Task{
		ID: obj.ID, TargetKind: obj.TargetKind, BotID: obj.BotID, Bot: obj.Bot,
		MachineID: obj.MachineID, Machine: obj.Machine, Runtime: obj.Runtime,
		ProjectID: obj.ProjectID, SessionID: obj.RuntimeID, RequestedBy: obj.RequestedBy,
		State: protocol.TaskState(obj.State), CreatedAt: obj.CreatedAt,
	}
	j.Number, _ = protocol.ParseTaskNumber(obj.Code)
	if info.Title != nil {
		j.Title = *info.Title
	}
	if info.UpdatedAt != nil {
		j.UpdatedAt, _ = time.Parse(time.RFC3339Nano, *info.UpdatedAt)
	}
	d.indexProjectTask(j)
}

func (d *data) indexProjectTask(j protocol.Task) {
	if j.UpdatedAt.IsZero() {
		j.UpdatedAt = j.CreatedAt
	}
	old := d.projectRoots[j.ID]
	if old.UpdatedAt.After(j.UpdatedAt) {
		return
	}
	if j.ID == "" || !userTaskRoot(j) {
		delete(d.projectRoots, j.ID)
		return
	}
	j.ProjectID = cmp.Or(j.ProjectID, old.ProjectID)
	if j.ProjectID == "" && j.Project != "" {
		for _, p := range d.projects {
			if p.Name == j.Project {
				j.ProjectID = p.ID
				break
			}
		}
	}
	if j.ProjectID == "" {
		return
	}
	j.TargetKind = cmp.Or(j.TargetKind, old.TargetKind)
	j.BotID, j.Bot = cmp.Or(j.BotID, old.BotID), cmp.Or(j.Bot, old.Bot)
	j.MachineID, j.Machine = cmp.Or(j.MachineID, old.MachineID), cmp.Or(j.Machine, old.Machine)
	j.Runtime = cmp.Or(j.Runtime, old.Runtime)
	j.Prompt, j.Result, j.Error = "", "", ""
	d.projectRoots[j.ID] = j
}

func (d *data) updateProjectTask(obj protocol.ACPObject, u acp.SessionUpdateSessionInfoUpdate) {
	j, ok := d.projectRoots[obj.ID]
	if !ok {
		return
	}
	j.Title = u.Title.Or(j.Title)
	if at, err := time.Parse(time.RFC3339Nano, u.UpdatedAt.Or("")); err == nil {
		j.UpdatedAt = at
	}
	j.State = cmp.Or(protocol.TaskState(obj.State), j.State)
	j.SessionID = cmp.Or(obj.RuntimeID, j.SessionID)
	d.indexProjectTask(j)
}

func (s *State) ProjectSessions(projectID string) []protocol.Task {
	d := &s.data
	projects := make(map[string]string, len(d.projects))
	for _, p := range d.projects {
		projects[p.ID] = p.Name
	}
	var out []protocol.Task
	for id, j := range d.projectRoots {
		if projectID != "" && j.ProjectID != projectID {
			continue
		}
		sid := s.publicID("task", id)
		obj := d.objects[sid]
		if obj.ReadOnly || obj.ParentID != "" || obj.RootID != "" && obj.RootID != sid {
			continue
		}
		if e := d.extra[id]; e != nil && e.missing {
			continue
		}
		j.Project = cmp.Or(projects[j.ProjectID], j.Project)
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b protocol.Task) int {
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return out
}

func (s *State) IsProjectChild(j protocol.Task) bool {
	if userTaskRoot(j) || j.ChatID != "" {
		return false
	}
	id := s.publicID("task", j.ID)
	obj := s.data.objects[id]
	if obj.ReadOnly || s.readOnlySession(obj.RootID) {
		return false
	}
	if j.WorkflowID != "" {
		if w, ok := s.Run(j.WorkflowID); ok {
			return !s.WorkflowReadOnly(w)
		}
		return !s.readOnlySession(s.publicID("workflow", j.WorkflowID))
	}
	parent := cmp.Or(obj.ParentID, j.ParentSessionID)
	return parent != "" && !s.readOnlySession(parent)
}
