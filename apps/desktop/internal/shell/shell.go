package shell

import (
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

const placeSection = "shell"

type Pane int

const (
	Main Pane = iota
	Detail
)

type RailGroup int

const (
	RailWork RailGroup = iota
	RailSetup
)

type Badge struct {
	Count int
	Dot   bool
	Mark  widget.Mark
}

type SidebarView struct {
	ID       string
	Group    RailGroup
	Action   string
	Path     string
	Icon     *ui.SVG
	Badge    func() Badge
	Subtitle func() string
	Actions  func()
	View     func(shown func(loc string) bool)
	Dock     func(shown func(loc string) bool)
	OnSelect func()
}

type Page func(r *ui.Route)

type Section func(shown func(loc string) bool)

type NavItem struct {
	Path   string
	Action string
	Icon   *ui.SVG
	Status func()
}

type page struct {
	pane    Pane
	pattern string
	view    Page
}

type placeKey struct {
	Location       string
	Detail         string
	EditorLocation string
}

type place struct {
	Location       string   `json:"location,omitempty"`
	Detail         string   `json:"detail,omitempty"`
	Tabs           []string `json:"tabs,omitempty"`
	EditorLocation string   `json:"editorLocation,omitempty"`
	EditorTabs     []string `json:"editorTabs,omitempty"`
}

type Shell struct {
	rem   *remote.State
	inb   *inbox.State
	store *local.Store

	win         *mygo.Window
	main        *ui.Signal[*ui.Router]
	tabs        *ui.Signal[[]string]
	editor      editorGroup
	activeGroup *ui.Signal[string]
	promoted    map[string]bool
	onNewTab    func()
	changeCount func() int
	gen         *ui.Signal[int]
	last        place
	errLoc      string
	banner      *ui.Signal[string]
	focused     bool

	panel panel

	look          look
	themeSig      *ui.Signal[string]
	appearanceSig *ui.Signal[string]
	fontSizeSig   *ui.Signal[int]
	sidebarWidth  *ui.Signal[float32]
	sidebarHidden *ui.Signal[bool]
	panelWidthSig *ui.Signal[float32]
	editorRatio   *ui.Signal[float32]
	activeView    *ui.Signal[string]
	lang          string
	langSig       *ui.Signal[string]

	pages    []page
	views    []SidebarView
	nav      []NavItem
	sections []Section
	overlays []func()
	handlers map[string]func()
	edges    []func(loc string)

	sendNote       func(loc, title, body string)
	setBadge       func(n int)
	badge          int
	openSettings   func(section string)
	toggleSettings func()
	closeSettings  func()
	settingsOpen   func() bool
}

func New(rem *remote.State, inb *inbox.State, store *local.Store) *Shell {
	l := loadLook(store)
	sh := &Shell{
		rem: rem, inb: inb, store: store, focused: true, badge: -1,
		main:          ui.NewSignal[*ui.Router](nil),
		tabs:          ui.NewSignalFunc([]string(nil), slices.Equal),
		editor:        newEditorGroup(),
		activeGroup:   ui.NewSignal(groupMain),
		promoted:      map[string]bool{},
		gen:           ui.NewSignal(0),
		banner:        ui.NewSignal(""),
		panel:         newPanel(),
		look:          l,
		themeSig:      ui.NewSignal(l.Theme),
		appearanceSig: ui.NewSignal(l.Appearance),
		fontSizeSig:   ui.NewSignal(l.FontSize),
		sidebarWidth:  ui.NewSignal(l.SidebarWidth),
		sidebarHidden: ui.NewSignal(l.SidebarHidden),
		panelWidthSig: ui.NewSignal(l.PanelWidth),
		editorRatio:   ui.NewSignal(l.EditorRatio),
		activeView:    ui.NewSignal(l.ActiveView),
		langSig:       ui.NewSignal(""),
		handlers:      map[string]func(){},
		sendNote:      func(string, string, string) {},
		setBadge:      func(int) {},
	}
	theme.Set(l.Theme)
	theme.SetFontSize(l.FontSize)
	sh.restore()
	sh.Handle("settings.open", func() {
		if sh.toggleSettings != nil {
			sh.toggleSettings()
			return
		}
		sh.Open(route.Settings)
	})
	sh.Handle("nav.home", func() { sh.Open(route.Home) })
	sh.Handle("sidebar.toggle", sh.toggleSidebar)
	sh.Handle("panel.toggle", sh.togglePanel)
	sh.Handle("tab.close", func() {
		if sh.activeGroup.Peek() == groupEditor {
			if loc := sh.EditorLocation(); loc != "" {
				sh.CloseTab(loc)
				return
			}
		}
		sh.CloseTab(sh.Location())
	})
	sh.Handle("theme.toggle", sh.toggleDark)
	sh.Handle("data.reload", sh.rem.Reload)
	sh.Handle("nav.back", func() {
		if sh.activeGroup.Peek() == groupEditor {
			if rt := sh.editor.router.Peek(); rt != nil && rt.CanGoBack() {
				rt.Back()
				return
			}
		}
		sh.main.Peek().Back()
	})
	sh.Handle("nav.forward", func() {
		if sh.activeGroup.Peek() == groupEditor {
			if rt := sh.editor.router.Peek(); rt != nil && rt.CanGoForward() {
				rt.Forward()
				return
			}
		}
		sh.main.Peek().Forward()
	})
	return sh
}

func newRouter(loc string) *ui.Router {
	r := ui.NewRouter(loc)
	r.Transition = ui.PageNone
	return r
}

func (sh *Shell) Add(pane Pane, pattern string, view Page) {
	sh.pages = append(sh.pages, page{pane: pane, pattern: pattern, view: view})
}

func (sh *Shell) AddSidebarView(v SidebarView) {
	sh.views = append(sh.views, v)
	if sh.activeView.Peek() == "" {
		sh.activeView.Set(v.ID)
	}
	if v.Action != "" {
		id, path := v.ID, v.Path
		sh.Handle(v.Action, func() {
			sh.ShowView(id)
			if path != "" {
				sh.Open(path)
			}
		})
	}
}

func (sh *Shell) SetDefaultView(id string) {
	if sh.look.ActiveView == "" {
		sh.activeView.Set(id)
	}
}

func (sh *Shell) ActiveView() string { return sh.activeView.Peek() }

func (sh *Shell) ShowView(id string) {
	v, ok := sh.lookupView(id)
	if !ok {
		return
	}
	changed := sh.activeView.Peek() != id
	sh.look.ActiveView = id
	sh.look.SidebarHidden = false
	sh.activeView.Set(id)
	sh.saveLook()
	if changed && v.OnSelect != nil {
		v.OnSelect()
	}
}

func (sh *Shell) togglePanel() {
	sh.panel.toggle(sh.defaultPanelTarget)
}

func (sh *Shell) defaultPanelTarget() string {
	if sh.hasPage(route.Files) {
		return route.Files
	}
	if id, _ := sh.quickTaskTarget(""); id != "" {
		return route.Task(id)
	}
	if ref, _ := sh.quickRunTarget(""); ref != "" {
		return route.Workflow(ref)
	}
	return ""
}

func (sh *Shell) hasPage(pattern string) bool {
	for _, p := range sh.pages {
		if p.pattern == pattern {
			return true
		}
	}
	return false
}

func (sh *Shell) SetChangeCount(fn func() int) { sh.changeCount = fn }

// SetSettingsHandler routes /settings navigations to a floating Settings modal
// instead of opening a workbench tab.
func (sh *Shell) SetSettingsHandler(open func(section string), toggle, closeFn func(), isOpen func() bool) {
	sh.openSettings = open
	sh.toggleSettings = toggle
	sh.closeSettings = closeFn
	sh.settingsOpen = isOpen
	if open != nil {
		sh.stripSettingsTabs()
	}
}

func (sh *Shell) stripSettingsTabs() {
	tabs := slices.DeleteFunc(slices.Clone(sh.tabs.Peek()), func(loc string) bool {
		return pathOf(loc) == route.Settings
	})
	if !slices.Equal(tabs, sh.tabs.Peek()) {
		sh.tabs.Set(tabs)
	}
	if rt := sh.main.Peek(); rt != nil && pathOf(ui.Untrack(rt.Location)) == route.Settings {
		next := route.Home
		if len(tabs) > 0 {
			next = tabs[len(tabs)-1]
		}
		rt.Replace(next)
	}
}

func (sh *Shell) TogglePanelRoute(loc string) {
	if cur, shown := sh.panel.peekLocation(); shown && pathOf(cur) == pathOf(loc) {
		sh.panel.close()
		return
	}
	sh.panel.open(loc)
}

func (sh *Shell) lookupView(id string) (SidebarView, bool) {
	for _, v := range sh.views {
		if v.ID == id {
			return v, true
		}
	}
	return SidebarView{}, false
}

func (sh *Shell) findView(id string) (SidebarView, bool) {
	if v, ok := sh.lookupView(id); ok {
		return v, true
	}
	if len(sh.views) > 0 {
		return sh.views[0], true
	}
	return SidebarView{}, false
}

func (sh *Shell) AddNav(n NavItem) {
	sh.nav = append(sh.nav, n)
	sh.Handle(n.Action, func() { sh.Open(n.Path) })
}

func (sh *Shell) AddSection(sec Section) { sh.sections = append(sh.sections, sec) }

func (sh *Shell) AddOverlay(view func()) { sh.overlays = append(sh.overlays, view) }

func (sh *Shell) Handle(id string, fn func()) { sh.handlers[id] = fn }

func (sh *Shell) Handles(id string) bool {
	_, ok := sh.handlers[id]
	return ok
}

func (sh *Shell) Run(id string) bool {
	fn, ok := sh.handlers[id]
	if !ok {
		return false
	}
	fn()
	return true
}

func (sh *Shell) OnRoute(fn func(loc string)) { sh.edges = append(sh.edges, fn) }

func (sh *Shell) OnNewTab(fn func()) { sh.onNewTab = fn }

func (sh *Shell) Open(loc string) {
	if pathOf(loc) == route.Settings && sh.openSettings != nil {
		sh.openSettings(route.SettingsSectionOf(loc))
		return
	}
	if sh.closeSettings != nil {
		sh.closeSettings()
	}
	if isEditorRoute(loc) {
		sh.openEditor(loc, false)
		return
	}
	if sh.paneOf(loc) == Detail {
		sh.panel.open(loc)
		return
	}
	sh.activeGroup.Set(groupMain)
	sh.main.Peek().Push(loc)
}

func (sh *Shell) OpenPanel(loc string) {
	if loc == "" {
		return
	}
	if !sh.canOpenInPanel(loc) {
		sh.Open(loc)
		return
	}
	if sh.closeSettings != nil {
		sh.closeSettings()
	}
	sh.panel.open(loc)
}

func (sh *Shell) Replace(loc string) {
	if pathOf(loc) == route.Settings && sh.openSettings != nil {
		sh.openSettings(route.SettingsSectionOf(loc))
		return
	}
	if sh.closeSettings != nil {
		sh.closeSettings()
	}
	if isEditorRoute(loc) {
		sh.openEditor(loc, true)
		return
	}
	if sh.paneOf(loc) == Detail {
		sh.panel.open(loc)
		return
	}
	sh.activeGroup.Set(groupMain)
	sh.main.Peek().Replace(loc)
}

func (sh *Shell) Location() string { return ui.Untrack(sh.main.Peek().Location) }

func (sh *Shell) LocationTracked() string {
	rt := sh.main.Get()
	if rt == nil {
		return ""
	}
	return rt.Location()
}

func (sh *Shell) Panel() (string, bool) { return sh.panel.peekLocation() }

func (sh *Shell) canOpenInPanel(loc string) bool {
	path := pathOf(loc)
	for _, p := range sh.pages {
		if p.pane == Detail && match(p.pattern, path) {
			return true
		}
	}
	return false
}

func (sh *Shell) paneOf(loc string) Pane {
	path := pathOf(loc)
	hasDetail := false
	for _, p := range sh.pages {
		if match(p.pattern, path) {
			if p.pane == Main {
				return Main
			}
			hasDetail = true
		}
	}
	if hasDetail {
		return Detail
	}
	return Main
}

func (sh *Shell) restore() {
	var p place
	sh.store.ReadProfile(placeSection, &p)
	clear(sh.promoted)

	var mainTabs, editorTabs []string
	addEditor := func(loc string) {
		if !isEditorRoute(loc) {
			return
		}
		if idx := slices.IndexFunc(editorTabs, func(t string) bool { return sameTab(t, loc) }); idx >= 0 {
			editorTabs[idx] = loc
			return
		}
		editorTabs = append(editorTabs, loc)
	}
	addMain := func(loc string) {
		path := pathOf(loc)
		if path == "" || path == route.Chat || path == route.Home || (sh.openSettings != nil && path == route.Settings) {
			return
		}
		if idx := slices.IndexFunc(mainTabs, func(t string) bool { return sameTab(t, loc) }); idx >= 0 {
			mainTabs[idx] = loc
			return
		}
		mainTabs = append(mainTabs, loc)
	}

	// Migrate legacy /file and /diff tabs out of main into the Right Editor Group.
	for _, loc := range p.Tabs {
		if isEditorRoute(loc) {
			addEditor(loc)
		} else {
			addMain(loc)
		}
	}
	for _, loc := range p.EditorTabs {
		addEditor(loc)
	}

	editorLoc := ""
	if isEditorRoute(p.EditorLocation) {
		editorLoc = p.EditorLocation
	}
	mainLoc := p.Location
	if isEditorRoute(mainLoc) {
		addEditor(mainLoc)
		if editorLoc == "" {
			editorLoc = mainLoc
		}
		if len(mainTabs) > 0 {
			mainLoc = mainTabs[len(mainTabs)-1]
		} else {
			mainLoc = route.Home
		}
	}
	if mainLoc == "" || pathOf(mainLoc) == route.Chat || (sh.openSettings != nil && pathOf(mainLoc) == route.Settings) {
		mainLoc = route.Home
	}
	if pathOf(mainLoc) != route.Home {
		addMain(mainLoc)
	}
	if editorLoc != "" {
		addEditor(editorLoc)
	} else if len(editorTabs) > 0 {
		editorLoc = editorTabs[len(editorTabs)-1]
	}
	if len(mainTabs) > maxTabs {
		mainTabs = mainTabs[len(mainTabs)-maxTabs:]
	}
	if len(editorTabs) > maxTabs {
		editorTabs = editorTabs[len(editorTabs)-maxTabs:]
	}
	for _, loc := range mainTabs {
		path := pathOf(loc)
		if _, ok := route.TaskID(path); ok {
			sh.promoted[path] = true
		} else if _, ok := route.WorkflowRef(path); ok {
			sh.promoted[path] = true
		}
	}
	sh.tabs.Set(mainTabs)
	sh.main.Set(newRouter(mainLoc))
	if editorLoc != "" {
		sh.editor.tabs.Set(editorTabs)
		sh.editor.router.Set(newRouter(editorLoc))
		sh.editor.gen.Update(func(n int) int { return n + 1 })
	} else {
		sh.editor.clear()
	}
	sh.activeGroup.Set(groupMain)
	sh.panel.clear()
	if p.Detail != "" {
		sh.panel.open(p.Detail)
	}
}

func (sh *Shell) persistPlace() {
	cur := sh.last
	if cur.Location == "" {
		cur.Location = sh.Location()
	}
	cur.Tabs = slices.Clone(sh.tabs.Peek())
	cur.EditorLocation = sh.EditorLocation()
	cur.EditorTabs = slices.Clone(sh.editor.tabs.Peek())
	sh.store.WriteProfile(placeSection, cur)
}

func (sh *Shell) SwitchProfile() {
	if sh.closeSettings != nil {
		sh.closeSettings()
	}
	sh.banner.Set("")
	sh.errLoc, sh.last = "", place{}
	sh.restore()
	sh.gen.Update(func(n int) int { return n + 1 })
}

func (sh *Shell) Update(fn func()) {
	if sh.win == nil {
		fn()
		return
	}
	sh.win.Update(fn)
}

func (sh *Shell) handleRoute(cur placeKey) {
	if cur.Location == sh.last.Location && cur.Detail == sh.last.Detail && cur.EditorLocation == sh.last.EditorLocation {
		return
	}
	prev := sh.last
	sh.syncTab(cur.Location)
	if cur.EditorLocation != "" {
		sh.syncEditorTab(cur.EditorLocation)
	}
	next := place{
		Location:       cur.Location,
		Detail:         cur.Detail,
		Tabs:           slices.Clone(sh.tabs.Peek()),
		EditorLocation: cur.EditorLocation,
		EditorTabs:     slices.Clone(sh.editor.tabs.Peek()),
	}
	sh.last = next
	sh.store.WriteProfile(placeSection, next)
	if sh.focused {
		sh.markRead()
	}
	if cur.Location != prev.Location {
		if cur.Location != sh.errLoc {
			sh.banner.Set("")
			sh.errLoc = ""
		}
		for _, fn := range sh.edges {
			fn(cur.Location)
		}
	}
	if cur.EditorLocation != prev.EditorLocation && cur.EditorLocation != "" {
		for _, fn := range sh.edges {
			fn(cur.EditorLocation)
		}
	}
}
