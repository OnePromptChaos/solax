package js

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

type Host map[string]any

type Func func(c Call) (any, error)

type AsyncFunc func(ctx context.Context, c Call) (any, error)

type OrderedResult struct {
	Order int64
	Value any
}

type Call struct {
	Seq  int
	Args []json.RawMessage
}

type VM struct {
	rt   *moejs.Runtime
	loop *eventloop.Loop
	mod  *moejs.Module
	lim  Limits
	busy *time.Timer
	seqs [2]int
	ctx  context.Context

	pending  int
	released int64
	waiting  map[int64]func()
}

func New(ctx context.Context, m *Module, lim Limits) (*VM, error) {
	rt := moejs.NewRuntime(moejs.Options{
		MutableIntrinsics:  true,
		DisableDynamicCode: true,
		MemoryLimit:        lim.Memory,
	})
	vm := &VM{rt: rt, mod: m.mod, lim: lim, ctx: ctx, waiting: make(map[int64]func())}
	loop, err := eventloop.New(rt, eventloop.Options{OnIdle: vm.idle, OnWake: vm.wake})
	if err != nil {
		return nil, err
	}
	vm.loop = loop
	if lim.Busy > 0 {
		vm.busy = time.AfterFunc(lim.Busy, func() { loop.Interrupt(ErrBusy) })
		vm.busy.Stop()
	}
	g, err := guard()
	if err != nil {
		return nil, err
	}
	err = vm.run(ctx, func(rt *moejs.Runtime) error {
		if _, err := rt.RunScript(g); err != nil {
			return fmt.Errorf("js: guard: %w", err)
		}
		if err := rt.Load(m.mod); err != nil && !errors.Is(err, moejs.ErrModulePending) {
			return err
		}
		return nil
	})
	if err != nil {
		vm.Close()
		return nil, err
	}
	return vm, nil
}

func (vm *VM) Close() {
	vm.stopBusy()
	vm.loop.Terminate()
}

func (vm *VM) Export(ctx context.Context, name string, v any) (bool, error) {
	val, ok := vm.rt.Export(name)
	if !ok {
		return false, nil
	}
	var b []byte
	err := vm.run(ctx, func(rt *moejs.Runtime) (err error) {
		b, err = vm.json(val)
		return err
	})
	if err != nil {
		return true, fmt.Errorf("js: export %s: %w", name, err)
	}
	return true, json.Unmarshal(b, v)
}

func (vm *VM) Call(ctx context.Context, export string, args ...any) (json.RawMessage, error) {
	h, err := vm.mod.Hook(export)
	if err != nil {
		return nil, fmt.Errorf("js: export %s: %w", export, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var res moejs.Value
	err = vm.run(ctx, func(rt *moejs.Runtime) error {
		vals := make([]moejs.Value, len(args))
		for i, a := range args {
			v, err := vm.value(a)
			if err != nil {
				return err
			}
			vals[i] = v
		}
		res, err = rt.Call(h, vals...)
		return err
	})
	if err != nil {
		return nil, err
	}
	if state, v, ok := moejs.PromiseResult(res); ok {
		switch state {
		case moejs.PromisePending:
			return nil, errors.New("js: the script waits on a promise that nothing settles")
		case moejs.PromiseRejected:
			return nil, vm.error(&moejs.Exception{Value: v})
		}
		res = v
	}
	var b []byte
	err = vm.run(ctx, func(rt *moejs.Runtime) (err error) {
		b, err = vm.json(res)
		return err
	})
	return b, err
}

func (vm *VM) run(ctx context.Context, fn func(*moejs.Runtime) error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	vm.rt.ClearInterrupt()
	vm.ctx = ctx
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		vm.loop.Interrupt(context.Cause(ctx))
		close(interrupted)
	})
	vm.wake()
	err := vm.loop.Run(fn)
	vm.stopBusy()
	if !stop() {
		<-interrupted
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return vm.error(err)
}

func (vm *VM) idle() {
	vm.stopBusy()
	if vm.pending > 0 && len(vm.waiting) == vm.pending {
		vm.loop.Interrupt(fmt.Errorf("js: missing settlement order %d", vm.released+1))
	}
}

func (vm *VM) stopBusy() {
	if vm.busy != nil {
		vm.busy.Stop()
	}
}

func (vm *VM) wake() error {
	if vm.busy != nil {
		vm.busy.Reset(vm.lim.Busy)
	}
	return nil
}

func (vm *VM) json(v moejs.Value) ([]byte, error) {
	if v.IsUndefined() {
		return []byte("null"), nil
	}
	b, err := vm.rt.AppendJSONWith(nil, v, moejs.JSONOptions{Strict: true})
	if err != nil {
		return nil, err
	}
	if vm.lim.Result > 0 && len(b) > vm.lim.Result {
		return nil, fmt.Errorf("js: result is %d bytes, more than the limit of %d", len(b), vm.lim.Result)
	}
	return b, nil
}

func (vm *VM) value(a any) (moejs.Value, error) {
	h, ok := a.(Host)
	if !ok {
		return vm.rt.FromGo(a)
	}
	obj := make(map[string]any, len(h))
	for name, f := range h {
		switch f := f.(type) {
		case Func:
			obj[name] = vm.rt.Function(name, 0, vm.sync(f))
		case AsyncFunc:
			obj[name] = vm.rt.Function(name, 0, vm.async(f))
		default:
			return moejs.Undefined(), fmt.Errorf("js: host %s is a %T, not a Func or AsyncFunc", name, f)
		}
	}
	return vm.rt.FromGo(obj)
}

func (vm *VM) sync(f Func) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		c, err := vm.call(0, args)
		if err != nil {
			return moejs.Undefined(), err
		}
		v, err := f(c)
		if err != nil {
			return moejs.Undefined(), err
		}
		return vm.rt.FromGo(v)
	}
}

func (vm *VM) async(f AsyncFunc) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		c, err := vm.call(1, args)
		if err != nil {
			return moejs.Undefined(), err
		}
		p, settle := vm.loop.NewPromise()
		vm.pending++
		ctx := vm.ctx
		go func() {
			v, err := f(ctx, c)
			result, ordered := v.(OrderedResult)
			if ordered {
				v = result.Value
			}
			deliver := func() {
				settle(func(rt *moejs.Runtime) (moejs.Value, error) {
					vm.pending--
					if err != nil {
						return moejs.Undefined(), err
					}
					return rt.FromGo(v)
				})
			}
			if !ordered {
				deliver()
				return
			}
			eventloop.Post(vm.loop, func(*moejs.Runtime) error {
				return vm.release(result.Order, deliver)
			})
		}()
		return p, nil
	}
}

func (vm *VM) release(order int64, deliver func()) error {
	if order <= vm.released || vm.waiting[order] != nil {
		return fmt.Errorf("js: invalid or duplicate settlement order %d", order)
	}
	vm.waiting[order] = deliver
	for vm.waiting[vm.released+1] != nil {
		vm.released++
		vm.waiting[vm.released]()
		delete(vm.waiting, vm.released)
	}
	return nil
}

func (vm *VM) call(kind int, args []moejs.Value) (Call, error) {
	vm.seqs[kind]++
	n := len(args)
	for n > 0 && args[n-1].IsUndefined() {
		n--
	}
	c := Call{Seq: vm.seqs[kind], Args: make([]json.RawMessage, n)}
	for i := range n {
		b, err := vm.json(args[i])
		if err != nil {
			return Call{}, fmt.Errorf("argument %d: %w", i+1, err)
		}
		c.Args[i] = b
	}
	return c, nil
}

func (vm *VM) error(err error) error {
	var exc *moejs.Exception
	if !errors.As(err, &exc) {
		return err
	}
	msg := exc.Message()
	if n := exc.Name(); n != "" && n != msg {
		msg = n + ": " + msg
	}
	return &Error{Message: msg, Stack: vm.rt.StackTrace(exc)}
}

const guardSource = `"use strict";
(() => {
  const no = (what) => () => {
    throw new Error(what + " is not allowed: a replayed script must take the same path. Pass the value in args.");
  };
  const RealDate = Date;
  RealDate.now = no("Date.now()");
  Math.random = no("Math.random()");
  globalThis.Date = new Proxy(RealDate, {
    construct(target, args, newTarget) {
      if (args.length === 0) no("new Date()")();
      return Reflect.construct(target, args, newTarget);
    },
    apply() { no("Date()")(); },
  });
  for (const name of ["setTimeout", "setInterval", "setImmediate", "clearTimeout", "clearInterval", "clearImmediate"]) {
    delete globalThis[name];
  }
})();
`

var guard = sync.OnceValues(func() (*moejs.Script, error) {
	return moejs.CompileScript("solax:guard", guardSource)
})
