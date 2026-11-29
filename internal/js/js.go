package js

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MoeForge/moejs"
)

type Limits struct {
	Source  int
	Compile time.Duration
	Memory  int64
	Busy    time.Duration
	Result  int
}

var DefaultLimits = Limits{
	Source:  64 << 10,
	Compile: 500 * time.Millisecond,
	Memory:  32 << 20,
	Busy:    500 * time.Millisecond,
	Result:  64 << 10,
}

var ErrBusy = errors.New("js: script ran too long without a wait")

type SyntaxError struct {
	File    string
	Line    int
	Column  int
	Message string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.Message)
}

type Error struct {
	Message string
	Stack   string
}

func (e *Error) Error() string { return e.Message }

type Module struct {
	mod *moejs.Module
}

func Compile(ctx context.Context, name, src string, lim Limits) (*Module, error) {
	if lim.Source > 0 && len(src) > lim.Source {
		return nil, fmt.Errorf("js: %s is %d bytes, more than the limit of %d", name, len(src), lim.Source)
	}
	if lim.Compile > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, lim.Compile)
		defer cancel()
	}
	m, err := moejs.CompileWith(name, src, moejs.CompileOptions{TypeScript: true, Context: ctx})
	if err != nil {
		return nil, sourceError(err)
	}
	return &Module{mod: m}, nil
}

func (m *Module) Exports() []string { return m.mod.Exports() }

func Link(entry *Module, deps map[string]*Module) (*Module, error) {
	m, err := moejs.Link(entry.mod, func(ref moejs.Referrer, spec string) (*moejs.Module, error) {
		if ref != moejs.Referrer(entry.mod) {
			return nil, fmt.Errorf("imports are not allowed")
		}
		d, ok := deps[spec]
		if !ok {
			return nil, fmt.Errorf("no module %q", spec)
		}
		return d.mod, nil
	})
	if err != nil {
		return nil, sourceError(err)
	}
	return &Module{mod: m}, nil
}

func sourceError(err error) error {
	var se *moejs.SyntaxError
	if errors.As(err, &se) {
		return &SyntaxError{File: se.File, Line: se.Line, Column: se.Column, Message: se.Message}
	}
	var re *moejs.ResolveError
	if errors.As(err, &re) {
		return &SyntaxError{File: re.File, Line: re.Line, Column: re.Column,
			Message: fmt.Sprintf("import %q: %v", re.Specifier, re.Err)}
	}
	return err
}
