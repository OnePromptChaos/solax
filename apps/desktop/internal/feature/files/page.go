package files

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem           *remote.State
	open          func(loc string)
	openTab       func(loc string)
	openPanel     func(loc string)
	activeProject func() (protocol.Project, bool)

	machineID      string
	root           string
	pinned         bool
	showHidden     *ui.Signal[bool]
	compactFolders *ui.Signal[bool]
	filterOpen     *ui.Signal[bool]
	filterQuery    *ui.Signal[string]

	wrapLines     *ui.Signal[bool]
	mdPreview     *ui.Signal[bool]
	vimMode       *ui.Signal[bool]
	diffMode      *ui.Signal[string]
	diffSideOpen  *ui.Signal[bool]
	diffSidePick  *ui.Signal[string]
	diffSideRatio *ui.Signal[float32]

	editors     *CodeViewHost
	jumps       *JumpStack
	jumpSeq     *ui.Signal[uint64]
	nextPane    uint64
	vimHandlers map[string]*vimBinding
	paneCtx     map[string]paneTarget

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

	quoteHost         CodeQuoteHost
	quotePicker       *ui.Signal[codeQuotePickerState]
	quotePickerQuery  *ui.Signal[string]
	quotePickerIndex  *ui.Signal[int]
	quotePickerReveal *ui.Signal[uint64]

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
		rem:               rem,
		open:              open,
		openTab:           openTab,
		activeProject:     activeProject,
		showHidden:        ui.NewSignal(true),
		compactFolders:    ui.NewSignal(true),
		filterOpen:        ui.NewSignal(false),
		filterQuery:       ui.NewSignal(""),
		wrapLines:         ui.NewSignal(false),
		mdPreview:         ui.NewSignal(true),
		vimMode:           ui.NewSignal(true),
		diffMode:          ui.NewSignal("unified"),
		diffSideOpen:      ui.NewSignal(false),
		diffSidePick:      ui.NewSignal(""),
		diffSideRatio:     ui.NewSignal(float32(0.5)),
		editors:           NewCodeViewHost(),
		jumps:             NewJumpStack(),
		jumpSeq:           ui.NewSignal(uint64(0)),
		vimHandlers:       map[string]*vimBinding{},
		paneCtx:           map[string]paneTarget{},
		diagCache:         map[fileKey]diagCacheEntry{},
		diagReq:           map[fileKey]uint64{},
		diagRev:           ui.NewSignal(uint64(0)),
		lspActionSeq:      map[string]uint64{},
		lspHoverSeq:       map[string]uint64{},
		lspPicker:         ui.NewSignalFunc(lspPickerState{}, nil),
		lspPickerQuery:    ui.NewSignal(""),
		lspPickerIndex:    ui.NewSignal(0),
		lspPickerReveal:   ui.NewSignal(uint64(0)),
		lspNotice:         ui.NewSignal(lspNoticeState{}),
		quotePicker:       ui.NewSignalFunc(codeQuotePickerState{}, nil),
		quotePickerQuery:  ui.NewSignal(""),
		quotePickerIndex:  ui.NewSignal(0),
		quotePickerReveal: ui.NewSignal(uint64(0)),
		expanded:          map[string]bool{},
		dirCache:          map[dirKey]dirState{},
		dirReq:            map[dirKey]uint64{},
		gitCache:          map[dirKey]gitStatusState{},
		gitReq:            map[dirKey]uint64{},
		fileCache:         map[fileKey]fileDocState{},
		fileReq:           map[fileKey]uint64{},
		diffCache:         map[diffKey]diffDocState{},
		diffReq:           map[diffKey]uint64{},
		slowTimer:         map[string]func(){},
		rev:               ui.NewSignal(uint64(0)),
	}
	p.jumps.OnChange = p.bump
	return p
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
