package shell

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

const placeSection = "shell"

type Page interface {
	View(c *ui.Context, r *ui.Route)
}

type Section struct {
	Sidebar func(c *ui.Context, r *ui.Router)
	Footer  func(c *ui.Context, r *ui.Router)
}

type NavItem struct {
	Path   string
	Action string
	Icon   *ui.SVG
	Status func(c *ui.Context)
}

type page struct {
	pattern string
	view    Page
}

type place struct {
	Location string `json:"location,omitempty"`
}

type Shell struct {
	rem   *remote.State
	inb   *inbox.State
	store *local.Store

	win     *mygo.Window
	router  *ui.Router
	gen     int
	lastLoc string
	errLoc  string
	banner  string
	focused bool

	look look
	drag float32
	lang string

	pages    []page
	nav      []NavItem
	sections []Section
	overlays []func(c *ui.Context, r *ui.Router)
	handlers map[string]func(r *ui.Router)
	edges    []func(loc string)

	sendNote func(taskID, title, body string)
	setBadge func(n int)
}

func New(rem *remote.State, inb *inbox.State, store *local.Store) *Shell {
	s := &Shell{
		rem: rem, inb: inb, store: store, focused: true,
		look:     loadLook(store),
		handlers: map[string]func(*ui.Router){},
		sendNote: func(string, string, string) {},
		setBadge: func(int) {},
	}
	s.router = newRouter(s.SavedLocation())
	s.Handle("settings.open", func(r *ui.Router) { r.Push(route.Settings()) })
	s.Handle("sidebar.toggle", func(*ui.Router) { s.toggleSidebar() })
	s.Handle("theme.toggle", func(*ui.Router) { s.toggleDark() })
	s.Handle("data.reload", func(*ui.Router) { s.rem.Reload() })
	s.Handle("nav.back", (*ui.Router).Back)
	s.Handle("nav.forward", (*ui.Router).Forward)
	return s
}

func newRouter(loc string) *ui.Router {
	r := ui.NewRouter(loc)
	r.Transition = ui.TransitionNone
	return r
}

func (s *Shell) Add(pattern string, p Page, nav *NavItem) {
	s.pages = append(s.pages, page{pattern: pattern, view: p})
	if nav == nil {
		return
	}
	s.nav = append(s.nav, *nav)
	path := nav.Path
	s.Handle(nav.Action, func(r *ui.Router) { r.Push(path) })
}

func (s *Shell) AddSection(sec Section) { s.sections = append(s.sections, sec) }

func (s *Shell) AddOverlay(view func(c *ui.Context, r *ui.Router)) {
	s.overlays = append(s.overlays, view)
}

func (s *Shell) Handle(id string, fn func(r *ui.Router)) { s.handlers[id] = fn }

func (s *Shell) Handles(id string) bool {
	_, ok := s.handlers[id]
	return ok
}

func (s *Shell) Run(id string) bool {
	fn, ok := s.handlers[id]
	if !ok {
		return false
	}
	fn(s.router)
	if s.win != nil {
		s.win.Invalidate()
	}
	return true
}

func (s *Shell) OnRoute(fn func(loc string)) { s.edges = append(s.edges, fn) }

func (s *Shell) Push(loc string) { s.router.Push(loc) }

func (s *Shell) Replace(loc string) { s.router.Replace(loc) }

func (s *Shell) Location() string { return s.router.Location() }

func (s *Shell) SavedLocation() string {
	var p place
	if s.store.ReadProfile(placeSection, &p) && p.Location != "" {
		return p.Location
	}
	return route.Chat()
}

func (s *Shell) SwitchProfile(loc string) {
	s.gen++
	s.banner, s.errLoc, s.lastLoc = "", "", ""
	s.router = newRouter(loc)
}

func (s *Shell) Update(fn func()) {
	if s.win == nil {
		fn()
		return
	}
	s.win.Update(fn)
}

func (s *Shell) routed() {
	loc := s.router.Location()
	if loc == s.lastLoc {
		return
	}
	s.lastLoc = loc
	s.store.WriteProfile(placeSection, place{Location: loc})
	if loc != s.errLoc {
		s.banner, s.errLoc = "", ""
	}
	if s.focused {
		s.markRead()
	}
	for _, fn := range s.edges {
		fn(loc)
	}
}
