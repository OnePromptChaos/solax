package widget

import "sync/atomic"

type Chrome struct {
	SidebarShown  float32
	ToggleSidebar func()
}

var chrome atomic.Pointer[Chrome]

func SetChrome(ch Chrome) { chrome.Store(&ch) }

func currentChrome() Chrome {
	if ch := chrome.Load(); ch != nil {
		return *ch
	}
	return Chrome{}
}
