package files

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const dirPageLimit = 500

type remoteStatus string

const (
	statusReady    remoteStatus = "ready"
	statusLoading  remoteStatus = "loading"
	statusSlow     remoteStatus = "slow"
	statusOffline  remoteStatus = "offline"
	statusDenied   remoteStatus = "permission_denied"
	statusNotFound remoteStatus = "not_found"
)

type dirKey struct {
	machineID string
	path      string
}

type fileKey struct {
	machineID string
	path      string
}

type diffKey struct {
	machineID string
	root      string
	file      string
	staged    bool
}

type gitStatusState struct {
	result  protocol.GitStatusResult
	loading bool
	loaded  bool
	status  remoteStatus
	errText string
}

type fileDocState struct {
	result  protocol.FileReadResult
	content string
	loading bool
	more    bool
	loaded  bool
	status  remoteStatus
	errText string
}

type diffDocState struct {
	result  protocol.GitDiffResult
	loading bool
	loaded  bool
	status  remoteStatus
	errText string
}

func fetchMachine[K comparable, R any](
	p *Page,
	reqs map[K]uint64,
	key K,
	call func(context.Context, *client.Client) (R, error),
	onOK func(R),
	onErr func(remoteStatus),
) uint64 {
	reqs[key]++
	reqID := reqs[key]
	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := call(ctx, c)
		return func() {
			if reqs[key] != reqID {
				return
			}
			onOK(res)
		}, err
	}, func(err error) {
		if reqs[key] != reqID {
			return
		}
		onErr(mapRemoteStatus(err))
	})
	return reqID
}

func (p *Page) ensureDirLoaded(machineID, path string, force bool) {
	path = cleanRemotePath(path)
	key := dirKey{machineID: machineID, path: path}
	cur := p.dirCache[key]
	if !force && (cur.loading || cur.loaded) {
		return
	}
	p.loadDir(machineID, path, false)
}

func (p *Page) loadDir(machineID, path string, more bool) {
	path = cleanRemotePath(path)
	key := dirKey{machineID: machineID, path: path}
	cur := p.dirCache[key]
	m, ok := p.machine(machineID)
	if !ok {
		return
	}
	if !m.Online {
		cur.loading = false
		cur.status = statusOffline
		cur.errText = locales.ProjectFilesOfflineCache()
		p.dirCache[key] = cur
		p.bump()
		return
	}
	cur.loading = true
	if !more {
		cur.status = statusLoading
		cur.errText = ""
	}
	p.dirCache[key] = cur
	p.bump()

	offset := 0
	if more {
		offset = len(cur.entries)
	}
	fetchMachine(p, p.dirReq, key, func(ctx context.Context, c *client.Client) (protocol.DirectoryList, error) {
		return c.MachineDirectories(ctx, machineID, protocol.DirectoryRequest{
			Path: path, IncludeFiles: true, Limit: dirPageLimit, Offset: offset,
		})
	}, func(list protocol.DirectoryList) {
		next := p.dirCache[key]
		if more {
			next.entries = append(next.entries, list.Entries...)
		} else {
			next.entries = slices.Clone(list.Entries)
		}
		next.hasMore = list.HasMore
		next.loading = false
		next.loaded = true
		next.status = statusReady
		next.errText = ""
		p.dirCache[key] = next
		p.bump()
	}, func(st remoteStatus) {
		next := p.dirCache[key]
		next.loading = false
		next.status = st
		next.errText = statusText(st)
		p.dirCache[key] = next
		p.bump()
	})
}

func (p *Page) toggleDir(machineID, path string) {
	path = cleanRemotePath(path)
	if p.expanded[path] {
		delete(p.expanded, path)
		p.bump()
		return
	}
	p.expanded[path] = true
	p.bump()
	p.ensureDirLoaded(machineID, path, false)
}

func (p *Page) collapseAll() {
	if len(p.expanded) == 0 {
		return
	}
	clear(p.expanded)
	p.bump()
}

func (p *Page) refreshExplorer() {
	if p.machineID == "" || p.root == "" {
		return
	}
	p.loadDir(p.machineID, p.root, false)
	for dir := range p.expanded {
		p.loadDir(p.machineID, dir, false)
	}
	p.loadGitStatus(p.machineID, p.root)
}

func (p *Page) ensureGitStatus(machineID, path string, force bool) {
	path = cleanRemotePath(path)
	key := dirKey{machineID: machineID, path: path}
	cur := p.gitCache[key]
	if !force && (cur.loading || cur.loaded) {
		return
	}
	p.loadGitStatus(machineID, path)
}

func (p *Page) loadGitStatus(machineID, path string) {
	path = cleanRemotePath(path)
	key := dirKey{machineID: machineID, path: path}
	cur := p.gitCache[key]
	m, ok := p.machine(machineID)
	if !ok {
		return
	}
	if !m.Online {
		cur.loading = false
		cur.status = statusOffline
		cur.errText = locales.ProjectFilesOfflineCache()
		p.gitCache[key] = cur
		p.bump()
		return
	}
	cur.loading = true
	cur.status = statusLoading
	cur.errText = ""
	p.gitCache[key] = cur
	p.bump()

	fetchMachine(p, p.gitReq, key, func(ctx context.Context, c *client.Client) (protocol.GitStatusResult, error) {
		return c.MachineGitStatus(ctx, machineID, protocol.GitStatusRequest{Path: path})
	}, func(res protocol.GitStatusResult) {
		p.gitCache[key] = gitStatusState{
			result: res, loading: false, loaded: true, status: statusReady,
		}
		p.bump()
	}, func(st remoteStatus) {
		next := p.gitCache[key]
		next.loading = false
		next.status = st
		next.errText = statusText(st)
		p.gitCache[key] = next
		p.bump()
	})
}

func (p *Page) ensureFileLoaded(machineID, path string, force bool) {
	path = cleanRemotePath(path)
	key := fileKey{machineID: machineID, path: path}
	cur := p.fileCache[key]
	if !force {
		if cur.loading {
			return
		}
		if cur.loaded && cur.status != statusOffline {
			if cur.result.Kind == "text" && !cur.result.TooLarge {
				if d := p.diagCache[key]; !d.loaded && !d.loading {
					p.fetchDiagnostics(machineID, path)
				}
			}
			return
		}
		if cur.status == statusOffline {
			if m, ok := p.machine(machineID); !ok || !m.Online {
				return
			}
		}
	}
	p.loadFile(machineID, path, false)
}

func (p *Page) refreshCachedFile(machineID, path string) {
	path = cleanRemotePath(path)
	key := fileKey{machineID: machineID, path: path}
	cur := p.fileCache[key]
	if cur.loaded && !cur.loading {
		if m, ok := p.machine(machineID); ok && m.Online {
			p.loadFile(machineID, path, false)
		}
	}
}

func (p *Page) loadFile(machineID, path string, more bool) {
	path = cleanRemotePath(path)
	key := fileKey{machineID: machineID, path: path}
	cur := p.fileCache[key]
	m, ok := p.machine(machineID)
	if !ok {
		return
	}
	if !m.Online {
		cur.loading = false
		cur.more = false
		cur.status = statusOffline
		cur.errText = locales.ProjectFilesOfflineTitle()
		p.fileCache[key] = cur
		p.bump()
		return
	}
	var offset int64
	if more {
		if cur.more || cur.result.NextOffset <= 0 {
			return
		}
		offset = min(cur.result.NextOffset, cur.result.Size)
	}
	if more {
		cur.more = true
	} else {
		cur.loading = true
		if !cur.loaded {
			cur.status = statusLoading
		}
		cur.errText = ""
	}
	p.fileCache[key] = cur
	p.bump()

	timerKey := "file:" + machineID + "\x00" + path
	reqID := fetchMachine(p, p.fileReq, key, func(ctx context.Context, c *client.Client) (protocol.FileReadResult, error) {
		return c.MachineFile(ctx, machineID, protocol.FileReadRequest{Path: path, Offset: offset})
	}, func(res protocol.FileReadResult) {
		p.clearSlowTimer(timerKey)
		next := p.fileCache[key]
		if more && res.Kind == "text" {
			next.content += res.Content
		} else {
			next.content = res.Content
		}
		next.result = res
		next.loading = false
		next.more = false
		next.loaded = true
		next.status = statusReady
		next.errText = ""
		p.fileCache[key] = next
		p.bump()
		if res.Kind == "text" && !res.TooLarge {
			p.fetchDiagnostics(machineID, path)
		}
	}, func(st remoteStatus) {
		p.clearSlowTimer(timerKey)
		next := p.fileCache[key]
		next.loading = false
		next.more = false
		next.status = st
		next.errText = statusText(st)
		p.fileCache[key] = next
		p.bump()
	})

	p.armSlowTimer(timerKey, func() {
		if p.fileReq[key] == reqID && p.fileCache[key].loading {
			st := p.fileCache[key]
			st.status = statusSlow
			p.fileCache[key] = st
			p.bump()
		}
	})
}

func (p *Page) ensureDiffLoaded(machineID, root, file string, staged, force bool) {
	root = cleanRemotePath(root)
	key := diffKey{machineID: machineID, root: root, file: file, staged: staged}
	cur := p.diffCache[key]
	if !force {
		if cur.loading {
			return
		}
		if cur.loaded && cur.status != statusOffline {
			return
		}
		if cur.status == statusOffline {
			if m, ok := p.machine(machineID); !ok || !m.Online {
				return
			}
		}
	}
	p.loadDiff(machineID, root, file, staged)
}

func (p *Page) loadDiff(machineID, root, file string, staged bool) {
	root = cleanRemotePath(root)
	key := diffKey{machineID: machineID, root: root, file: file, staged: staged}
	cur := p.diffCache[key]
	m, ok := p.machine(machineID)
	if !ok {
		return
	}
	if !m.Online {
		cur.loading = false
		cur.status = statusOffline
		cur.errText = locales.ProjectFilesOfflineTitle()
		p.diffCache[key] = cur
		p.bump()
		return
	}
	cur.loading = true
	cur.status = statusLoading
	cur.errText = ""
	p.diffCache[key] = cur
	p.bump()

	fetchMachine(p, p.diffReq, key, func(ctx context.Context, c *client.Client) (protocol.GitDiffResult, error) {
		return c.MachineGitDiff(ctx, machineID, protocol.GitDiffRequest{Path: root, File: file, Staged: staged})
	}, func(res protocol.GitDiffResult) {
		p.diffCache[key] = diffDocState{
			result: res, loading: false, loaded: true, status: statusReady,
		}
		p.bump()
	}, func(st remoteStatus) {
		next := p.diffCache[key]
		next.loading = false
		next.status = st
		next.errText = statusText(st)
		p.diffCache[key] = next
		p.bump()
	})
}

func (p *Page) armSlowTimer(key string, fn func()) {
	p.clearSlowTimer(key)
	c := ui.Current()
	if c == nil {
		return
	}
	p.slowTimer[key] = c.After(3*time.Second, fn)
}

func (p *Page) clearSlowTimer(key string) {
	if stop := p.slowTimer[key]; stop != nil {
		stop()
		delete(p.slowTimer, key)
	}
}

func mapRemoteStatus(err error) remoteStatus {
	if err == nil {
		return statusReady
	}
	var httpErr *client.Error
	if errors.As(err, &httpErr) {
		switch httpErr.Status {
		case 400, 404:
			return statusNotFound
		case 403:
			return statusDenied
		case 503:
			return statusOffline
		}
	}
	if errors.Is(err, remote.ErrNoClient) || errors.Is(err, context.Canceled) {
		return statusOffline
	}
	return statusOffline
}

func statusText(st remoteStatus) string {
	switch st {
	case statusOffline:
		return locales.ProjectFilesOfflineCache()
	case statusSlow:
		return locales.ProjectFilesSlowTitle()
	case statusDenied:
		return locales.ProjectFilesPermission()
	case statusNotFound:
		return locales.ProjectFilesNotFound()
	default:
		return ""
	}
}
