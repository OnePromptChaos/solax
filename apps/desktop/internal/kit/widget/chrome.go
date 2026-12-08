package widget

import (
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

type Chrome struct {
	SidebarShown  float32
	ToggleSidebar func()

	Panel      *ui.Router
	PanelShown bool
	PanelWide  bool
	ShowPanel  func()
	WidenPanel func()
	ClosePanel func()
}

var chrome atomic.Pointer[Chrome]

func SetChrome(ch Chrome) { chrome.Store(&ch) }

func currentChrome() Chrome {
	if ch := chrome.Load(); ch != nil {
		return *ch
	}
	return Chrome{}
}

func (ch Chrome) inPanel(c *ui.Context) bool {
	return ch.Panel != nil && c.Router() == ch.Panel
}

func PanelShows(loc string) bool {
	ch := currentChrome()
	return ch.PanelShown && ch.Panel != nil && ch.Panel.Location() == loc
}
