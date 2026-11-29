package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Source interface {
	Prepare(ctx context.Context, w protocol.Workspace) (dir string, err error)
}

type Sources map[protocol.WorkspaceKind]Source

func (s Sources) Prepare(ctx context.Context, w protocol.Workspace) (string, error) {
	src, ok := s[w.Kind]
	if !ok {
		return "", fmt.Errorf("%w: workspace kind %q is not supported on this machine", errs.ErrInvalid, w.Kind)
	}
	return src.Prepare(ctx, w)
}

type Local struct {
	Expand func(string) string
}

func (l Local) Prepare(_ context.Context, w protocol.Workspace) (string, error) {
	dir := w.Path
	if l.Expand != nil {
		dir = l.Expand(dir)
	}
	if dir == "" {
		return "", fmt.Errorf("%w: local workspace without a path", errs.ErrInvalid)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("project folder: %w", err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%w: project folder %s is not a folder", errs.ErrInvalid, dir)
	}
	return dir, nil
}

type Managed struct {
	Root string
}

func (m Managed) Prepare(_ context.Context, w protocol.Workspace) (string, error) {
	if w.Name == "" || w.Name != filepath.Base(w.Name) || w.Name == "." || w.Name == ".." {
		return "", fmt.Errorf("%w: managed project folder %q", errs.ErrInvalid, w.Name)
	}
	return makeDir(filepath.Join(m.Root, w.Name))
}

type Fixed struct {
	Dir string
}

func (f Fixed) Prepare(context.Context, protocol.Workspace) (string, error) { return makeDir(f.Dir) }

func makeDir(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("work folder: %w", err)
	}
	return dir, nil
}
