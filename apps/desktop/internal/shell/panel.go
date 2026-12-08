package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

type panel struct {
	router *ui.Signal[*ui.Router]
	shown  *ui.Signal[bool]
	wide   *ui.Signal[bool]
	gen    *ui.Signal[int]
}

func newPanel() panel {
	return panel{
		router: ui.NewSignal[*ui.Router](nil),
		shown:  ui.NewSignal(false),
		wide:   ui.NewSignal(false),
		gen:    ui.NewSignal(0),
	}
}

func (p *panel) open(loc string) {
	if p.shown.Peek() {
		if rt := p.router.Peek(); rt != nil && rt.Location() == loc {
			return
		}
	}
	p.router.Set(newRouter(loc))
	p.gen.Update(func(n int) int { return n + 1 })
	p.shown.Set(true)
}

func (p *panel) toggle() {
	if p.router.Peek() != nil {
		p.shown.Set(!p.shown.Peek())
	}
}

func (p *panel) close() { p.shown.Set(false) }

func (p *panel) clear() {
	p.router.Set(nil)
	p.shown.Set(false)
	p.wide.Set(false)
}

// location reads the panel's location and visibility reactively.
func (p *panel) location() (string, bool) {
	rt := p.router.Get()
	shown := p.shown.Get()
	if rt == nil {
		return "", false
	}
	return rt.Location(), shown
}

// peekLocation reads the panel's location and visibility without tracking signals.
func (p *panel) peekLocation() (string, bool) {
	rt := p.router.Peek()
	if rt == nil {
		return "", false
	}
	return ui.Untrack(rt.Location), p.shown.Peek()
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
