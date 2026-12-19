package widget

import "github.com/egoist/mygo/ui"

type Chrome struct {
	HasTopBar     bool
	PanelHasBar   bool
	SidebarShown  func() float32
	ToggleSidebar func()
	MainWidth     func() float32

	Main         *ui.Router
	Panel        *ui.Router
	PanelShown   func() bool
	PanelWide    func() bool
	ShowPanel    func()
	PromotePanel func()
	WidenPanel   func()
	ClosePanel   func()
}

var (
	chrome       = ui.NewSignalFunc(Chrome{}, nil)
	inPanelScope bool
)

func SetChrome(ch Chrome) { chrome.Set(ch) }

func currentChrome() Chrome { return chrome.Get() }

func WithPanel(fn func()) {
	WithPanelIf(true, fn)
}

func WithPanelIf(on bool, fn func()) {
	prev := inPanelScope
	inPanelScope = on
	defer func() { inPanelScope = prev }()
	fn()
}

func InPanel() bool { return inPanelScope }

func HasTopBar() bool { return chrome.Peek().HasTopBar }

func PanelHasBar() bool { return chrome.Peek().PanelHasBar }

func Router() *ui.Router {
	ch := chrome.Peek()
	if inPanelScope {
		return ch.Panel
	}
	return ch.Main
}

const narrowW = 740

func Narrow() bool {
	ch := chrome.Get()
	return ch.MainWidth != nil && ch.MainWidth() < narrowW
}

func PanelShows(loc string) bool {
	ch := chrome.Get()
	return ch.PanelShown != nil && ch.PanelShown() && ch.Panel != nil && ch.Panel.Location() == loc
}
