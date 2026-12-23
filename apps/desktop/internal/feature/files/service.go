package files

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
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

type Page struct {
	rem           *remote.State
	open          func(loc string)
	openTab       func(loc string)
	openPanel     func(loc string)
	activeProject func() (protocol.Project, bool)

	// Explorer & Changes shared scope.
	machineID      string
	root           string
	pinned         bool
	showHidden     *ui.Signal[bool]
	compactFolders *ui.Signal[bool]
	filterOpen     *ui.Signal[bool]
	filterQuery    *ui.Signal[string]

	// Viewer & Diff display preferences.
	wrapLines     *ui.Signal[bool]
	mdPreview     *ui.Signal[bool]
	vimMode       *ui.Signal[bool]
	diffMode      *ui.Signal[string]
	diffSideOpen  *ui.Signal[bool]
	diffSidePick  *ui.Signal[string]
	diffSideRatio *ui.Signal[float32]

	// Native code viewer host, jump list, and Vim normal-mode handlers.
	editors     *CodeViewHost
	jumps       *JumpStack
	jumpSeq     *ui.Signal[uint64]
	vimHandlers map[string]*vimBinding
	paneCtx     map[string]paneTarget

	// Caches & request generations (mutated on main UI thread).
	expanded  map[string]bool
	dirCache  map[dirKey]dirState
	dirReq    map[dirKey]uint64
	gitCache  map[dirKey]gitStatusState
	gitReq    map[dirKey]uint64
	fileCache map[fileKey]fileDocState
	fileReq   map[fileKey]uint64
	diffCache map[diffKey]diffDocState
	diffReq   map[diffKey]uint64
	slowTimer map[string]func()

	rev *ui.Signal[uint64]
}

func New(rem *remote.State, open, openTab func(loc string), activeProject func() (protocol.Project, bool)) *Page {
	p := &Page{
		rem:            rem,
		open:           open,
		openTab:        openTab,
		activeProject:  activeProject,
		showHidden:     ui.NewSignal(true),
		compactFolders: ui.NewSignal(true),
		filterOpen:     ui.NewSignal(false),
		filterQuery:    ui.NewSignal(""),
		wrapLines:      ui.NewSignal(false),
		mdPreview:      ui.NewSignal(true),
		vimMode:        ui.NewSignal(true),
		diffMode:       ui.NewSignal("unified"),
		diffSideOpen:   ui.NewSignal(false),
		diffSidePick:   ui.NewSignal(""),
		diffSideRatio:  ui.NewSignal(float32(0.5)),
		editors:        NewCodeViewHost(),
		jumps:          NewJumpStack(),
		jumpSeq:        ui.NewSignal(uint64(0)),
		vimHandlers:    map[string]*vimBinding{},
		paneCtx:        map[string]paneTarget{},
		expanded:       map[string]bool{},
		dirCache:       map[dirKey]dirState{},
		dirReq:         map[dirKey]uint64{},
		gitCache:       map[dirKey]gitStatusState{},
		gitReq:         map[dirKey]uint64{},
		fileCache:      map[fileKey]fileDocState{},
		fileReq:        map[fileKey]uint64{},
		diffCache:      map[diffKey]diffDocState{},
		diffReq:        map[diffKey]uint64{},
		slowTimer:      map[string]func(){},
		rev:            ui.NewSignal(uint64(0)),
	}
	p.jumps.OnChange = p.bump
	return p
}

type paneTarget struct {
	machineID string
	filePath  string
	inPanel   bool
}

type vimBinding struct {
	st *editor.State
	h  *VimHandler
}

func (p *Page) Reset() {
	for k, stop := range p.slowTimer {
		if stop != nil {
			stop()
		}
		delete(p.slowTimer, k)
	}
	p.machineID = ""
	p.root = ""
	p.pinned = false
	p.filterQuery.Set("")
	p.filterOpen.Set(false)
	p.diffSideOpen.Set(false)
	p.diffSidePick.Set("")
	p.diffSideRatio.Set(0.5)
	p.editors.Reset()
	p.jumps.Clear()
	clear(p.vimHandlers)
	clear(p.paneCtx)
	clear(p.expanded)
	clear(p.dirCache)
	clear(p.dirReq)
	clear(p.gitCache)
	clear(p.gitReq)
	clear(p.fileCache)
	clear(p.fileReq)
	clear(p.diffCache)
	clear(p.diffReq)
	p.bump()
}

func (p *Page) bump() {
	p.rev.Update(func(n uint64) uint64 { return n + 1 })
}

func (p *Page) Scope() (machineID, root string) {
	return p.machineID, p.root
}

func (p *Page) ChangeCount() int {
	_ = p.rev.Get()
	if p.machineID == "" || p.root == "" {
		return 0
	}
	st := p.gitCache[dirKey{machineID: p.machineID, path: p.root}]
	if !st.result.IsRepo {
		return 0
	}
	return len(st.result.Changes)
}

func (p *Page) machine(id string) (protocol.Machine, bool) {
	for _, m := range p.rem.Machines() {
		if m.ID == id {
			return m, true
		}
	}
	return protocol.Machine{}, false
}

func (p *Page) approvedMachines() []protocol.Machine {
	var out []protocol.Machine
	for _, m := range p.rem.Machines() {
		if m.State == protocol.MachineApproved {
			out = append(out, m)
		}
	}
	return out
}

func (p *Page) defaultScope() (machineID, root string) {
	if p.activeProject != nil {
		if pr, ok := p.activeProject(); ok && pr.MachineID != "" {
			return pr.MachineID, cleanRemotePath(pr.Path)
		}
	}
	if projects := p.rem.Projects(); len(projects) > 0 {
		for _, pr := range projects {
			if pr.Online && pr.MachineID != "" {
				return pr.MachineID, cleanRemotePath(pr.Path)
			}
		}
		if projects[0].MachineID != "" {
			return projects[0].MachineID, cleanRemotePath(projects[0].Path)
		}
	}
	machines := p.approvedMachines()
	for _, m := range machines {
		if m.Online {
			return m.ID, "~"
		}
	}
	if len(machines) > 0 {
		return machines[0].ID, "~"
	}
	return "", ""
}

// resolveScope ensures the explorer has a valid (machineID, root) scope,
// honoring explicit route overrides first, then user-pinned scope, then the
// currently active project/session.
func (p *Page) resolveScope(routeMachine, routeRoot string) {
	if routeMachine != "" && routeRoot != "" {
		routeRoot = cleanRemotePath(routeRoot)
		if p.machineID != routeMachine || p.root != routeRoot {
			p.setScope(routeMachine, routeRoot, true)
		}
		return
	}
	if !p.pinned {
		m, r := p.defaultScope()
		if m != "" && r != "" && (p.machineID != m || p.root != r) {
			p.setScope(m, r, false)
			return
		}
	}
	if p.machineID == "" || p.root == "" {
		m, r := p.defaultScope()
		if m != "" && r != "" {
			p.setScope(m, r, false)
		}
	}
}

func (p *Page) setScope(machineID, root string, pinned bool) {
	root = cleanRemotePath(root)
	changed := p.machineID != machineID || p.root != root
	p.machineID = machineID
	p.root = root
	p.pinned = pinned
	if changed {
		clear(p.expanded)
		p.filterQuery.Set("")
		p.bump()
	}
	if machineID != "" && root != "" {
		p.ensureDirLoaded(machineID, root, false)
		p.ensureGitStatus(machineID, root, false)
	}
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
	p.dirReq[key]++
	reqID := p.dirReq[key]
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
	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		list, err := c.MachineDirectories(ctx, machineID, protocol.DirectoryRequest{
			Path: path, IncludeFiles: true, Limit: dirPageLimit, Offset: offset,
		})
		return func() {
			if p.dirReq[key] != reqID {
				return
			}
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
		}, err
	}, func(err error) {
		if p.dirReq[key] != reqID {
			return
		}
		next := p.dirCache[key]
		next.loading = false
		next.status = mapRemoteStatus(err)
		next.errText = statusText(next.status)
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
	p.gitReq[key]++
	reqID := p.gitReq[key]
	cur.loading = true
	cur.status = statusLoading
	cur.errText = ""
	p.gitCache[key] = cur
	p.bump()

	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineGitStatus(ctx, machineID, protocol.GitStatusRequest{Path: path})
		return func() {
			if p.gitReq[key] != reqID {
				return
			}
			p.gitCache[key] = gitStatusState{
				result: res, loading: false, loaded: true, status: statusReady,
			}
			p.bump()
		}, err
	}, func(err error) {
		if p.gitReq[key] != reqID {
			return
		}
		next := p.gitCache[key]
		next.loading = false
		next.status = mapRemoteStatus(err)
		next.errText = statusText(next.status)
		p.gitCache[key] = next
		p.bump()
	})
}

func (p *Page) ensureFileLoaded(machineID, path string, force bool) {
	path = cleanRemotePath(path)
	key := fileKey{machineID: machineID, path: path}
	cur := p.fileCache[key]
	if !force && (cur.loading || cur.loaded) {
		return
	}
	p.loadFile(machineID, path, false)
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
		offset = cur.result.NextOffset
		if offset > cur.result.Size {
			offset = cur.result.Size
		}
	}
	p.fileReq[key]++
	reqID := p.fileReq[key]
	if more {
		cur.more = true
	} else {
		cur.loading = true
		cur.status = statusLoading
		cur.errText = ""
	}
	p.fileCache[key] = cur
	p.bump()

	timerKey := "file:" + machineID + "\x00" + path
	p.armSlowTimer(timerKey, func() {
		if p.fileReq[key] == reqID && p.fileCache[key].loading {
			st := p.fileCache[key]
			st.status = statusSlow
			p.fileCache[key] = st
			p.bump()
		}
	})

	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineFile(ctx, machineID, protocol.FileReadRequest{Path: path, Offset: offset})
		return func() {
			if p.fileReq[key] != reqID {
				return
			}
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
		}, err
	}, func(err error) {
		if p.fileReq[key] != reqID {
			return
		}
		p.clearSlowTimer(timerKey)
		next := p.fileCache[key]
		next.loading = false
		next.more = false
		next.status = mapRemoteStatus(err)
		next.errText = statusText(next.status)
		p.fileCache[key] = next
		p.bump()
	})
}

func (p *Page) ensureDiffLoaded(machineID, root, file string, staged, force bool) {
	root = cleanRemotePath(root)
	key := diffKey{machineID: machineID, root: root, file: file, staged: staged}
	cur := p.diffCache[key]
	if !force && (cur.loading || cur.loaded) {
		return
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
	p.diffReq[key]++
	reqID := p.diffReq[key]
	cur.loading = true
	cur.status = statusLoading
	cur.errText = ""
	p.diffCache[key] = cur
	p.bump()

	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		res, err := c.MachineGitDiff(ctx, machineID, protocol.GitDiffRequest{Path: root, File: file, Staged: staged})
		return func() {
			if p.diffReq[key] != reqID {
				return
			}
			p.diffCache[key] = diffDocState{
				result: res, loading: false, loaded: true, status: statusReady,
			}
			p.bump()
		}, err
	}, func(err error) {
		if p.diffReq[key] != reqID {
			return
		}
		next := p.diffCache[key]
		next.loading = false
		next.status = mapRemoteStatus(err)
		next.errText = statusText(next.status)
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

func (p *Page) revealFolder(machineID, folder string) {
	folder = cleanRemotePath(folder)
	p.setScope(machineID, folder, true)
	if p.open != nil {
		p.open(route.FilesAt(machineID, folder))
	}
}

func (p *Page) SetOpenPanel(fn func(loc string)) {
	p.openPanel = fn
}

func (p *Page) openFile(machineID, path string) {
	if p.openTab != nil {
		p.openTab(route.FileTab(machineID, cleanRemotePath(path)))
	}
}

func (p *Page) openFileInPanel(machineID, path string) {
	if p.openPanel != nil {
		p.openPanel(route.FileTab(machineID, cleanRemotePath(path)))
	}
}

func (p *Page) openFileAt(machineID, path string, line, col int, inPanel bool) {
	loc := route.FileTabAt(machineID, cleanRemotePath(path), line, col)
	p.jumpSeq.Update(func(n uint64) uint64 { return n + 1 })
	if inPanel && p.openPanel != nil {
		p.openPanel(loc)
		return
	}
	if p.openTab != nil {
		p.openTab(loc)
	}
}

func (p *Page) currentJumpLocation(paneKey string) JumpLocation {
	ctx := p.paneCtx[paneKey]
	line, col, ok := p.editors.CursorLocation(paneKey)
	if !ok {
		line, col = 1, 1
	}
	return JumpLocation{
		MachineID: ctx.machineID,
		Path:      ctx.filePath,
		Line:      line,
		Col:       col,
		InPanel:   ctx.inPanel,
	}
}

func (p *Page) jumpTo(fromPane string, target JumpLocation) {
	if cur := p.currentJumpLocation(fromPane); cur.MachineID != "" && cur.Path != "" {
		p.jumps.Push(cur)
	}
	p.openFileAt(target.MachineID, target.Path, target.Line, target.Col, target.InPanel)
}

func (p *Page) jumpBack(paneKey string) {
	dst, ok := p.jumps.Back(p.currentJumpLocation(paneKey))
	if !ok {
		return
	}
	p.openFileAt(dst.MachineID, dst.Path, dst.Line, dst.Col, dst.InPanel)
}

func (p *Page) jumpForward(paneKey string) {
	dst, ok := p.jumps.Forward(p.currentJumpLocation(paneKey))
	if !ok {
		return
	}
	p.openFileAt(dst.MachineID, dst.Path, dst.Line, dst.Col, dst.InPanel)
}

func (p *Page) setPaneContext(paneKey, machineID, filePath string, inPanel bool) {
	p.paneCtx[paneKey] = paneTarget{
		machineID: machineID,
		filePath:  cleanRemotePath(filePath),
		inPanel:   inPanel,
	}
}

func (p *Page) vimInputHandler(paneKey string) func(editor.InputEvent) bool {
	return func(ev editor.InputEvent) bool {
		if !p.vimMode.Peek() {
			return false
		}
		st := p.editors.State(paneKey)
		if st == nil {
			return false
		}
		b := p.vimHandlers[paneKey]
		if b == nil || b.st != st {
			b = &vimBinding{
				st: st,
				h: NewVimHandler(st, VimActions{
					OnJumpBack:    func() { p.jumpBack(paneKey) },
					OnJumpForward: func() { p.jumpForward(paneKey) },
				}),
			}
			p.vimHandlers[paneKey] = b
		}
		return b.h.Handle(ev)
	}
}

func (p *Page) openDiff(machineID, root, file string, staged bool) {
	if p.openTab != nil {
		p.openTab(route.DiffTab(machineID, cleanRemotePath(root), file, staged))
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

func (p *Page) gitChangeForFile(machineID, filePath string) (root, rel string, staged, ok bool) {
	filePath = cleanRemotePath(filePath)
	for key, st := range p.gitCache {
		if key.machineID != machineID || !st.result.IsRepo || st.result.Root == "" {
			continue
		}
		var repoRel string
		if r, within := relativeRemotePath(st.result.Root, filePath); within && r != "" {
			repoRel = r
		} else if r, within := relativeRemotePath(key.path, filePath); within && r != "" {
			repoRel = st.result.Prefix + r
		}
		if repoRel != "" {
			for _, ch := range st.result.Changes {
				if ch.Path == repoRel {
					return st.result.Root, repoRel, ch.Staged, true
				}
			}
		}
	}
	return "", "", false, false
}

func gitStatusLabel(code string) string {
	switch code {
	case "?":
		return "U"
	default:
		return strings.ToUpper(code)
	}
}
