package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

type panel struct {
	router *ui.Router
	shown  bool
	wide   bool
	gen    int
}

func (p *panel) open(loc string) {
	if p.shown && p.router != nil && p.router.Location() == loc {
		return
	}
	p.router = newRouter(loc)
	p.gen++
	p.shown = true
}

func (p *panel) toggle() {
	if p.router != nil {
		p.shown = !p.shown
	}
}

func (p *panel) close() { p.shown = false }

func (p *panel) clear() {
	p.router, p.shown, p.wide = nil, false, false
}

func (p *panel) location() (string, bool) {
	if p.router == nil {
		return "", false
	}
	return p.router.Location(), p.shown
}

func (p *panel) widen() { p.wide = !p.wide }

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
