package remote

import (
	"context"
	"errors"
	"net/http"

	"github.com/austiecodes/solax/pkg/client"
)

type guard struct {
	loaded  bool
	dirty   bool
	loading bool
	failed  bool
}

func (g *guard) due() bool { return !g.loading && (g.dirty || (!g.loaded && !g.failed)) }

func (g *guard) inSync() bool { return g.loaded && !g.dirty && !g.loading && !g.failed }

func (g *guard) start() { g.dirty, g.loading, g.failed = false, true, false }

func (g *guard) finish() { g.loading, g.loaded = false, true }

func (g *guard) settle(err error) {
	if err != nil && !errors.Is(err, ErrStale) {
		g.loading, g.failed = false, true
	}
}

type entry[T any] struct {
	guard
	value   T
	missing bool
}

func (e *entry[T]) found() bool { return e.loaded && !e.missing }

func (e *entry[T]) set(v T) {
	e.value, e.missing = v, false
	e.finish()
}

func (e *entry[T]) miss() {
	var zero T
	e.value, e.missing = zero, true
	e.finish()
}

func load[T any](s *State, e *entry[T], get func(context.Context, *client.Client) (T, error), put func(T)) {
	e.start()
	s.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		v, err := get(ctx, c)
		if notFound(err) {
			return e.miss, nil
		}
		return func() { put(v) }, err
	}, e.settle)
}

func notFound(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && ce.Status == http.StatusNotFound
}

func (s *State) canLoad() bool { return s.client != nil && s.data.loaded }
