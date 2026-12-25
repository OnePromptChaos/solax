package files

import (
	"fmt"
	"strings"
)

func cleanRemotePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "~/" {
		return "~"
	}
	if p != "/" {
		p = strings.TrimRight(p, "/")
	}
	return p
}

func joinRemotePath(parent, name string) string {
	parent = cleanRemotePath(parent)
	name = strings.TrimLeft(name, "/")
	if name == "" {
		return parent
	}
	if parent == "/" {
		return "/" + name
	}
	return parent + "/" + name
}

func parentRemotePath(p string) string {
	p = cleanRemotePath(p)
	if p == "/" || p == "~" {
		return p
	}
	at := strings.LastIndexByte(p, '/')
	if at < 0 {
		return p
	}
	if at == 0 {
		return "/"
	}
	return p[:at]
}

func baseRemoteName(p string) string {
	p = cleanRemotePath(p)
	if p == "/" || p == "~" {
		return p
	}
	if at := strings.LastIndexByte(p, '/'); at >= 0 {
		return p[at+1:]
	}
	return p
}

func relativeRemotePath(root, full string) (string, bool) {
	root = cleanRemotePath(root)
	full = cleanRemotePath(full)
	if full == root {
		return "", true
	}
	prefix := root + "/"
	if root == "/" {
		prefix = "/"
	}
	if rel, ok := strings.CutPrefix(full, prefix); ok {
		return rel, true
	}
	return "", false
}

type pathCrumb struct {
	label string
	path  string
}

func pathCrumbs(p string) []pathCrumb {
	p = cleanRemotePath(p)
	if p == "/" || p == "~" {
		return []pathCrumb{{label: p, path: p}}
	}
	base := "/"
	rest := strings.TrimPrefix(p, "/")
	if strings.HasPrefix(p, "~/") {
		base = "~"
		rest = strings.TrimPrefix(p, "~/")
	}
	out := []pathCrumb{{label: base, path: base}}
	cur := base
	for _, part := range strings.Split(rest, "/") {
		if part == "" {
			continue
		}
		cur = joinRemotePath(cur, part)
		out = append(out, pathCrumb{label: part, path: cur})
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
