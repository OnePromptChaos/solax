package files

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

type paneTarget struct {
	machineID string
	filePath  string
	inPanel   bool
}

type vimBinding struct {
	st *editor.State
	h  *VimHandler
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

func (p *Page) openDiff(machineID, root, file string, staged bool) {
	if p.openTab != nil {
		p.openTab(route.DiffTab(machineID, cleanRemotePath(root), file, staged))
	}
}

func (p *Page) currentJumpLocation(paneKey string) JumpLocation {
	key := p.editors.Resolve(paneKey)
	ctx := p.paneCtx[key]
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
	p.editors.BindSlot(paneSlot, paneKey)
}

func (p *Page) codeInputHandler(paneKey string) func(editor.InputEvent) bool {
	return func(ev editor.InputEvent) bool {
		st := p.editors.State(paneKey)
		if st == nil {
			return false
		}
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
