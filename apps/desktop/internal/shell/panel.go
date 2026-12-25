package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

type panel struct {
	router   *ui.Signal[*ui.Router]
	shown    *ui.Signal[bool]
	wide     *ui.Signal[bool]
	gen      *ui.Signal[int]
	lastFile *ui.Signal[string]
}

func newPanel() panel {
	return panel{
		router:   ui.NewSignal[*ui.Router](nil),
		shown:    ui.NewSignal(false),
		wide:     ui.NewSignal(false),
		gen:      ui.NewSignal(0),
		lastFile: ui.NewSignal(""),
	}
}

func (p *panel) open(loc string) {
	if pathOf(loc) == route.File {
		p.lastFile.Set(loc)
	}
	if rt := p.router.Peek(); rt != nil {
		cur := ui.Untrack(rt.Location)
		if cur == loc {
			p.shown.Set(true)
			return
		}
		if pathOf(cur) == pathOf(loc) {
			rt.Replace(loc)
			p.shown.Set(true)
			return
		}
	}
	p.router.Set(newRouter(loc))
	p.gen.Update(func(n int) int { return n + 1 })
	p.shown.Set(true)
}

func (p *panel) toggle(fallback func() string) {
	if p.shown.Peek() {
		p.shown.Set(false)
		return
	}
	if p.router.Peek() != nil {
		p.shown.Set(true)
		return
	}
	if fallback != nil {
		if loc := fallback(); loc != "" {
			p.open(loc)
		}
	}
}

func (p *panel) close() { p.shown.Set(false) }

func (p *panel) clear() {
	p.router.Set(nil)
	p.shown.Set(false)
	p.wide.Set(false)
	p.lastFile.Set("")
}

func (p *panel) location() (string, bool) {
	rt := p.router.Get()
	shown := p.shown.Get()
	if rt == nil {
		return "", false
	}
	return rt.Location(), shown
}

func (p *panel) peekLocation() (string, bool) {
	rt := p.router.Peek()
	if rt == nil {
		return "", false
	}
	return ui.Untrack(rt.Location), p.shown.Peek()
}

func (p *panel) hasContent() bool {
	return p.router.Get() != nil
}

func (p *panel) widen() { p.wide.Set(!p.wide.Peek()) }

func pathOf(loc string) string {
	if i := strings.IndexAny(loc, "?#"); i >= 0 {
		return loc[:i]
	}
	return loc
}

func match(pattern, path string) bool {
	want, got := segments(pattern), segments(path)
	for i, part := range want {
		name, wild := strings.CutPrefix(part, "{")
		wild = wild && strings.HasSuffix(name, "}")
		if wild && strings.HasSuffix(name, "...}") {
			return true
		}
		if i >= len(got) || !wild && got[i] != part {
			return false
		}
	}
	return len(want) == len(got)
}

func segments(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}
