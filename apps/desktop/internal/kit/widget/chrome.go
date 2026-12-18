package widget

import "github.com/egoist/mygo/ui"

type Chrome struct {
	HasTopBar     bool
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

// WithPanel runs fn marked as inside the detail panel so Header and ShowPage
// render panel chrome instead of main-pane chrome.
func WithPanel(fn func()) {
	WithPanelIf(true, fn)
}

// WithPanelIf runs fn with the detail-panel scope flag set to on.
func WithPanelIf(on bool, fn func()) {
	prev := inPanelScope
	inPanelScope = on
	defer func() { inPanelScope = prev }()
	fn()
}

// InPanel reports whether the current component is mounting inside the detail panel.
func InPanel() bool { return inPanelScope }

// Router returns the active router for the current pane (detail panel if
// mounting inside WithPanel, otherwise the main pane).
func Router() *ui.Router {
	ch := chrome.Peek()
	if inPanelScope {
		return ch.Panel
	}
	return ch.Main
}

// narrowW is the width of the main pane under which lists drop their less
// important columns.
const narrowW = 740

// Narrow reports whether the main pane is too narrow for all the columns of a
// list, as when the panel shows beside it.
func Narrow() bool {
	ch := chrome.Get()
	return ch.MainWidth != nil && ch.MainWidth() < narrowW
}

func PanelShows(loc string) bool {
	ch := chrome.Get()
	return ch.PanelShown != nil && ch.PanelShown() && ch.Panel != nil && ch.Panel.Location() == loc
}
