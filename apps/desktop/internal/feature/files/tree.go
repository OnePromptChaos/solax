package files

import (
	"slices"
	"strings"

	"github.com/austiecodes/solax/pkg/protocol"
)

type treeRowKind int

const (
	treeRowDir treeRowKind = iota
	treeRowFile
	treeRowLoading
	treeRowError
	treeRowLoadMore
	treeRowEmpty
)

type treeRow struct {
	key        string
	machineID  string
	kind       treeRowKind
	path       string
	parentPath string
	name       string
	depth      int
	guides     []bool
	isLast     bool
	expanded   bool
	loading    bool
	size       int64
	gitStatus  string
	gitDirty   bool
	errMsg     string
}

func treeRowsEqual(a, b []treeRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key || a[i].machineID != b[i].machineID || a[i].kind != b[i].kind ||
			a[i].path != b[i].path || a[i].parentPath != b[i].parentPath || a[i].name != b[i].name ||
			a[i].depth != b[i].depth || a[i].expanded != b[i].expanded || a[i].loading != b[i].loading ||
			a[i].size != b[i].size || a[i].gitStatus != b[i].gitStatus || a[i].gitDirty != b[i].gitDirty ||
			a[i].errMsg != b[i].errMsg || a[i].isLast != b[i].isLast || !slices.Equal(a[i].guides, b[i].guides) {
			return false
		}
	}
	return true
}

type dirState struct {
	entries []protocol.DirectoryEntry
	hasMore bool
	loading bool
	loaded  bool
	status  remoteStatus
	errText string
}

type treeOptions struct {
	machineID      string
	root           string
	showHidden     bool
	compactFolders bool
	filter         string
	dirCache       map[dirKey]dirState
	expanded       map[string]bool
	gitStatus      map[string]string
	gitDirtyDirs   map[string]bool
}

func sortEntriesFoldersFirst(entries []protocol.DirectoryEntry) []protocol.DirectoryEntry {
	out := slices.Clone(entries)
	slices.SortStableFunc(out, func(a, b protocol.DirectoryEntry) int {
		if a.IsDirectory != b.IsDirectory {
			if a.IsDirectory {
				return -1
			}
			return 1
		}
		al, bl := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if c := strings.Compare(al, bl); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

func visibleEntries(entries []protocol.DirectoryEntry, showHidden bool) []protocol.DirectoryEntry {
	sorted := sortEntriesFoldersFirst(entries)
	if showHidden {
		return sorted
	}
	out := make([]protocol.DirectoryEntry, 0, len(sorted))
	for _, e := range sorted {
		if strings.HasPrefix(e.Name, ".") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func buildGitIndex(displayRoot string, st protocol.GitStatusResult) (byPath map[string]string, dirtyDirs map[string]bool) {
	if !st.IsRepo || len(st.Changes) == 0 || st.Root == "" {
		return nil, nil
	}
	byPath = make(map[string]string, len(st.Changes)*2)
	dirtyDirs = map[string]bool{}
	mark := func(abs, stopRoot, code string) {
		if prev, ok := byPath[abs]; !ok || gitStatusPriority(code) > gitStatusPriority(prev) {
			byPath[abs] = code
		}
		cur := parentRemotePath(abs)
		for cur != "" {
			dirtyDirs[cur] = true
			if cur == stopRoot || cur == "/" || cur == "~" {
				break
			}
			next := parentRemotePath(cur)
			if next == cur {
				break
			}
			cur = next
		}
	}
	displayRoot = cleanRemotePath(displayRoot)
	for _, ch := range st.Changes {
		mark(joinRemotePath(st.Root, ch.Path), st.Root, ch.Status)
		if displayRoot != "" && displayRoot != st.Root {
			if rel, ok := strings.CutPrefix(ch.Path, st.Prefix); ok && rel != "" {
				mark(joinRemotePath(displayRoot, rel), displayRoot, ch.Status)
			}
		}
	}
	return byPath, dirtyDirs
}

func gitStatusPriority(code string) int {
	switch code {
	case "U":
		return 5
	case "D":
		return 4
	case "M":
		return 3
	case "R", "C":
		return 2
	case "A", "?":
		return 1
	default:
		return 0
	}
}

func projectTreeRows(opts treeOptions) []treeRow {
	if opts.machineID == "" || opts.root == "" {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(opts.filter))
	var rows []treeRow

	var walk func(dirPath string, depth int, guides []bool)
	walk = func(dirPath string, depth int, guides []bool) {
		keyPrefix := opts.machineID + "\x00"
		st, ok := opts.dirCache[dirKey{machineID: opts.machineID, path: dirPath}]
		if !ok || (st.loading && !st.loaded && len(st.entries) == 0) {
			rows = append(rows, treeRow{
				key: keyPrefix + "loading:" + dirPath, machineID: opts.machineID, kind: treeRowLoading, parentPath: dirPath,
				depth: depth, guides: slices.Clone(guides), isLast: true,
			})
			return
		}
		if st.status != statusReady && st.status != statusLoading && len(st.entries) == 0 {
			rows = append(rows, treeRow{
				key: keyPrefix + "err:" + dirPath, machineID: opts.machineID, kind: treeRowError, parentPath: dirPath,
				depth: depth, guides: slices.Clone(guides), isLast: true, errMsg: st.errText,
			})
			return
		}
		entries := visibleEntries(st.entries, opts.showHidden)
		if q != "" {
			entries = filterMatchingEntries(opts, dirPath, entries, q)
		}
		if len(entries) == 0 {
			if depth == 0 {
				rows = append(rows, treeRow{
					key: keyPrefix + "empty:" + dirPath, machineID: opts.machineID, kind: treeRowEmpty, parentPath: dirPath,
					depth: depth, guides: slices.Clone(guides), isLast: true,
				})
			}
			return
		}

		for i, entry := range entries {
			isLast := i == len(entries)-1 && !st.hasMore
			fullPath := joinRemotePath(dirPath, entry.Name)
			if entry.IsDirectory {
				label := entry.Name
				tailPath := fullPath
				// Compact single-child directory chains (Orca / VS Code Compact Folders).
				if opts.compactFolders && q == "" {
					for opts.expanded[tailPath] {
						childState, loaded := opts.dirCache[dirKey{machineID: opts.machineID, path: tailPath}]
						if !loaded || childState.loading || childState.hasMore || childState.status != statusReady {
							break
						}
						children := visibleEntries(childState.entries, opts.showHidden)
						if len(children) != 1 || !children[0].IsDirectory {
							break
						}
						label += "/" + children[0].Name
						tailPath = joinRemotePath(tailPath, children[0].Name)
					}
				}
				exp := opts.expanded[tailPath]
				childState := opts.dirCache[dirKey{machineID: opts.machineID, path: tailPath}]
				rows = append(rows, treeRow{
					key:        keyPrefix + "dir:" + tailPath,
					machineID:  opts.machineID,
					kind:       treeRowDir,
					path:       tailPath,
					parentPath: dirPath,
					name:       label,
					depth:      depth,
					guides:     slices.Clone(guides),
					isLast:     isLast,
					expanded:   exp,
					loading:    exp && childState.loading && !childState.loaded,
					gitDirty:   opts.gitDirtyDirs[tailPath],
				})
				if exp {
					childGuides := append(slices.Clone(guides), !isLast)
					walk(tailPath, depth+1, childGuides)
				}
				continue
			}

			rows = append(rows, treeRow{
				key:        keyPrefix + "file:" + fullPath,
				machineID:  opts.machineID,
				kind:       treeRowFile,
				path:       fullPath,
				parentPath: dirPath,
				name:       entry.Name,
				depth:      depth,
				guides:     slices.Clone(guides),
				isLast:     isLast,
				size:       entry.Size,
				gitStatus:  opts.gitStatus[fullPath],
			})
		}

		if st.hasMore {
			rows = append(rows, treeRow{
				key: keyPrefix + "more:" + dirPath, machineID: opts.machineID, kind: treeRowLoadMore, parentPath: dirPath,
				depth: depth, guides: slices.Clone(guides), isLast: true, loading: st.loading,
			})
		}
	}

	walk(opts.root, 0, nil)
	return rows
}

func filterMatchingEntries(opts treeOptions, dirPath string, entries []protocol.DirectoryEntry, q string) []protocol.DirectoryEntry {
	out := make([]protocol.DirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		if strings.Contains(strings.ToLower(entry.Name), q) {
			out = append(out, entry)
			continue
		}
		if entry.IsDirectory {
			childPath := joinRemotePath(dirPath, entry.Name)
			if opts.expanded[childPath] && hasCachedMatch(opts, childPath, q) {
				out = append(out, entry)
			}
		}
	}
	return out
}

func hasCachedMatch(opts treeOptions, dirPath, q string) bool {
	st, ok := opts.dirCache[dirKey{machineID: opts.machineID, path: dirPath}]
	if !ok {
		return false
	}
	for _, entry := range visibleEntries(st.entries, opts.showHidden) {
		if strings.Contains(strings.ToLower(entry.Name), q) {
			return true
		}
		if entry.IsDirectory {
			childPath := joinRemotePath(dirPath, entry.Name)
			if opts.expanded[childPath] && hasCachedMatch(opts, childPath, q) {
				return true
			}
		}
	}
	return false
}
