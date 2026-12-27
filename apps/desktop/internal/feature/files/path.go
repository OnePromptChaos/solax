package files

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/remotepath"
)

func cleanRemotePath(p string) string                     { return remotepath.Clean(p) }
func joinRemotePath(parent, name string) string           { return remotepath.Join(parent, name) }
func parentRemotePath(p string) string                    { return remotepath.Parent(p) }
func baseRemoteName(p string) string                      { return remotepath.Base(p) }
func relativeRemotePath(root, full string) (string, bool) { return remotepath.Rel(root, full) }

type pathCrumb struct {
	label string
	path  string
}

func pathCrumbs(p string) []pathCrumb {
	src := remotepath.Crumbs(p)
	out := make([]pathCrumb, len(src))
	for i, c := range src {
		out[i] = pathCrumb{label: c.Label, path: c.Path}
	}
	return out
}

func isMarkdownPath(p string) bool {
	low := strings.ToLower(p)
	return strings.HasSuffix(low, ".md") || strings.HasSuffix(low, ".markdown") || strings.HasSuffix(low, ".mdx")
}

func formatBytes(size int64) string {
	switch {
	case size < 1024:
		return fmt.Sprintf("%d B", size)
	case size < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(size)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(size)/(1024*1024))
	}
}
