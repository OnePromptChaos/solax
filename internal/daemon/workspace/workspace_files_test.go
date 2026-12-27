package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

func writeWorkspaceFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func entryPaths(entries []protocol.WorkspaceFileEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		if e.IsDirectory {
			out[i] = e.Path + "/"
		} else {
			out[i] = e.Path
		}
	}
	return out
}

func TestListWorkspaceFilesGitRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	repo := t.TempDir()
	canonRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "init", "-b", "main")
	writeWorkspaceFile(t, repo, ".gitignore", "*.log\nignored_dir/\n")
	writeWorkspaceFile(t, repo, "README.md", "# Solax\n")
	writeWorkspaceFile(t, repo, "src/main.go", "package main\n")
	writeWorkspaceFile(t, repo, "src/deleted.go", "package main\n")
	writeWorkspaceFile(t, repo, "src/staged_deleted.go", "package main\n")
	writeWorkspaceFile(t, repo, "build/tracked.sh", "#!/bin/sh\n")
	writeWorkspaceFile(t, repo, "docs/with space/笔记.md", "hello\n")
	writeWorkspaceFile(t, repo, "sub/.gitignore", "*.tmp\n")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "initial")

	if err := os.Remove(filepath.Join(repo, "src", "deleted.go")); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "rm", "src/staged_deleted.go")

	writeWorkspaceFile(t, repo, "src/untracked.go", "package main\n")
	writeWorkspaceFile(t, repo, "debug.log", "ignored\n")
	writeWorkspaceFile(t, repo, "ignored_dir/secret.txt", "ignored\n")
	writeWorkspaceFile(t, repo, "sub/keep.go", "package sub\n")
	writeWorkspaceFile(t, repo, "sub/drop.tmp", "ignored\n")
	writeWorkspaceFile(t, repo, "node_modules/pkg/index.js", "ignored\n")
	writeWorkspaceFile(t, repo, "dist/bundle.js", "ignored\n")
	writeWorkspaceFile(t, repo, ".next/trace", "ignored\n")
	writeWorkspaceFile(t, repo, "build/untracked_out.bin", "ignored\n")
	writeWorkspaceFile(t, repo, "target/debug/app", "ignored\n")
	writeWorkspaceFile(t, repo, ".pnpm-store/v3/file", "ignored\n")

	res, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != canonRepo {
		t.Fatalf("root = %q, want %q", res.Root, canonRepo)
	}
	if res.Truncated {
		t.Fatalf("unexpected truncated result: %+v", res)
	}
	want := []string{
		".gitignore",
		"README.md",
		"build/tracked.sh",
		"src/main.go",
		"src/untracked.go",
		"sub/.gitignore",
		"sub/keep.go",
		"docs/with space/笔记.md",
	}
	if got := entryPaths(res.Entries); !slices.Equal(got, want) {
		t.Fatalf("entries = %v\nwant    = %v", got, want)
	}

	withDirs, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{
		Path:        repo,
		IncludeDirs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantWithDirs := []string{
		".gitignore",
		"README.md",
		"build/",
		"docs/",
		"src/",
		"sub/",
		"build/tracked.sh",
		"docs/with space/",
		"src/main.go",
		"src/untracked.go",
		"sub/.gitignore",
		"sub/keep.go",
		"docs/with space/笔记.md",
	}
	if got := entryPaths(withDirs.Entries); !slices.Equal(got, wantWithDirs) {
		t.Fatalf("entries with dirs = %v\nwant              = %v", got, wantWithDirs)
	}

	subDir := filepath.Join(repo, "sub")
	canonSub, err := filepath.EvalSymlinks(subDir)
	if err != nil {
		t.Fatal(err)
	}
	subRes, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{Path: subDir})
	if err != nil {
		t.Fatal(err)
	}
	if subRes.Root != canonSub {
		t.Fatalf("subdir root = %q, want %q", subRes.Root, canonSub)
	}
	if got := entryPaths(subRes.Entries); !slices.Equal(got, []string{".gitignore", "keep.go"}) {
		t.Fatalf("subdir entries = %v", got)
	}
}

func TestListWorkspaceFilesGitUnbornHeadAndConflictDedup(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	emptyRepo := t.TempDir()
	runGitTest(t, emptyRepo, "init", "-b", "main")
	writeWorkspaceFile(t, emptyRepo, "hello.txt", "hi\n")
	res, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{Path: emptyRepo})
	if err != nil {
		t.Fatal(err)
	}
	if got := entryPaths(res.Entries); !slices.Equal(got, []string{"hello.txt"}) {
		t.Fatalf("unborn repo entries = %v", got)
	}

	conflictRepo := t.TempDir()
	runGitTest(t, conflictRepo, "init", "-b", "main")
	writeWorkspaceFile(t, conflictRepo, "conflict.txt", "base\n")
	runGitTest(t, conflictRepo, "add", ".")
	runGitTest(t, conflictRepo, "commit", "-m", "base")
	runGitTest(t, conflictRepo, "checkout", "-b", "side")
	writeWorkspaceFile(t, conflictRepo, "conflict.txt", "side\n")
	runGitTest(t, conflictRepo, "commit", "-am", "side")
	runGitTest(t, conflictRepo, "checkout", "main")
	writeWorkspaceFile(t, conflictRepo, "conflict.txt", "main\n")
	runGitTest(t, conflictRepo, "commit", "-am", "main")
	mergeCmd := exec.Command("git", "-C", conflictRepo, "merge", "side")
	mergeCmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Solax", "GIT_AUTHOR_EMAIL=solax@example.com",
		"GIT_COMMITTER_NAME=Solax", "GIT_COMMITTER_EMAIL=solax@example.com",
	)
	_ = mergeCmd.Run()

	conflictRes, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{Path: conflictRepo})
	if err != nil {
		t.Fatal(err)
	}
	if got := entryPaths(conflictRes.Entries); !slices.Equal(got, []string{"conflict.txt"}) {
		t.Fatalf("conflict dedup entries = %v, want [conflict.txt]", got)
	}
}

func TestListWorkspaceFilesNonGitWalk(t *testing.T) {
	root := t.TempDir()
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, root, "top.txt", "top")
	writeWorkspaceFile(t, root, "pkg/code.go", "package pkg")
	writeWorkspaceFile(t, root, "pkg/sub/deep.go", "package sub")
	for _, skipped := range []string{
		".git/HEAD",
		"node_modules/a/index.js",
		".hg/store",
		".svn/entries",
		"dist/out.js",
		"build/out.bin",
		"target/app",
		".next/cache.json",
		".cache/item",
		"__pycache__/mod.pyc",
		".pnpm-store/pkg",
	} {
		writeWorkspaceFile(t, root, skipped, "skip")
	}

	if err := os.Symlink(root, filepath.Join(root, "pkg", "loop-parent")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(root, "loop-self")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing.txt"), filepath.Join(root, "broken-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "top.txt"), filepath.Join(root, "linked.txt")); err != nil {
		t.Fatal(err)
	}

	res, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{
		Path:        root,
		IncludeDirs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != canonRoot || res.Truncated {
		t.Fatalf("res = %+v", res)
	}
	want := []string{
		"linked.txt",
		"pkg/",
		"top.txt",
		"pkg/code.go",
		"pkg/sub/",
		"pkg/sub/deep.go",
	}
	if got := entryPaths(res.Entries); !slices.Equal(got, want) {
		t.Fatalf("walk entries = %v\nwant         = %v", got, want)
	}
}

func TestScanWorkspaceWalkCap(t *testing.T) {
	root := t.TempDir()
	for i := range 12 {
		writeWorkspaceFile(t, root, fmt.Sprintf("f%02d.txt", i), "x")
	}
	paths, truncated, err := scanWorkspaceWalk(context.Background(), root, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(paths) != 5 {
		t.Fatalf("len=%d truncated=%v, want 5 true", len(paths), truncated)
	}
}

func TestListWorkspaceFilesQueryRanking(t *testing.T) {
	scan := buildWorkspaceScan([]string{
		"a/b/foo",
		"foo",
		"sub/foo_bar.go",
		"sub/my_foo_util.go",
		"foo_dir/alpha.go",
		"foo_dir/nested/beta.go",
		"x/foo_segment/item.go",
		"z/f_x_o_y_o.txt",
		"unrelated.go",
		"docs/中文说明.md",
	}, false)

	res := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:  "/repo",
		Query: "FOO",
	})
	want := []string{
		"foo",
		"a/b/foo",
		"sub/foo_bar.go",
		"sub/my_foo_util.go",
		"foo_dir/alpha.go",
		"foo_dir/nested/beta.go",
		"x/foo_segment/item.go",
		"z/f_x_o_y_o.txt",
	}
	if got := entryPaths(res.Entries); !slices.Equal(got, want) {
		t.Fatalf("ranked = %v\nwant   = %v", got, want)
	}

	drill := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:        "/repo",
		Query:       "foo_dir/",
		IncludeDirs: true,
	})
	wantDrill := []string{
		"foo_dir/alpha.go",
		"foo_dir/nested/",
		"foo_dir/nested/beta.go",
	}
	if got := entryPaths(drill.Entries); !slices.Equal(got, wantDrill) {
		t.Fatalf("drill = %v\nwant  = %v", got, wantDrill)
	}

	unicodeRes := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:  "/repo",
		Query: "中文",
	})
	if got := entryPaths(unicodeRes.Entries); !slices.Equal(got, []string{"docs/中文说明.md"}) {
		t.Fatalf("unicode = %v", got)
	}
}

func TestListWorkspaceFilesDotSlashQueryPrefix(t *testing.T) {
	scan := buildWorkspaceScan([]string{
		".gitignore",
		"README.md",
		"src/main.go",
		"src/sub/util.go",
	}, true)

	empty := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:        "/repo",
		IncludeDirs: true,
		Limit:       100,
	})
	for _, q := range []string{"./", " ./ ", "././"} {
		got := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
			Path:        "/repo",
			Query:       q,
			IncludeDirs: true,
			Limit:       100,
		})
		if !slices.Equal(got.Entries, empty.Entries) || !got.Truncated {
			t.Fatalf("query %q = %+v, want %+v", q, got, empty)
		}
	}

	drill := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:        "/repo",
		Query:       "./src/",
		IncludeDirs: true,
	})
	if got := entryPaths(drill.Entries); !slices.Equal(got, []string{"src/main.go", "src/sub/", "src/sub/util.go"}) {
		t.Fatalf("query ./src/ = %v", got)
	}

	dotfile := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:  "/repo",
		Query: "./.gitignore",
	})
	if got := entryPaths(dotfile.Entries); !slices.Equal(got, []string{".gitignore"}) {
		t.Fatalf("query ./.gitignore = %v", got)
	}

	bareDot := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{
		Path:  "/repo",
		Query: ".",
	})
	if len(bareDot.Entries) == 0 || bareDot.Entries[0].Path != ".gitignore" {
		t.Fatalf("query . = %+v, want .gitignore first", bareDot.Entries)
	}
}

func TestListWorkspaceFilesLimitsAndTruncation(t *testing.T) {
	paths := make([]string, 5100)
	for i := range paths {
		paths[i] = fmt.Sprintf("f%04d.txt", i)
	}
	scan := buildWorkspaceScan(paths, false)

	emptyDefault := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{Path: "/repo"})
	if len(emptyDefault.Entries) != defaultEmptyQueryLimit || !emptyDefault.Truncated {
		t.Fatalf("empty default = len %d truncated %v", len(emptyDefault.Entries), emptyDefault.Truncated)
	}

	queryDefault := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{Path: "/repo", Query: "f"})
	if len(queryDefault.Entries) != defaultQueryLimit || !queryDefault.Truncated {
		t.Fatalf("query default = len %d truncated %v", len(queryDefault.Entries), queryDefault.Truncated)
	}

	hardCapped := selectWorkspaceFiles("/repo", scan, protocol.WorkspaceFilesRequest{Path: "/repo", Limit: 99999})
	if len(hardCapped.Entries) != maxWorkspaceFilesLimit || !hardCapped.Truncated {
		t.Fatalf("hard cap = len %d truncated %v", len(hardCapped.Entries), hardCapped.Truncated)
	}

	smallScan := buildWorkspaceScan([]string{"a.go", "b.go"}, false)
	exact := selectWorkspaceFiles("/repo", smallScan, protocol.WorkspaceFilesRequest{Path: "/repo", Limit: 2})
	if len(exact.Entries) != 2 || exact.Truncated {
		t.Fatalf("exact fit = %+v", exact)
	}
	cut := selectWorkspaceFiles("/repo", smallScan, protocol.WorkspaceFilesRequest{Path: "/repo", Limit: 1})
	if len(cut.Entries) != 1 || !cut.Truncated {
		t.Fatalf("cut = %+v", cut)
	}

	truncatedScan := buildWorkspaceScan([]string{"only.go"}, true)
	propagated := selectWorkspaceFiles("/repo", truncatedScan, protocol.WorkspaceFilesRequest{Path: "/repo", Query: "only"})
	if len(propagated.Entries) != 1 || !propagated.Truncated {
		t.Fatalf("propagated truncation = %+v", propagated)
	}
}

func TestWorkspaceFileCacheTTLAndSingleflightAndErrors(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var calls atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 4)
	var failNext atomic.Bool
	failNext.Store(true)

	cache := newWorkspaceFileCache(clock, func(_ context.Context, _ string) (*workspaceScan, error) {
		n := calls.Add(1)
		if failNext.Swap(false) {
			return nil, errors.New("transient failure")
		}
		if n == 2 {
			started <- struct{}{}
			<-gate
		}
		return buildWorkspaceScan([]string{fmt.Sprintf("scan-%d.go", n)}, false), nil
	}, 10*time.Second, 2)

	if _, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root}, cache); err == nil {
		t.Fatal("expected initial scan error")
	}

	var wg sync.WaitGroup
	results := make([]protocol.WorkspaceFilesResult, 3)
	errsOut := make([]error, 3)
	for i := range 3 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errsOut[idx] = listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root}, cache)
		}(i)
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(gate)
	wg.Wait()

	for i := range 3 {
		if errsOut[i] != nil {
			t.Fatalf("waiter %d err = %v", i, errsOut[i])
		}
		if got := entryPaths(results[i].Entries); !slices.Equal(got, []string{"scan-2.go"}) {
			t.Fatalf("waiter %d entries = %v", i, got)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("scan calls = %d, want 2 (1 error + 1 deduped)", calls.Load())
	}

	advance(9 * time.Second)
	cached, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root}, cache)
	if err != nil || !slices.Equal(entryPaths(cached.Entries), []string{"scan-2.go"}) || calls.Load() != 2 {
		t.Fatalf("expected cache hit: res=%+v err=%v calls=%d", cached, err, calls.Load())
	}

	advance(2 * time.Second)
	refreshed, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root}, cache)
	if err != nil || !slices.Equal(entryPaths(refreshed.Entries), []string{"scan-3.go"}) || calls.Load() != 3 {
		t.Fatalf("expected cache refresh: res=%+v err=%v calls=%d", refreshed, err, calls.Load())
	}

	root2 := t.TempDir()
	root3 := t.TempDir()
	advance(1 * time.Second)
	if _, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root2}, cache); err != nil {
		t.Fatal(err)
	}
	advance(1 * time.Second)
	if _, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root3}, cache); err != nil {
		t.Fatal(err)
	}
	if _, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root}, cache); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 6 {
		t.Fatalf("eviction scan calls = %d, want 6", calls.Load())
	}
}

func TestWorkspaceFileCacheSingleflightCallerCancelDoesNotPoisonWaiter(t *testing.T) {
	root := t.TempDir()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	cache := newWorkspaceFileCache(time.Now, func(_ context.Context, _ string) (*workspaceScan, error) {
		started <- struct{}{}
		<-release
		return buildWorkspaceScan([]string{"shared.go"}, false), nil
	}, 10*time.Second, 4)

	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh1 := make(chan error, 1)
	go func() {
		_, err := listWorkspaceFilesWithCache(ctx1, protocol.WorkspaceFilesRequest{Path: root}, cache)
		errCh1 <- err
	}()
	<-started

	resCh2 := make(chan protocol.WorkspaceFilesResult, 1)
	errCh2 := make(chan error, 1)
	go func() {
		res, err := listWorkspaceFilesWithCache(context.Background(), protocol.WorkspaceFilesRequest{Path: root}, cache)
		resCh2 <- res
		errCh2 <- err
	}()
	time.Sleep(15 * time.Millisecond)
	cancel1()
	if err := <-errCh1; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller 1 err = %v, want context.Canceled", err)
	}
	close(release)
	if err := <-errCh2; err != nil {
		t.Fatalf("caller 2 err = %v", err)
	}
	if got := entryPaths((<-resCh2).Entries); !slices.Equal(got, []string{"shared.go"}) {
		t.Fatalf("caller 2 entries = %v", got)
	}
}

func TestSplitGitNULTruncatedDropsPartialEntry(t *testing.T) {
	raw := []byte("a.go\x00b/c.go\x00partial_na")
	got := splitGitNUL(raw, true)
	if !slices.Equal(got, []string{"a.go", "b/c.go"}) {
		t.Fatalf("truncated split = %v", got)
	}
	if got := splitGitNUL([]byte("no_nul_at_all"), true); len(got) != 0 {
		t.Fatalf("no nul truncated = %v", got)
	}
}

func TestScanWorkspaceGitCapWithOthers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "main")
	writeWorkspaceFile(t, repo, "a.go", "package a\n")
	writeWorkspaceFile(t, repo, "b.go", "package a\n")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "initial")
	writeWorkspaceFile(t, repo, "c.go", "package a\n")

	paths, truncated, ok, err := scanWorkspaceGit(context.Background(), repo, 2)
	if err != nil || !ok || !truncated || len(paths) != 2 {
		t.Fatalf("scanWorkspaceGit = len %d truncated %v ok %v err %v", len(paths), truncated, ok, err)
	}
}

func TestListWorkspaceFilesValidationAndErrors(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, req := range []protocol.WorkspaceFilesRequest{
		{Path: "relative/dir"},
		{Path: dir + "\n"},
		{Path: filePath},
		{Path: dir, Limit: -1},
		{Path: dir, Query: strings.Repeat("a", maxWorkspaceQueryLen+1)},
		{Path: dir, Query: "bad\nquery"},
	} {
		if _, err := ListWorkspaceFiles(context.Background(), req); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("req %+v: err = %v, want ErrInvalid", req, err)
		}
	}

	if _, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{Path: filepath.Join(dir, "missing")}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("missing path err = %v, want ErrNotFound", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ListWorkspaceFiles(ctx, protocol.WorkspaceFilesRequest{Path: dir}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}

	if os.Geteuid() != 0 {
		noPerm := filepath.Join(dir, "locked")
		if err := os.Mkdir(noPerm, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noPerm, 0o755) })
		if _, err := ListWorkspaceFiles(context.Background(), protocol.WorkspaceFilesRequest{Path: noPerm}); !errors.Is(err, ErrFilePermission) {
			t.Fatalf("unreadable dir err = %v, want ErrFilePermission", err)
		}
	}
}
