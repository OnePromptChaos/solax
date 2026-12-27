package workspace

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	workspaceGitTimeout      = 5 * time.Second
	workspaceScanTimeout     = 10 * time.Second
	workspaceGitMaxBytes     = 16 << 20
	maxWorkspaceScanEntries  = 50000
	workspaceCacheTTL        = 10 * time.Second
	maxWorkspaceCacheEntries = 32
	defaultEmptyQueryLimit   = 2000
	defaultQueryLimit        = 100
	maxWorkspaceFilesLimit   = 5000
	maxWorkspaceQueryLen     = 1024
)

const (
	rankFuzzy = iota + 1
	rankPathContains
	rankPathPrefix
	rankBaseContains
	rankBasePrefix
	rankBaseExact
)

var (
	errScanLimitReached = errors.New("workspace scan limit reached")

	gitIgnoredUntrackedDirs = map[string]struct{}{
		".git":         {},
		"node_modules": {},
		".next":        {},
		"dist":         {},
		"build":        {},
		"target":       {},
		".pnpm-store":  {},
	}

	walkSkippedDirs = map[string]struct{}{
		".git":         {},
		"node_modules": {},
		".hg":          {},
		".svn":         {},
		"dist":         {},
		"build":        {},
		"target":       {},
		".next":        {},
		".cache":       {},
		"__pycache__":  {},
		".pnpm-store":  {},
	}

	defaultWorkspaceFileCache = newWorkspaceFileCache(time.Now, scanWorkspace, workspaceCacheTTL, maxWorkspaceCacheEntries)
)

type indexedEntry struct {
	entry     protocol.WorkspaceFileEntry
	lowerPath string
	lowerBase string
	depth     int
}

type workspaceScan struct {
	files     []indexedEntry
	dirs      []indexedEntry
	truncated bool
	expiresAt time.Time
}

type workspaceScanCall struct {
	done chan struct{}
	scan *workspaceScan
	err  error
}

type workspaceFileCache struct {
	mu       sync.Mutex
	entries  map[string]*workspaceScan
	inflight map[string]*workspaceScanCall
	now      func() time.Time
	scan     func(context.Context, string) (*workspaceScan, error)
	ttl      time.Duration
	maxSize  int
}

func newWorkspaceFileCache(now func() time.Time, scan func(context.Context, string) (*workspaceScan, error), ttl time.Duration, maxSize int) *workspaceFileCache {
	return &workspaceFileCache{
		entries:  map[string]*workspaceScan{},
		inflight: map[string]*workspaceScanCall{},
		now:      now,
		scan:     scan,
		ttl:      ttl,
		maxSize:  maxSize,
	}
}

func (c *workspaceFileCache) get(ctx context.Context, root string) (*workspaceScan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.mu.Lock()
	now := c.now()
	if cached, ok := c.entries[root]; ok {
		if now.Before(cached.expiresAt) {
			c.mu.Unlock()
			return cached, nil
		}
		delete(c.entries, root)
	}
	if call, ok := c.inflight[root]; ok {
		c.mu.Unlock()
		return waitScanCall(ctx, call)
	}
	call := &workspaceScanCall{done: make(chan struct{})}
	c.inflight[root] = call
	c.mu.Unlock()

	go func() {
		scanCtx, cancel := context.WithTimeout(context.Background(), workspaceScanTimeout)
		defer cancel()
		scanned, err := c.scan(scanCtx, root)

		c.mu.Lock()
		delete(c.inflight, root)
		if err == nil && scanned != nil {
			now := c.now()
			scanned.expiresAt = now.Add(c.ttl)
			c.storeLocked(root, scanned, now)
		}
		call.scan = scanned
		call.err = err
		close(call.done)
		c.mu.Unlock()
	}()

	return waitScanCall(ctx, call)
}

func (c *workspaceFileCache) storeLocked(root string, scanned *workspaceScan, now time.Time) {
	for k, v := range c.entries {
		if !now.Before(v.expiresAt) {
			delete(c.entries, k)
		}
	}
	if _, exists := c.entries[root]; !exists && c.maxSize > 0 && len(c.entries) >= c.maxSize {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.entries {
			if oldestKey == "" || v.expiresAt.Before(oldestTime) || (v.expiresAt.Equal(oldestTime) && k < oldestKey) {
				oldestKey = k
				oldestTime = v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[root] = scanned
}

func waitScanCall(ctx context.Context, call *workspaceScanCall) (*workspaceScan, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-call.done:
		return call.scan, call.err
	}
}

func ListWorkspaceFiles(ctx context.Context, req protocol.WorkspaceFilesRequest) (protocol.WorkspaceFilesResult, error) {
	return listWorkspaceFilesWithCache(ctx, req, defaultWorkspaceFileCache)
}

func listWorkspaceFilesWithCache(ctx context.Context, req protocol.WorkspaceFilesRequest, cache *workspaceFileCache) (protocol.WorkspaceFilesResult, error) {
	var out protocol.WorkspaceFilesResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !validAbsPath(req.Path) || req.Limit < 0 || len(req.Query) > maxWorkspaceQueryLen || strings.IndexFunc(req.Query, unicode.IsControl) >= 0 {
		return out, errs.ErrInvalid
	}
	root, err := resolveWorkspaceRoot(req.Path)
	if err != nil {
		return out, err
	}
	scan, err := cache.get(ctx, root)
	if err != nil {
		return out, err
	}
	return selectWorkspaceFiles(root, scan, req), nil
}

func resolveWorkspaceRoot(raw string) (string, error) {
	if !validAbsPath(raw) {
		return "", errs.ErrInvalid
	}
	cleaned := filepath.Clean(raw)
	info, err := os.Stat(cleaned)
	if err != nil {
		return "", mapFileError(err)
	}
	if !info.IsDir() {
		return "", errs.ErrInvalid
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", mapFileError(err)
	}
	dir, err := os.Open(resolved)
	if err != nil {
		return "", mapFileError(err)
	}
	_ = dir.Close()
	return resolved, nil
}

func scanWorkspace(ctx context.Context, root string) (*workspaceScan, error) {
	if paths, truncated, ok, err := scanWorkspaceGit(ctx, root, maxWorkspaceScanEntries); err != nil {
		return nil, err
	} else if ok {
		return buildWorkspaceScan(paths, truncated), nil
	}
	paths, truncated, err := scanWorkspaceWalk(ctx, root, maxWorkspaceScanEntries)
	if err != nil {
		return nil, err
	}
	return buildWorkspaceScan(paths, truncated), nil
}

func scanWorkspaceGit(ctx context.Context, root string, maxEntries int) ([]string, bool, bool, error) {
	gitCtx, cancel := context.WithTimeout(ctx, workspaceGitTimeout)
	defer cancel()

	cachedRaw, cachedTrunc, err := runGitCapped(gitCtx, root, workspaceGitMaxBytes, "ls-files", "--cached", "-z")
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		return nil, false, false, nil
	}

	var (
		othersRaw    []byte
		othersTrunc  bool
		othersErr    error
		deletedRaw   []byte
		deletedTrunc bool
		deletedErr   error
	)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		deletedRaw, deletedTrunc, deletedErr = runGitCapped(gitCtx, root, workspaceGitMaxBytes, "ls-files", "--deleted", "-z")
	}()
	othersRaw, othersTrunc, othersErr = runGitCapped(gitCtx, root, workspaceGitMaxBytes, "ls-files", "--others", "--exclude-standard", "-z")
	wg.Wait()

	if othersErr != nil || deletedErr != nil {
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		return nil, false, false, nil
	}

	deleted := make(map[string]struct{})
	for _, rawPath := range splitGitNUL(deletedRaw, deletedTrunc) {
		if p, ok := normalizeWorkspacePath(rawPath, nil); ok {
			deleted[p] = struct{}{}
		}
	}

	paths := make([]string, 0, 256)
	seen := make(map[string]struct{}, 256)
	truncated := cachedTrunc || othersTrunc

	appendPaths := func(raw []byte, rawTrunc bool, skipDeleted bool, ignoredDirs map[string]struct{}) {
		for _, item := range splitGitNUL(raw, rawTrunc) {
			p, ok := normalizeWorkspacePath(item, ignoredDirs)
			if !ok {
				continue
			}
			if skipDeleted {
				if _, isDel := deleted[p]; isDel {
					continue
				}
			}
			if _, exists := seen[p]; exists {
				continue
			}
			if len(paths) >= maxEntries {
				truncated = true
				return
			}
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
	}

	appendPaths(cachedRaw, cachedTrunc, true, nil)
	appendPaths(othersRaw, othersTrunc, false, gitIgnoredUntrackedDirs)
	return paths, truncated, true, nil
}

func splitGitNUL(raw []byte, truncated bool) []string {
	if truncated {
		if last := bytes.LastIndexByte(raw, 0); last >= 0 {
			raw = raw[:last]
		} else {
			return nil
		}
	}
	if len(raw) == 0 {
		return nil
	}
	parts := bytes.Split(raw, []byte{0})
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		out = append(out, string(part))
	}
	return out
}

func scanWorkspaceWalk(ctx context.Context, root string, maxEntries int) ([]string, bool, error) {
	paths := make([]string, 0, 256)
	truncated := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if path == root {
				return mapFileError(walkErr)
			}
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		if d.IsDir() {
			if _, skip := walkSkippedDirs[d.Name()]; skip {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				return nil
			}
		} else if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		norm, ok := normalizeWorkspacePath(rel, nil)
		if !ok {
			return nil
		}
		if len(paths) >= maxEntries {
			truncated = true
			return errScanLimitReached
		}
		paths = append(paths, norm)
		return nil
	})
	if err != nil && !errors.Is(err, errScanLimitReached) {
		return nil, false, err
	}
	return paths, truncated, nil
}

func normalizeWorkspacePath(raw string, ignoredParentDirs map[string]struct{}) (string, bool) {
	if raw == "" || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", false
	}
	p := filepath.ToSlash(raw)
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	p = strings.TrimSuffix(p, "/")
	if p == "" || strings.HasPrefix(p, "/") {
		return "", false
	}
	if hasInvalidOrIgnoredSegment(p, ignoredParentDirs) {
		return "", false
	}
	return p, true
}

func hasInvalidOrIgnoredSegment(p string, ignoredParentDirs map[string]struct{}) bool {
	rest := p
	for {
		idx := strings.IndexByte(rest, '/')
		var seg string
		isParentDir := idx >= 0
		if isParentDir {
			seg = rest[:idx]
			rest = rest[idx+1:]
		} else {
			seg = rest
		}
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return true
		}
		if isParentDir && ignoredParentDirs != nil {
			if _, skip := ignoredParentDirs[seg]; skip {
				return true
			}
		}
		if !isParentDir {
			return false
		}
	}
}

func buildWorkspaceScan(filePaths []string, truncated bool) *workspaceScan {
	files := make([]indexedEntry, 0, len(filePaths))
	fileSet := make(map[string]struct{}, len(filePaths))
	dirSet := make(map[string]struct{})
	for _, p := range filePaths {
		files = append(files, newIndexedEntry(p, false))
		fileSet[p] = struct{}{}
		for cur := p; ; {
			idx := strings.LastIndexByte(cur, '/')
			if idx <= 0 {
				break
			}
			cur = cur[:idx]
			if _, exists := dirSet[cur]; exists {
				break
			}
			dirSet[cur] = struct{}{}
		}
	}
	dirs := make([]indexedEntry, 0, len(dirSet))
	for d := range dirSet {
		if _, isFile := fileSet[d]; isFile {
			continue
		}
		dirs = append(dirs, newIndexedEntry(d, true))
	}
	slices.SortFunc(files, compareIndexedEntry)
	slices.SortFunc(dirs, compareIndexedEntry)
	return &workspaceScan{
		files:     files,
		dirs:      dirs,
		truncated: truncated,
	}
}

func newIndexedEntry(path string, isDir bool) indexedEntry {
	lowerPath := strings.ToLower(path)
	lowerBase := lowerPath
	if idx := strings.LastIndexByte(lowerPath, '/'); idx >= 0 {
		lowerBase = lowerPath[idx+1:]
	}
	return indexedEntry{
		entry:     protocol.WorkspaceFileEntry{Path: path, IsDirectory: isDir},
		lowerPath: lowerPath,
		lowerBase: lowerBase,
		depth:     strings.Count(path, "/"),
	}
}

func compareIndexedEntry(a, b indexedEntry) int {
	if a.depth != b.depth {
		return cmp.Compare(a.depth, b.depth)
	}
	return strings.Compare(a.entry.Path, b.entry.Path)
}

func selectWorkspaceFiles(root string, scan *workspaceScan, req protocol.WorkspaceFilesRequest) protocol.WorkspaceFilesResult {
	query := strings.TrimSpace(req.Query)
	for strings.HasPrefix(query, "./") {
		query = strings.TrimSpace(query[2:])
	}
	limit := req.Limit
	if limit == 0 {
		if query == "" {
			limit = defaultEmptyQueryLimit
		} else {
			limit = defaultQueryLimit
		}
	}
	limit = min(limit, maxWorkspaceFilesLimit)

	if query == "" {
		entries, more := collectEmptyQuery(scan, req.IncludeDirs, limit)
		return protocol.WorkspaceFilesResult{
			Root:      root,
			Entries:   entries,
			Truncated: scan.truncated || more,
		}
	}
	entries, more := rankWorkspaceEntries(scan, query, req.IncludeDirs, limit)
	return protocol.WorkspaceFilesResult{
		Root:      root,
		Entries:   entries,
		Truncated: scan.truncated || more,
	}
}

func collectEmptyQuery(scan *workspaceScan, includeDirs bool, limit int) ([]protocol.WorkspaceFileEntry, bool) {
	if !includeDirs {
		n := min(limit, len(scan.files))
		out := make([]protocol.WorkspaceFileEntry, n)
		for i := range n {
			out[i] = scan.files[i].entry
		}
		return out, len(scan.files) > limit
	}
	total := len(scan.files) + len(scan.dirs)
	n := min(limit, total)
	out := make([]protocol.WorkspaceFileEntry, 0, n)
	fi, di := 0, 0
	for len(out) < n {
		switch {
		case fi >= len(scan.files):
			out = append(out, scan.dirs[di].entry)
			di++
		case di >= len(scan.dirs):
			out = append(out, scan.files[fi].entry)
			fi++
		case compareIndexedEntry(scan.files[fi], scan.dirs[di]) <= 0:
			out = append(out, scan.files[fi].entry)
			fi++
		default:
			out = append(out, scan.dirs[di].entry)
			di++
		}
	}
	return out, total > limit
}

type rankedMatch struct {
	entry protocol.WorkspaceFileEntry
	tier  int
	sub   int
	depth int
}

func rankWorkspaceEntries(scan *workspaceScan, query string, includeDirs bool, limit int) ([]protocol.WorkspaceFileEntry, bool) {
	lowerQuery := strings.ToLower(query)
	queryRunes := []rune(lowerQuery)
	hasSlash := strings.ContainsRune(lowerQuery, '/')

	var matches []rankedMatch
	scoreSlice := func(items []indexedEntry) {
		for _, item := range items {
			if tier, sub, ok := scoreWorkspaceEntry(item, lowerQuery, queryRunes, hasSlash); ok {
				matches = append(matches, rankedMatch{
					entry: item.entry,
					tier:  tier,
					sub:   sub,
					depth: item.depth,
				})
			}
		}
	}
	scoreSlice(scan.files)
	if includeDirs {
		scoreSlice(scan.dirs)
	}
	slices.SortFunc(matches, compareRankedMatch)
	more := len(matches) > limit
	if more {
		matches = matches[:limit]
	}
	out := make([]protocol.WorkspaceFileEntry, len(matches))
	for i, m := range matches {
		out[i] = m.entry
	}
	return out, more
}

func compareRankedMatch(a, b rankedMatch) int {
	if a.tier != b.tier {
		return cmp.Compare(b.tier, a.tier)
	}
	if a.sub != b.sub {
		return cmp.Compare(b.sub, a.sub)
	}
	if a.depth != b.depth {
		return cmp.Compare(a.depth, b.depth)
	}
	return strings.Compare(a.entry.Path, b.entry.Path)
}

func scoreWorkspaceEntry(item indexedEntry, lowerQuery string, queryRunes []rune, hasSlash bool) (int, int, bool) {
	if !hasSlash {
		if item.lowerBase == lowerQuery {
			return rankBaseExact, 0, true
		}
		if strings.HasPrefix(item.lowerBase, lowerQuery) {
			return rankBasePrefix, -len(item.lowerBase), true
		}
		if sub, ok := bestSubstringScore(item.lowerBase, lowerQuery); ok {
			return rankBaseContains, sub, true
		}
	}
	if strings.HasPrefix(item.lowerPath, lowerQuery) {
		sub := 0
		if len(item.lowerPath) == len(lowerQuery) {
			sub = 1
		}
		return rankPathPrefix, sub, true
	}
	if sub, ok := bestSubstringScore(item.lowerPath, lowerQuery); ok {
		return rankPathContains, sub, true
	}
	if !hasSlash {
		if sub, ok := fuzzySubsequenceScore(item.lowerBase, queryRunes); ok {
			return rankFuzzy, 2000 + sub, true
		}
	}
	if sub, ok := fuzzySubsequenceScore(item.lowerPath, queryRunes); ok {
		return rankFuzzy, sub, true
	}
	return 0, 0, false
}

func bestSubstringScore(target, sub string) (int, bool) {
	best := 0
	found := false
	offset := 0
	for {
		idx := strings.Index(target[offset:], sub)
		if idx < 0 {
			break
		}
		pos := offset + idx
		score := -pos
		if pos == 0 || isWordBoundaryByte(target[pos-1]) {
			score += 1000
		}
		if !found || score > best {
			best = score
			found = true
		}
		offset = pos + 1
		if offset >= len(target) {
			break
		}
	}
	return best, found
}

func fuzzySubsequenceScore(target string, query []rune) (int, bool) {
	if len(query) == 0 {
		return 0, false
	}
	qi := 0
	score := 0
	prevMatch := -2
	firstMatch := -1
	lastMatch := -1
	var prevRune rune
	runeIdx := 0
	for _, r := range target {
		if r == query[qi] {
			if firstMatch < 0 {
				firstMatch = runeIdx
			}
			if runeIdx == 0 || isWordBoundaryRune(prevRune) {
				score += 30
			}
			if runeIdx == prevMatch+1 {
				score += 25
			}
			prevMatch = runeIdx
			lastMatch = runeIdx
			qi++
			if qi == len(query) {
				break
			}
		}
		prevRune = r
		runeIdx++
	}
	if qi < len(query) {
		return 0, false
	}
	gaps := (lastMatch - firstMatch + 1) - len(query)
	score -= min(gaps, 500)
	return score, true
}

func isWordBoundaryByte(b byte) bool {
	return b == '/' || b == '_' || b == '-' || b == '.' || b == ' '
}

func isWordBoundaryRune(r rune) bool {
	return r == '/' || r == '_' || r == '-' || r == '.' || r == ' '
}
