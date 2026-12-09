package widget

import "github.com/egoist/mygo/ui"

// Observable is implemented by pure-Go state stores (such as remote.State and
// inbox.State) so retained UI components can subscribe without coupling data
// packages to mygo/ui.
type Observable interface {
	Subscribe(fn func()) func()
}

// Track subscribes to src for the lifetime of the current component and returns
// a signal that increments on each notification.
func Track(src Observable) *ui.Signal[uint64] {
	sig := ui.NewSignal[uint64](0)
	if src != nil {
		unsub := src.Subscribe(func() {
			sig.Update(func(v uint64) uint64 { return v + 1 })
		})
		ui.OnCleanup(unsub)
	}
	return sig
}
