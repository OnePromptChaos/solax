package remote

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	workspaceFilesIndexLimit = 2000
	workspaceFilesQueryLimit = 100
	maxWorkspaceFileRoots    = 16
	maxWorkspaceFileQueries  = 32
)

var (
	workspaceFilesTTL       = 30 * time.Second
	workspaceFilesDebounce  = 150 * time.Millisecond
	workspaceFilesErrorHold = 2 * time.Second
	workspaceFilesNow       = time.Now
)

type workspaceRootKey struct {
	machineID string
	root      string
}

type workspaceQueryKey struct {
	machineID string
	root      string
	query     string
}

type workspaceRootCache struct {
	entries   []protocol.WorkspaceFileEntry
	truncated bool
	fetchedAt time.Time
	loading   bool
	errText   string
	failedAt  time.Time
	used      uint64
}

type workspaceQueryCache struct {
	entries   []protocol.WorkspaceFileEntry
	fetchedAt time.Time
	loading   bool
	pending   bool
	errText   string
	failedAt  time.Time
	timer     *time.Timer
	used      uint64
}

func (d *data) stopWorkspaceFileTimers() {
	for _, q := range d.workspaceFileQueries {
		if q.timer != nil {
			q.timer.Stop()
			q.timer = nil
		}
		q.pending = false
	}
}

func (s *State) InvalidateWorkspaceFiles(machineID, root string) {
	machineID = strings.TrimSpace(machineID)
	root = strings.TrimSpace(root)
	d := &s.data
	if machineID == "" && root == "" {
		d.stopWorkspaceFileTimers()
		clear(d.workspaceFileRoots)
		clear(d.workspaceFileQueries)
		s.notifyFiles()
		return
	}
	rk := workspaceRootKey{machineID: machineID, root: root}
	delete(d.workspaceFileRoots, rk)
	for qk, q := range d.workspaceFileQueries {
		if qk.machineID == machineID && qk.root == root {
			if q.timer != nil {
				q.timer.Stop()
				q.timer = nil
			}
			delete(d.workspaceFileQueries, qk)
		}
	}
	s.notifyFiles()
}

func (s *State) WorkspaceFiles(machineID, root, query string) (entries []protocol.WorkspaceFileEntry, loading bool, errText string) {
	machineID = strings.TrimSpace(machineID)
	root = strings.TrimSpace(root)
	query = strings.TrimSpace(query)
	if machineID == "" || root == "" {
		return nil, false, ""
	}
	if s.client == nil {
		return nil, false, ErrNoClient.Error()
	}

	now := workspaceFilesNow()
	d := &s.data
	rk := workspaceRootKey{machineID: machineID, root: root}
	rc := d.workspaceFileRoots[rk]
	if rc == nil {
		rc = &workspaceRootCache{}
		d.workspaceFileRoots[rk] = rc
		s.evictWorkspaceFileRoots(rk)
	}
	d.tick++
	rc.used = d.tick

	rootFresh := !rc.fetchedAt.IsZero() && now.Sub(rc.fetchedAt) < workspaceFilesTTL
	if !rootFresh {
		if rc.loading {
			return rc.entries, true, ""
		}
		if !rc.failedAt.IsZero() && now.Sub(rc.failedAt) < workspaceFilesErrorHold {
			return rc.entries, false, rc.errText
		}
		s.fetchWorkspaceRoot(rk, rc)
		return rc.entries, true, ""
	}

	if !rc.truncated || query == "" {
		return rc.entries, false, ""
	}

	qk := workspaceQueryKey{machineID: machineID, root: root, query: query}
	qc := d.workspaceFileQueries[qk]
	if qc == nil {
		qc = &workspaceQueryCache{}
		d.workspaceFileQueries[qk] = qc
		s.evictWorkspaceFileQueries(qk)
	}
	d.tick++
	qc.used = d.tick

	if !qc.fetchedAt.IsZero() && now.Sub(qc.fetchedAt) < workspaceFilesTTL {
		return qc.entries, false, ""
	}
	if qc.loading || qc.pending {
		return rc.entries, true, ""
	}
	if !qc.failedAt.IsZero() && now.Sub(qc.failedAt) < workspaceFilesErrorHold {
		return rc.entries, false, qc.errText
	}

	s.scheduleWorkspaceQuery(qk, qc)
	return rc.entries, true, ""
}

func (s *State) fetchWorkspaceRoot(rk workspaceRootKey, rc *workspaceRootCache) {
	rc.loading = true
	rc.errText = ""
	rc.failedAt = time.Time{}
	req := protocol.WorkspaceFilesRequest{
		Path:        rk.root,
		Limit:       workspaceFilesIndexLimit,
		IncludeDirs: true,
	}
	s.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineWorkspaceFiles(ctx, rk.machineID, req)
		if err != nil {
			return nil, err
		}
		return func() {
			if s.data.workspaceFileRoots[rk] != rc {
				return
			}
			rc.entries = slices.Clone(res.Entries)
			rc.truncated = res.Truncated
			rc.fetchedAt = workspaceFilesNow()
			rc.loading = false
			rc.errText = ""
			rc.failedAt = time.Time{}
			s.clearWorkspaceQueriesForRoot(rk)
		}, nil
	}, func(err error) {
		if errors.Is(err, ErrStale) || s.data.workspaceFileRoots[rk] != rc {
			return
		}
		if err != nil {
			rc.loading = false
			rc.errText = err.Error()
			rc.failedAt = workspaceFilesNow()
		}
		s.notifyFiles()
	})
}

func (s *State) scheduleWorkspaceQuery(qk workspaceQueryKey, qc *workspaceQueryCache) {
	d := &s.data
	for otherKey, other := range d.workspaceFileQueries {
		if otherKey.machineID == qk.machineID && otherKey.root == qk.root && otherKey.query != qk.query && other.pending {
			if other.timer != nil {
				other.timer.Stop()
				other.timer = nil
			}
			other.pending = false
		}
	}
	if qc.timer != nil {
		qc.timer.Stop()
		qc.timer = nil
	}
	qc.pending = true
	qc.errText = ""
	qc.failedAt = time.Time{}
	connID := s.conn.ID
	qc.timer = time.AfterFunc(workspaceFilesDebounce, func() {
		s.on(connID, func() {
			if s.data.workspaceFileQueries[qk] != qc || !qc.pending {
				return
			}
			qc.timer = nil
			qc.pending = false
			if s.client == nil {
				qc.errText = ErrNoClient.Error()
				qc.failedAt = workspaceFilesNow()
				s.notifyFiles()
				return
			}
			s.fetchWorkspaceQuery(qk, qc)
		})
	})
}

func (s *State) fetchWorkspaceQuery(qk workspaceQueryKey, qc *workspaceQueryCache) {
	if qc.loading {
		return
	}
	qc.loading = true
	qc.errText = ""
	qc.failedAt = time.Time{}
	req := protocol.WorkspaceFilesRequest{
		Path:        qk.root,
		Query:       qk.query,
		Limit:       workspaceFilesQueryLimit,
		IncludeDirs: true,
	}
	s.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineWorkspaceFiles(ctx, qk.machineID, req)
		if err != nil {
			return nil, err
		}
		return func() {
			if s.data.workspaceFileQueries[qk] != qc {
				return
			}
			qc.entries = slices.Clone(res.Entries)
			qc.fetchedAt = workspaceFilesNow()
			qc.loading = false
			qc.errText = ""
			qc.failedAt = time.Time{}
		}, nil
	}, func(err error) {
		if errors.Is(err, ErrStale) || s.data.workspaceFileQueries[qk] != qc {
			return
		}
		if err != nil {
			qc.loading = false
			qc.errText = err.Error()
			qc.failedAt = workspaceFilesNow()
		}
		s.notifyFiles()
	})
}

func (s *State) clearWorkspaceQueriesForRoot(rk workspaceRootKey) {
	for qk, q := range s.data.workspaceFileQueries {
		if qk.machineID == rk.machineID && qk.root == rk.root {
			if q.timer != nil {
				q.timer.Stop()
				q.timer = nil
			}
			delete(s.data.workspaceFileQueries, qk)
		}
	}
}

func (s *State) evictWorkspaceFileRoots(keep workspaceRootKey) {
	roots := s.data.workspaceFileRoots
	if len(roots) <= maxWorkspaceFileRoots {
		return
	}
	var victim workspaceRootKey
	var oldest uint64
	found := false
	for k, rc := range roots {
		if k == keep || rc.loading {
			continue
		}
		if !found || rc.used < oldest {
			victim, oldest, found = k, rc.used, true
		}
	}
	if found {
		delete(roots, victim)
		s.clearWorkspaceQueriesForRoot(victim)
	}
}

func (s *State) evictWorkspaceFileQueries(keep workspaceQueryKey) {
	queries := s.data.workspaceFileQueries
	if len(queries) <= maxWorkspaceFileQueries {
		return
	}
	var victim workspaceQueryKey
	var oldest uint64
	found := false
	for k, qc := range queries {
		if k == keep || qc.loading || qc.pending {
			continue
		}
		if !found || qc.used < oldest {
			victim, oldest, found = k, qc.used, true
		}
	}
	if found {
		if q := queries[victim]; q != nil && q.timer != nil {
			q.timer.Stop()
		}
		delete(queries, victim)
	}
}
