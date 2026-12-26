package remotepath

import (
	"slices"
	"strings"

	"github.com/austiecodes/solax/pkg/protocol"
)

type Crumb struct {
	Label string
	Path  string
}

func Clean(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "~/" {
		return "~"
	}
	if p != "/" {
		p = strings.TrimRight(p, "/")
		if p == "" {
			return "/"
		}
	}
	return p
}

func Normalize(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~/" {
		return "~"
	}
	if p != "/" {
		p = strings.TrimRight(p, "/")
		if p == "" {
			return "/"
		}
	}
	return p
}

func Join(parent, name string) string {
	parent = Clean(parent)
	name = strings.TrimLeft(name, "/")
	if name == "" {
		return parent
	}
	if parent == "/" {
		return "/" + name
	}
	return parent + "/" + name
}

func Parent(p string) string {
	p = Clean(p)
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

func Base(p string) string {
	p = Clean(p)
	if p == "/" || p == "~" {
		return p
	}
	if at := strings.LastIndexByte(p, '/'); at >= 0 {
		return p[at+1:]
	}
	return p
}

func FileName(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	return Base(p)
}

func Rel(root, full string) (string, bool) {
	root = Clean(root)
	full = Clean(full)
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

func StripHome(p string) (string, bool) {
	if p == "~" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return rest, true
	}
	for _, base := range []string{"/Users/", "/home/"} {
		if rest, ok := strings.CutPrefix(p, base); ok {
			if rest == "" {
				return "", false
			}
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				return rest[slash+1:], true
			}
			return "", true
		}
	}
	if p == "/root" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(p, "/root/"); ok {
		return rest, true
	}
	return "", false
}

func WithinRoot(target, root string) bool {
	return target == root ||
		(root == "/" && strings.HasPrefix(target, "/")) ||
		strings.HasPrefix(target, root+"/")
}

func WithinRelative(targetRel, rootRel string) bool {
	if rootRel == "" {
		return true
	}
	return targetRel == rootRel || strings.HasPrefix(targetRel, rootRel+"/")
}

func Crumbs(p string) []Crumb {
	p = Clean(p)
	if p == "/" || p == "~" {
		return []Crumb{{Label: p, Path: p}}
	}
	base := "/"
	rest := strings.TrimPrefix(p, "/")
	if strings.HasPrefix(p, "~/") {
		base = "~"
		rest = strings.TrimPrefix(p, "~/")
	}
	out := []Crumb{{Label: base, Path: base}}
	cur := base
	for _, part := range strings.Split(rest, "/") {
		if part == "" {
			continue
		}
		cur = Join(cur, part)
		out = append(out, Crumb{Label: part, Path: cur})
	}
	return out
}

func MatchProjects(projects []protocol.Project, machineID, targetPath string) []protocol.Project {
	target := Normalize(targetPath)
	if target == "" {
		return nil
	}
	targetRel, targetHasHome := StripHome(target)
	type scoredProject struct {
		proj  protocol.Project
		score int
	}
	var scored []scoredProject
	for _, pr := range projects {
		if pr.MachineID != machineID {
			continue
		}
		root := Normalize(pr.Path)
		if root == "" {
			continue
		}
		exact := WithinRoot(target, root)
		rootRel, rootHasHome := StripHome(root)
		relMatch := targetHasHome && rootHasHome && WithinRelative(targetRel, rootRel)
		if !exact && !relMatch {
			continue
		}
		depth := len(root)
		if root == "/" {
			depth = 0
		} else if rootHasHome {
			depth = len(rootRel) + 10
		}
		score := depth * 2
		if exact {
			score++
		}
		scored = append(scored, scoredProject{proj: pr, score: score})
	}
	if len(scored) == 0 {
		return nil
	}
	slices.SortStableFunc(scored, func(a, b scoredProject) int {
		return b.score - a.score
	})
	out := make([]protocol.Project, len(scored))
	for i, sp := range scored {
		out[i] = sp.proj
	}
	return out
}
