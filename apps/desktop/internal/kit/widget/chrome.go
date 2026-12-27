package widget

import "github.com/egoist/mygo/ui"

type Chrome struct {
	MainWidth  func() float32
	Main       *ui.Router
	Panel      *ui.Router
	PanelShown func() bool
}

var (
	chrome       = ui.NewSignalFunc(Chrome{}, nil)
	inPanelScope bool
)

func SetChrome(ch Chrome) { chrome.Set(ch) }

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
