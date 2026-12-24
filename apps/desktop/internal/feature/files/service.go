package files

import (
	"context"
	"errors"
	"fmt"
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
	nextPane    uint64
	vimHandlers map[string]*vimBinding
	paneCtx     map[string]paneTarget
	paneSlots   map[string]string

	// LSP diagnostics cache, active picker modal, and transient notices.
	diagCache       map[fileKey]diagCacheEntry
	diagReq         map[fileKey]uint64
	diagRev         *ui.Signal[uint64]
	lspActionSeq    map[string]uint64
	lspHoverSeq     map[string]uint64
	lspPicker       *ui.Signal[lspPickerState]
	lspPickerQuery  *ui.Signal[string]
	lspPickerIndex  *ui.Signal[int]
	lspPickerReveal *ui.Signal[uint64]
	lspNotice       *ui.Signal[lspNoticeState]
	lspNoticeSeq    uint64

	// Code quote picker modal state.
	quoteHost         CodeQuoteHost
	quotePicker       *ui.Signal[codeQuotePickerState]
	quotePickerQuery  *ui.Signal[string]
	quotePickerIndex  *ui.Signal[int]
	quotePickerReveal *ui.Signal[uint64]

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
		editors:         NewCodeViewHost(),
		jumps:           NewJumpStack(),
		jumpSeq:         ui.NewSignal(uint64(0)),
		vimHandlers:     map[string]*vimBinding{},
		paneCtx:         map[string]paneTarget{},
		paneSlots:       map[string]string{},
		diagCache:       map[fileKey]diagCacheEntry{},
		diagReq:         map[fileKey]uint64{},
		diagRev:         ui.NewSignal(uint64(0)),
		lspActionSeq:    map[string]uint64{},
		lspHoverSeq:     map[string]uint64{},
		lspPicker:       ui.NewSignalFunc(lspPickerState{}, nil),
		lspPickerQuery:  ui.NewSignal(""),
		lspPickerIndex:  ui.NewSignal(0),
		lspPickerReveal:   ui.NewSignal(uint64(0)),
		lspNotice:         ui.NewSignal(lspNoticeState{}),
		quotePicker:       ui.NewSignalFunc(codeQuotePickerState{}, nil),
		quotePickerQuery:  ui.NewSignal(""),
		quotePickerIndex:  ui.NewSignal(0),
		quotePickerReveal: ui.NewSignal(uint64(0)),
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
	clear(p.paneSlots)
	clear(p.diagCache)
	clear(p.diagReq)
	clear(p.lspActionSeq)
	clear(p.lspHoverSeq)
	p.diagRev.Update(func(n uint64) uint64 { return n + 1 })
	p.lspPicker.Set(lspPickerState{})
	p.lspPickerQuery.Set("")
	p.lspPickerIndex.Set(0)
	p.lspNotice.Set(lspNoticeState{})
	p.quotePicker.Set(codeQuotePickerState{})
	p.quotePickerQuery.Set("")
	p.quotePickerIndex.Set(0)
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

func (p *Page) allocPaneKey(slot string) string {
	p.nextPane++
	return fmt.Sprintf("%s#%d", slot, p.nextPane)
}

func (p *Page) releasePane(paneKey string) {
	p.editors.Delete(paneKey)
	delete(p.vimHandlers, paneKey)
	delete(p.paneCtx, paneKey)
	delete(p.lspActionSeq, paneKey)
	delete(p.lspHoverSeq, paneKey)
	if cur := p.lspPicker.Peek(); cur.open && cur.paneKey == paneKey {
		p.lspPicker.Set(lspPickerState{seq: cur.seq})
	}
	if cur := p.lspNotice.Peek(); cur.message != "" && cur.paneKey == paneKey {
		p.lspNotice.Set(lspNoticeState{})
	}
	if cur := p.quotePicker.Peek(); cur.open && cur.paneKey == paneKey {
		p.quotePicker.Set(codeQuotePickerState{seq: cur.seq})
	}
	for slot, mapped := range p.paneSlots {
		if mapped == paneKey {
			delete(p.paneSlots, slot)
		}
	}
}

type machineSnap struct {
	id     string
	name   string
	online bool
}

type activeProjectSnap struct {
	id        string
	machineID string
	root      string
}

type scopeWatchSnap struct {
	routeMachine string
	routeRoot    string
	active       activeProjectSnap
	fallbackMach string
	fallbackRoot string
	fallbackOn   bool
	machinesSig  string
}

func (p *Page) approvedMachineSnaps() []machineSnap {
	machines := p.approvedMachines()
	out := make([]machineSnap, len(machines))
	for i, m := range machines {
		out[i] = machineSnap{id: m.ID, name: m.Name, online: m.Online}
	}
	return out
}

func (p *Page) approvedMachinesMemo(remRev *ui.Signal[uint64]) *ui.Memo[[]machineSnap] {
	return ui.NewMemoFunc(func() []machineSnap {
		_ = remRev.Get()
		return p.approvedMachineSnaps()
	}, slices.Equal)
}

func (p *Page) machineSnapMemo(remRev *ui.Signal[uint64], idFn func() string) *ui.Memo[machineSnap] {
	return ui.NewMemo(func() machineSnap {
		_ = remRev.Get()
		id := idFn()
		if id == "" {
			return machineSnap{}
		}
		m, ok := p.machine(id)
		if !ok {
			return machineSnap{id: id}
		}
		return machineSnap{id: m.ID, name: m.Name, online: m.Online}
	})
}

func (p *Page) activeProjectSnap() activeProjectSnap {
	if p.activeProject == nil {
		return activeProjectSnap{}
	}
	pr, ok := p.activeProject()
	if !ok || pr.MachineID == "" {
		return activeProjectSnap{}
	}
	return activeProjectSnap{
		id:        pr.ID,
		machineID: pr.MachineID,
		root:      cleanRemotePath(pr.Path),
	}
}

func (p *Page) activeProjectMemo(remRev *ui.Signal[uint64]) *ui.Memo[activeProjectSnap] {
	return ui.NewMemo(func() activeProjectSnap {
		_ = remRev.Get()
		return p.activeProjectSnap()
	})
}

func (p *Page) scopeWatchMemo(remRev *ui.Signal[uint64], r *ui.Route) *ui.Memo[scopeWatchSnap] {
	return ui.NewMemo(func() scopeWatchSnap {
		_ = remRev.Get()
		active := p.activeProjectSnap()
		fbMach, fbRoot := p.defaultScope()
		fbOn := false
		if m, ok := p.machine(fbMach); ok {
			fbOn = m.Online
		}
		var b strings.Builder
		for _, m := range p.approvedMachines() {
			b.WriteString(m.ID)
			if m.Online {
				b.WriteString(":1;")
			} else {
				b.WriteString(":0;")
			}
		}
		return scopeWatchSnap{
			routeMachine: r.Query("machine"),
			routeRoot:    r.Query("root"),
			active:       active,
			fallbackMach: fbMach,
			fallbackRoot: fbRoot,
			fallbackOn:   fbOn,
			machinesSig:  b.String(),
		}
	})
}

// resolveScope ensures the explorer has a valid (machineID, root) scope,
// honoring explicit route overrides first, then user-pinned scope, then the
// currently active project/session.
func (p *Page) resolveScope(routeMachine, routeRoot string) {
	if routeMachine != "" && routeRoot != "" {
		routeRoot = cleanRemotePath(routeRoot)
		if p.machineID != routeMachine || p.root != routeRoot {
			p.setScope(routeMachine, routeRoot, true)
		} else {
			p.retryOfflineScope()
		}
		return
	}
	if !p.pinned {
		if active := p.activeProjectSnap(); active.machineID != "" && active.root != "" {
			if p.machineID != active.machineID || p.root != active.root {
				p.setScope(active.machineID, active.root, false)
			} else {
				p.retryOfflineScope()
			}
			return
		}
		// Keep the current scope if its machine still exists so navigating to a
		// non-project route (such as a file outside any project) does not jump
		// the explorer to another project.
		if p.machineID != "" && p.root != "" {
			if _, ok := p.machine(p.machineID); ok {
				p.retryOfflineScope()
				return
			}
		}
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
			return
		}
	}
	p.retryOfflineScope()
}

func (p *Page) retryOfflineScope() {
	if p.machineID == "" || p.root == "" {
		return
	}
	m, ok := p.machine(p.machineID)
	if !ok || !m.Online {
		return
	}
	key := dirKey{machineID: p.machineID, path: p.root}
	if cur := p.dirCache[key]; !cur.loading && (!cur.loaded || cur.status == statusOffline) {
		p.loadDir(p.machineID, p.root, false)
	}
	if cur := p.gitCache[key]; !cur.loading && (!cur.loaded || cur.status == statusOffline) {
		p.loadGitStatus(p.machineID, p.root)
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
		if !cur.loaded {
			cur.status = statusLoading
		}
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
			if res.Kind == "text" && !res.TooLarge {
				p.fetchDiagnostics(machineID, path)
			}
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
	clean := cleanRemotePath(path)
	p.refreshCachedFile(machineID, clean)
	if p.openTab != nil {
		p.openTab(route.FileTab(machineID, clean))
	}
}

func (p *Page) openFileInPanel(machineID, path string) {
	clean := cleanRemotePath(path)
	p.refreshCachedFile(machineID, clean)
	if p.openPanel != nil {
		p.openPanel(route.FileTab(machineID, clean))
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
	key := paneKey
	ctx, ok := p.paneCtx[key]
	if !ok {
		if mapped, exists := p.paneSlots[paneKey]; exists {
			key = mapped
			ctx = p.paneCtx[key]
		}
	}
	line, col, ok := p.editors.CursorLocation(key)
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

func (p *Page) setPaneContext(paneKey, paneSlot, machineID, filePath string, inPanel bool) {
	p.paneCtx[paneKey] = paneTarget{
		machineID: machineID,
		filePath:  cleanRemotePath(filePath),
		inPanel:   inPanel,
	}
	if paneSlot != "" {
		if p.paneSlots == nil {
			p.paneSlots = map[string]string{}
		}
		p.paneSlots[paneSlot] = paneKey
	}
}

func (p *Page) codeInputHandler(paneKey string) func(editor.InputEvent) bool {
	return func(ev editor.InputEvent) bool {
		st := p.editors.State(paneKey)
		if st == nil {
			return false
		}
		// Standard IDE shortcuts work in both Vim and non-Vim modes.
		if ev.Kind == editor.InputKeyDown && st.Focused() && !st.PopupShown() {
			switch {
			case ev.Key == ui.KeyL && ev.Mods == ui.Cmd:
				if p.canAttachCodeQuote() {
					p.addCodeQuoteToActiveOrPick(paneKey)
					return true
				}
			case ev.Key == ui.KeyL && ev.Mods == ui.Cmd|ui.Shift:
				if p.canAttachCodeQuote() {
					p.openCodeQuotePicker(paneKey)
					return true
				}
			case ev.Key == ui.KeyF12 && ev.Mods == ui.Shift:
				p.requestReferences(paneKey, st.Cursor())
				return true
			case ev.Key == ui.KeyF12 && ev.Mods == ui.Cmd:
				p.requestImplementation(paneKey, st.Cursor())
				return true
			case ev.Key == ui.KeyO && ev.Mods == ui.Cmd|ui.Shift:
				p.requestSymbols(paneKey)
				return true
			}
		}
		if !p.vimMode.Peek() {
			return false
		}
		b := p.vimHandlers[paneKey]
		if b == nil || b.st != st {
			b = &vimBinding{
				st: st,
				h: NewVimHandler(st, VimActions{
					OnDefinition:     func(offset int) { p.requestDefinition(paneKey, offset) },
					OnReferences:     func(offset int) { p.requestReferences(paneKey, offset) },
					OnImplementation: func(offset int) { p.requestImplementation(paneKey, offset) },
					OnHover:          func(offset int) { p.requestHoverAt(paneKey, offset, true) },
					OnSymbols:        func() { p.requestSymbols(paneKey) },
					OnJumpBack:       func() { p.jumpBack(paneKey) },
					OnJumpForward:    func() { p.jumpForward(paneKey) },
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
