package widget

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

type Observable interface {
	Subscribe(fn func()) func()
}

func Track(src Observable) *ui.Signal[uint64] {
	sig := ui.NewSignal[uint64](0)
	if src == nil {
		return sig
	}
	c := ui.Current()
	hidden := c.WindowHidden()
	var dirty atomic.Bool
	ui.Watch(hidden.Get, func(isHidden, _ bool) {
		if !isHidden && dirty.Swap(false) {
			sig.Update(func(v uint64) uint64 { return v + 1 })
		}
	})
	unsub := src.Subscribe(func() {
		if ui.Untrack(hidden.Get) {
			dirty.Store(true)
			return
		}
		sig.Update(func(v uint64) uint64 { return v + 1 })
	})
	ui.OnCleanup(unsub)
	return sig
}

func Ticking(active func() bool) *ui.Signal[uint64] {
	tick := ui.NewSignal[uint64](0)
	c := ui.Current()
	hidden := c.WindowHidden()
	ui.Effect(func() {
		if !active() || hidden.Get() {
			return
		}
		var cancel func()
		var schedule func()
		schedule = func() {
			cancel = c.After(time.Second, func() {
				tick.Update(func(v uint64) uint64 { return v + 1 })
				schedule()
			})
		}
		schedule()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})
	return tick
}
