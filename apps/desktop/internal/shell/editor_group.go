package shell

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

const (
	groupMain   = "main"
	groupEditor = "editor"

	defaultEditorRatio float32 = 0.50
	minEditorRatio     float32 = 0.25
	maxEditorRatio     float32 = 0.75
	minSplitPaneWidth  float32 = 260
)

func isEditorRoute(loc string) bool {
	p := pathOf(loc)
	return p == route.File || p == route.Diff
}

func clampEditorRatio(r float32) float32 {
	if r <= 0 {
		return defaultEditorRatio
	}
	return min(max(r, minEditorRatio), maxEditorRatio)
}

// editorWidth returns the pixel width of the Right Editor Group inside centerW.
// Both split panes keep at least minSplitPaneWidth when centerW allows, or split
// evenly when centerW is narrow.
func editorWidth(centerW, ratio float32) float32 {
	if centerW <= paneGap {
		return 0
	}
	avail := centerW - paneGap
	if avail <= 2*minSplitPaneWidth {
		return round(avail / 2)
	}
	wanted := round(avail * clampEditorRatio(ratio))
	return min(max(wanted, minSplitPaneWidth), avail-minSplitPaneWidth)
}

// editorGroup holds the router and tab strip of the Right Editor Group.
type editorGroup struct {
	router *ui.Signal[*ui.Router]
	tabs   *ui.Signal[[]string]
	gen    *ui.Signal[int]
}

func newEditorGroup() editorGroup {
	return editorGroup{
		router: ui.NewSignal[*ui.Router](nil),
		tabs:   ui.NewSignalFunc([]string(nil), slices.Equal),
		gen:    ui.NewSignal(0),
	}
}

func (g *editorGroup) hasTabs() bool {
	return len(g.tabs.Get()) > 0 && g.router.Get() != nil
}

func (g *editorGroup) peekHasTabs() bool {
	return len(g.tabs.Peek()) > 0 && g.router.Peek() != nil
}

func (g *editorGroup) location() string {
	rt := g.router.Get()
	if rt == nil {
		return ""
	}
	return rt.Location()
}

func (g *editorGroup) peekLocation() string {
	rt := g.router.Peek()
	if rt == nil {
		return ""
	}
	return ui.Untrack(rt.Location)
}

func (g *editorGroup) clear() {
	g.tabs.Set(nil)
	g.router.Set(nil)
	g.gen.Update(func(n int) int { return n + 1 })
}

// EditorTabs returns a copy of the tabs open in the Right Editor Group.
func (sh *Shell) EditorTabs() []string { return slices.Clone(sh.editor.tabs.Peek()) }

// EditorLocation returns the active route of the Right Editor Group without tracking.
func (sh *Shell) EditorLocation() string { return sh.editor.peekLocation() }

// EditorLocationTracked returns the active route of the Right Editor Group reactively.
func (sh *Shell) EditorLocationTracked() string { return sh.editor.location() }

// CloseEditorGroup closes all tabs in the Right Editor Group and collapses it.
func (sh *Shell) CloseEditorGroup() {
	if !sh.editor.peekHasTabs() && sh.editor.router.Peek() == nil {
		sh.activeGroup.Set(groupMain)
		return
	}
	sh.editor.clear()
	sh.activeGroup.Set(groupMain)
	sh.persistPlace()
}

func (sh *Shell) syncEditorTab(loc string) {
	if !isEditorRoute(loc) {
		return
	}
	tabs := slices.Clone(sh.editor.tabs.Peek())
	if idx := slices.IndexFunc(tabs, func(t string) bool { return sameTab(t, loc) }); idx >= 0 {
		if tabs[idx] != loc {
			tabs[idx] = loc
			sh.editor.tabs.Set(tabs)
		}
		return
	}
	tabs = append(tabs, loc)
	if len(tabs) > maxTabs {
		tabs = tabs[len(tabs)-maxTabs:]
	}
	sh.editor.tabs.Set(tabs)
}

func (sh *Shell) openEditor(loc string, replace bool) {
	sh.syncEditorTab(loc)
	rt := sh.editor.router.Peek()
	if rt == nil {
		sh.editor.router.Set(newRouter(loc))
		sh.editor.gen.Update(func(n int) int { return n + 1 })
	} else if cur := ui.Untrack(rt.Location); cur != loc {
		if replace || sameTab(cur, loc) {
			rt.Replace(loc)
		} else {
			rt.Push(loc)
		}
	}
	sh.activeGroup.Set(groupEditor)
	sh.persistPlace()
}
