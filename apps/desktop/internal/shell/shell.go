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

type Pane int

const (
	Main Pane = iota
	Detail
)

type Page func(c *ui.Context, r *ui.Route)

type Section func(c *ui.Context, detail string)

type NavItem struct {
	Path   string
	Action string
	Icon   *ui.SVG
	Status func(c *ui.Context)
}

type page struct {
	pane    Pane
	pattern string
	view    Page
}

type place struct {
	Location string `json:"location,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type Shell struct {
	rem   *remote.State
	inb   *inbox.State
	store *local.Store

	win     *mygo.Window
	main    *ui.Router
	gen     int
	last    place
	errLoc  string
	banner  string
	focused bool

	panel panel

	look      look
	drag      float32
	panelDrag float32
	lang      string

	pages    []page
	nav      []NavItem
	sections []Section
	overlays []func(c *ui.Context)
	handlers map[string]func()
	edges    []func(loc string)

	sendNote func(loc, title, body string)
	setBadge func(n int)
	badge    int
}

func New(rem *remote.State, inb *inbox.State, store *local.Store) *Shell {
	s := &Shell{
		rem: rem, inb: inb, store: store, focused: true, badge: -1,
		look:     loadLook(store),
		handlers: map[string]func(){},
		sendNote: func(string, string, string) {},
		setBadge: func(int) {},
	}
	s.restore()
	s.Handle("settings.open", func() { s.Open(route.Settings()) })
	s.Handle("sidebar.toggle", s.toggleSidebar)
	s.Handle("panel.toggle", s.panel.toggle)
	s.Handle("theme.toggle", s.toggleDark)
	s.Handle("data.reload", s.rem.Reload)
	s.Handle("nav.back", func() { s.main.Back() })
	s.Handle("nav.forward", func() { s.main.Forward() })
	return s
}

func newRouter(loc string) *ui.Router {
	r := ui.NewRouter(loc)
	r.Transition = ui.TransitionNone
	return r
}

func (s *Shell) Add(pane Pane, pattern string, view Page) {
	s.pages = append(s.pages, page{pane: pane, pattern: pattern, view: view})
}

func (s *Shell) AddNav(n NavItem) {
	s.nav = append(s.nav, n)
	s.Handle(n.Action, func() { s.Open(n.Path) })
}

func (s *Shell) AddSection(sec Section) { s.sections = append(s.sections, sec) }

func (s *Shell) AddOverlay(view func(c *ui.Context)) { s.overlays = append(s.overlays, view) }

func (s *Shell) Handle(id string, fn func()) { s.handlers[id] = fn }

func (s *Shell) Handles(id string) bool {
	_, ok := s.handlers[id]
	return ok
}

func (s *Shell) Run(id string) bool {
	fn, ok := s.handlers[id]
	if !ok {
		return false
	}
	fn()
	if s.win != nil {
		s.win.Invalidate()
	}
	return true
}

func (s *Shell) OnRoute(fn func(loc string)) { s.edges = append(s.edges, fn) }

func (s *Shell) Open(loc string) {
	if s.paneOf(loc) == Detail {
		s.panel.open(loc)
		return
	}
	s.main.Push(loc)
}

func (s *Shell) Replace(loc string) {
	if s.paneOf(loc) == Detail {
		s.panel.open(loc)
		return
	}
	s.main.Replace(loc)
}

func (s *Shell) Location() string { return s.main.Location() }

func (s *Shell) Panel() (string, bool) { return s.panel.location() }

func (s *Shell) paneOf(loc string) Pane {
	path := pathOf(loc)
	for _, p := range s.pages {
		if match(p.pattern, path) {
			return p.pane
		}
	}
	return Main
}

func (s *Shell) restore() {
	var p place
	s.store.ReadProfile(placeSection, &p)
	if p.Location == "" {
		p.Location = route.Chat()
	}
	s.main = newRouter(p.Location)
	s.panel.clear()
	if p.Detail != "" {
		s.panel.open(p.Detail)
	}
}

func (s *Shell) SwitchProfile() {
	s.gen++
	s.banner, s.errLoc, s.last = "", "", place{}
	s.restore()
}

func (s *Shell) Update(fn func()) {
	if s.win == nil {
		fn()
		return
	}
	s.win.Update(fn)
}

func (s *Shell) routed() {
	cur := place{Location: s.main.Location()}
	if loc, shown := s.panel.location(); shown {
		cur.Detail = loc
	}
	if cur == s.last {
		return
	}
	prev := s.last
	s.last = cur
	s.store.WriteProfile(placeSection, cur)
	if s.focused {
		s.markRead()
	}
	if cur.Location == prev.Location {
		return
	}
	if cur.Location != s.errLoc {
		s.banner, s.errLoc = "", ""
	}
	for _, fn := range s.edges {
		fn(cur.Location)
	}
}
