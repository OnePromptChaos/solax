package work

import (
	"maps"
	"slices"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/pkg/protocol"
)

const recentSessionsSection = "recent_sessions"

type persistedRecentSessions struct {
	ByProject map[string]string `json:"byProject,omitempty"`
	Global    string            `json:"global,omitempty"`
}

type RecentSessions struct {
	rem     *remote.State
	store   *local.Store
	byProj  map[string]string
	global  string
	pending []string
}

func NewRecentSessions(rem *remote.State, store *local.Store) *RecentSessions {
	t := &RecentSessions{rem: rem, store: store, byProj: map[string]string{}}
	t.Reload()
	return t
}

func (t *RecentSessions) Reload() {
	clear(t.byProj)
	t.global = ""
	t.pending = nil
	if t.store == nil {
		return
	}
	var saved persistedRecentSessions
	t.store.ReadProfile(recentSessionsSection, &saved)
	for pid, tid := range saved.ByProject {
		if pid != "" && tid != "" {
			t.byProj[pid] = tid
		}
	}
	t.global = saved.Global
}

func (t *RecentSessions) Reset() {
	clear(t.byProj)
	t.global = ""
	t.pending = nil
	t.persist()
}

func (t *RecentSessions) persist() {
	if t.store == nil {
		return
	}
	var byProj map[string]string
	if len(t.byProj) > 0 {
		byProj = maps.Clone(t.byProj)
	}
	t.store.WriteProfile(recentSessionsSection, persistedRecentSessions{
		ByProject: byProj,
		Global:    t.global,
	})
}

func (t *RecentSessions) bufferPending(id string) {
	if id == "" {
		return
	}
	if i := slices.Index(t.pending, id); i >= 0 {
		t.pending = slices.Delete(t.pending, i, i+1)
	}
	t.pending = append(t.pending, id)
	if len(t.pending) > 32 {
		t.pending = t.pending[len(t.pending)-32:]
	}
}

func (t *RecentSessions) RecordTask(id string) {
	if id == "" {
		return
	}
	root, status := t.resolveRoot(id)
	if status == rootMissing {
		t.bufferPending(id)
		return
	}
	if status != rootReady {
		return
	}
	if t.setRecent(root, false) {
		t.persist()
	}
}

func (t *RecentSessions) Hydrate(taskIDs []string) {
	changed := false
	if len(t.pending) > 0 {
		pending := t.pending
		t.pending = nil
		for _, id := range pending {
			if root, status := t.resolveRoot(id); status == rootReady {
				if t.setRecent(root, false) {
					changed = true
				}
			}
		}
	}
	for i := len(taskIDs) - 1; i >= 0; i-- {
		id := taskIDs[i]
		if id == "" {
			continue
		}
		if root, status := t.resolveRoot(id); status == rootReady {
			if t.setRecent(root, true) {
				changed = true
			}
		}
	}
	if changed {
		t.persist()
	}
}

type rootResolveStatus uint8

const (
	rootInvalid rootResolveStatus = iota
	rootMissing
	rootReady
)

func (t *RecentSessions) resolveRoot(id string) (protocol.Task, rootResolveStatus) {
	cur, ok := t.rem.Task(id)
	if !ok {
		return protocol.Task{}, rootMissing
	}
	seen := map[string]bool{cur.ID: true}
	for cur.ParentSessionID != "" {
		parent, ok := t.rem.ParentTask(cur)
		if !ok {
			return protocol.Task{}, rootMissing
		}
		if seen[parent.ID] {
			return protocol.Task{}, rootInvalid
		}
		seen[parent.ID] = true
		cur = parent
	}
	if !t.promptableRoot(cur) {
		return protocol.Task{}, rootInvalid
	}
	return cur, rootReady
}

func (t *RecentSessions) setRecent(root protocol.Task, fillOnly bool) bool {
	changed := false
	if root.ProjectID != "" {
		if !fillOnly || t.Recent(root.ProjectID) == "" {
			if t.byProj[root.ProjectID] != root.ID {
				t.byProj[root.ProjectID] = root.ID
				changed = true
			}
		}
	}
	if !fillOnly || t.Recent("") == "" {
		if t.global != root.ID {
			t.global = root.ID
			changed = true
		}
	}
	return changed
}

func (t *RecentSessions) promptableRoot(j protocol.Task) bool {
	return j.ID != "" && j.ParentSessionID == "" && t.rem.TaskAccess(j).CanPrompt && j.State != protocol.TaskCancelled
}

func (t *RecentSessions) Recent(projectID string) string {
	id := t.global
	if projectID != "" {
		id = t.byProj[projectID]
	}
	if id == "" {
		return ""
	}
	if j, ok := t.rem.Task(id); ok && t.promptableRoot(j) {
		return id
	}
	return ""
}
