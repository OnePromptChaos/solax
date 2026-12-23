package files

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestParseUnifiedDiffAndSplitRows(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/app.go b/app.go",
		"index 1111111..2222222 100644",
		"--- a/app.go",
		"+++ b/app.go",
		"@@ -1,4 +1,5 @@ package main",
		" package main",
		"-func old() {}",
		"+func next() {",
		"+    println(\"ok\")",
		"+}",
		" // end",
		"",
	}, "\n")
	parsed := parseUnifiedDiff(raw, "")
	if len(parsed) != 1 || parsed[0].path != "app.go" || parsed[0].additions != 3 || parsed[0].deletions != 1 {
		t.Fatalf("parsed = %+v", parsed)
	}
	rows := buildSplitRows(parsed[0].lines)
	// Expected rows: 1 hunk, 1 context, 3 paired del/add rows, 1 context = 6 rows.
	if len(rows) != 6 || !rows[0].hunk {
		t.Fatalf("split rows = %+v", rows)
	}
	if !rows[2].left.has || rows[2].left.kind != diffLineDel || rows[2].left.line != 2 ||
		!rows[2].right.has || rows[2].right.kind != diffLineAdd || rows[2].right.line != 2 {
		t.Fatalf("first paired row = %+v", rows[2])
	}
	if rows[3].left.has || !rows[3].right.has || rows[3].right.line != 3 {
		t.Fatalf("second paired row = %+v", rows[3])
	}
}

func TestProjectTreeRowsFoldersFirstCompactAndGitIndex(t *testing.T) {
	cache := map[dirKey]dirState{
		{machineID: "m1", path: "/repo"}: {
			loaded: true, status: statusReady,
			entries: []protocol.DirectoryEntry{
				{Name: "README.md", IsDirectory: false, Size: 120},
				{Name: ".env", IsDirectory: false, Size: 20},
				{Name: "src", IsDirectory: true},
				{Name: "cmd", IsDirectory: true},
			},
		},
		{machineID: "m1", path: "/repo/src"}: {
			loaded: true, status: statusReady,
			entries: []protocol.DirectoryEntry{
				{Name: "internal", IsDirectory: true},
			},
		},
		{machineID: "m1", path: "/repo/src/internal"}: {
			loaded: true, status: statusReady,
			entries: []protocol.DirectoryEntry{
				{Name: "main.go", IsDirectory: false, Size: 400},
			},
		},
	}
	gitByPath, dirtyDirs := buildGitIndex("~/repo", protocol.GitStatusResult{
		IsRepo: true, Root: "/home/user/repo",
		Changes: []protocol.GitFileChange{
			{Path: "src/internal/main.go", Status: "M"},
		},
	})
	if gitByPath["~/repo/src/internal/main.go"] != "M" || !dirtyDirs["~/repo/src"] {
		t.Fatalf("tilde path git mapping missing: %v %v", gitByPath, dirtyDirs)
	}
	gitByPath, dirtyDirs = buildGitIndex("/repo", protocol.GitStatusResult{
		IsRepo: true, Root: "/repo",
		Changes: []protocol.GitFileChange{
			{Path: "src/internal/main.go", Status: "M"},
		},
	})
	rows := projectTreeRows(treeOptions{
		machineID:      "m1",
		root:           "/repo",
		showHidden:     false,
		compactFolders: true,
		dirCache:       cache,
		expanded: map[string]bool{
			"/repo/src":          true,
			"/repo/src/internal": true,
		},
		gitStatus:    gitByPath,
		gitDirtyDirs: dirtyDirs,
	})
	var names []string
	for _, row := range rows {
		names = append(names, row.name)
	}
	// Folders first: cmd, compacted src/internal, child main.go, then README.md (.env hidden).
	want := []string{"cmd", "src/internal", "main.go", "README.md"}
	if !slices.Equal(names, want) {
		t.Fatalf("rows = %q, want %q", names, want)
	}
	if !rows[1].gitDirty || rows[2].gitStatus != "M" {
		t.Fatalf("git markers = dir:%v file:%q", rows[1].gitDirty, rows[2].gitStatus)
	}
}

func TestExplorerChangesFileAndDiffViews(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/directories"):
			_ = json.NewEncoder(w).Encode(protocol.DirectoryList{
				Entries: []protocol.DirectoryEntry{
					{Name: "internal", IsDirectory: true},
					{Name: "README.md", IsDirectory: false, Size: 42},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/README.md",
				Kind:         "text",
				MimeType:     "text/markdown",
				Size:         14,
				Permissions:  "-rw-r--r--",
				Content:      "# Solax\nhello\n",
			})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{
				IsRepo: true,
				Root:   "/repo",
				Branch: "main",
				Ahead:  1,
				Changes: []protocol.GitFileChange{
					{Path: "README.md", Status: "M", Additions: 2, Deletions: 1},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/git/diff"):
			_ = json.NewEncoder(w).Encode(protocol.GitDiffResult{
				Root:      "/repo",
				File:      "README.md",
				Additions: 2,
				Deletions: 1,
				Diff:      "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1,2 @@\n-# Old\n+# Solax\n+hello\n",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client: client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{
			{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true},
		},
	})

	var openedPanels, openedTabs []string
	p := New(
		rem,
		func(loc string) { openedPanels = append(openedPanels, loc) },
		func(loc string) { openedTabs = append(openedTabs, loc) },
		func() (protocol.Project, bool) {
			return protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}, true
		},
	)

	waitText := func(tt *ui.Tester, want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	// 1. Explorer loads remote directory and opens file in tab.
	expRt := ui.NewRouter(route.Files)
	expTT := ui.NewTester(func() { expRt.View(func(r *ui.Route) { p.ExplorerView(r) }) }, 420, 720)
	waitText(expTT, "README.md")
	if !expTT.HasText("internal") {
		t.Fatalf("explorer missing folder: %q", expTT.Texts())
	}
	if err := expTT.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	if len(openedTabs) != 1 || openedTabs[0] != route.FileTab("mch_1", "/repo/README.md") {
		t.Fatalf("opened tabs = %q", openedTabs)
	}

	// 2. Changes panel shows branch and modified file, clicking opens diff tab.
	chgRt := ui.NewRouter(route.Changes)
	chgTT := ui.NewTester(func() { chgRt.View(func(r *ui.Route) { p.ChangesView(r) }) }, 420, 720)
	waitText(chgTT, "main")
	if !chgTT.HasText("+2") || !chgTT.HasText("-1") {
		t.Fatalf("changes missing diff stats: %q", chgTT.Texts())
	}
	if err := chgTT.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	if len(openedTabs) != 2 || openedTabs[1] != route.DiffTab("mch_1", "/repo", "README.md", false) {
		t.Fatalf("opened tabs after diff click = %q", openedTabs)
	}

	// 3. File viewer renders content and switches between preview and source.
	fileRt := ui.NewRouter(route.FileTab("mch_1", "/repo/README.md"))
	fileTT := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 960, 720)
	waitText(fileTT, "hello")
	if err := fileTT.Click(locales.FilesSource()); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, fileTT, p, "file-main", "# Solax")

	// 4. Diff viewer renders unified diff and switches to split mode.
	diffRt := ui.NewRouter(route.DiffTab("mch_1", "/repo", "README.md", false))
	diffTT := ui.NewTester(func() { diffRt.View(func(r *ui.Route) { p.DiffView(r) }) }, 960, 720)
	waitText(diffTT, "# Old")
	if !diffTT.HasText("# Solax") {
		t.Fatalf("diff missing added line: %q", diffTT.Texts())
	}
	if err := diffTT.Click(locales.GitDiffSplit()); err != nil {
		t.Fatal(err)
	}
	waitText(diffTT, "# Solax")
	_ = openedPanels
}

func newTestRemote(t *testing.T, snap remote.Snapshot) (*remote.State, func()) {
	t.Helper()
	queue := make(chan func(), 64)
	rem := remote.New(func(fn func()) {
		queue <- fn
	})
	t.Cleanup(rem.Disconnect)
	rem.Seed(snap)
	drain := func() {
		for {
			select {
			case fn := <-queue:
				fn()
			default:
				return
			}
		}
	}
	return rem, drain
}

func checkFilesClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func TestParseUnifiedDiffDeletedAndFirstNonDeleted(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/gone.go b/gone.go",
		"deleted file mode 100644",
		"--- a/gone.go",
		"+++ /dev/null",
		"@@ -1 +0,0 @@",
		"-package gone",
		"diff --git a/app.go b/app.go",
		"--- a/app.go",
		"+++ b/app.go",
		"@@ -1 +1 @@",
		"-old",
		"+new",
		"",
	}, "\n")
	parsed := parseUnifiedDiff(raw, "")
	if len(parsed) != 2 {
		t.Fatalf("len(parsed) = %d, want 2", len(parsed))
	}
	if !parsed[0].deleted || parsed[0].path != "gone.go" {
		t.Fatalf("parsed[0] = %+v, want deleted gone.go", parsed[0])
	}
	if parsed[1].deleted || parsed[1].path != "app.go" {
		t.Fatalf("parsed[1] = %+v, want non-deleted app.go", parsed[1])
	}
	if got := firstNonDeletedDiffFile(parsed); got != "app.go" {
		t.Fatalf("firstNonDeletedDiffFile = %q, want app.go", got)
	}
}

func TestDiffSideBySideSingleFileFollowAndClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/git/diff"):
			var req protocol.GitDiffRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.File {
			case "app.go":
				_ = json.NewEncoder(w).Encode(protocol.GitDiffResult{
					Root: "/repo", File: "app.go", Additions: 1, Deletions: 1,
					Diff: "diff --git a/app.go b/app.go\n--- a/app.go\n+++ b/app.go\n@@ -1 +1 @@\n-oldAppLine\n+newAppLine\n",
				})
			case "util.go":
				_ = json.NewEncoder(w).Encode(protocol.GitDiffResult{
					Root: "/repo", File: "util.go", Additions: 1, Deletions: 0,
					Diff: "diff --git a/util.go b/util.go\n--- a/util.go\n+++ b/util.go\n@@ -1 +1,2 @@\n package main\n+newUtilLine\n",
				})
			default:
				http.NotFound(w, r)
			}
		case strings.HasSuffix(r.URL.Path, "/file"):
			var req protocol.FileReadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Path {
			case "/repo/app.go":
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/repo/app.go",
					Kind:         "text",
					MimeType:     "text/x-go",
					Size:         32,
					Permissions:  "-rw-r--r--",
					Content:      "package main\nfullAppOnlyLine\n",
				})
			case "/repo/util.go":
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/repo/util.go",
					Kind:         "text",
					MimeType:     "text/x-go",
					Size:         34,
					Permissions:  "-rw-r--r--",
					Content:      "package main\nfullUtilOnlyLine\n",
				})
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}},
	})

	p := New(rem, nil, nil, nil)
	diffRt := ui.NewRouter(route.DiffTab("mch_1", "/repo", "app.go", false))
	tt := ui.NewTester(func() { diffRt.View(func(r *ui.Route) { p.DiffView(r) }) }, 1100, 720)

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	waitText("oldAppLine")
	if st := p.editors.State("diff-side"); st != nil && st.Buffer != nil && strings.Contains(st.Buffer.String(), "fullAppOnlyLine") {
		t.Fatalf("side file rendered before toggle: %q", st.Buffer.String())
	}

	// Enable side-by-side file pane.
	if err := tt.Click(locales.FilesSideBySide()); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, tt, p, "diff-side", "fullAppOnlyLine")
	if !tt.HasText("oldAppLine") || !tt.HasText("newAppLine") {
		t.Fatalf("diff lines missing beside file: %q", tt.Texts())
	}

	// Verify left diff sits strictly to the left of right file editor, with no 3rd Read-only bar.
	diffRect, okDiff := tt.Find("oldAppLine")
	fileRect, okFile := tt.Find(locales.PromoteToTab())
	if !okDiff || !okFile || diffRect.X+diffRect.W > fileRect.X {
		t.Fatalf("expected diff on left and file on right: diff=%+v file=%+v", diffRect, fileRect)
	}
	if tt.HasText(locales.ProjectFilesReadOnly()) {
		t.Fatalf("unexpected legacy Read-only metadata bar rendered: %q", tt.Texts())
	}

	// Verify draggable split divider resizes panes and double-click resets to 50/50.
	tt.MoveTo(ui.Point{X: 550, Y: 300})
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorResizeColumn {
		t.Fatalf("divider hover cursor = %v, want resize-col", got)
	}
	tt.Drag(ui.Point{X: 550, Y: 300}, ui.Point{X: 660, Y: 300})
	tt.Frame()
	if got := p.diffSideRatio.Peek(); got <= 0.55 || got >= 0.65 {
		t.Fatalf("diffSideRatio after drag = %v, want ~0.6", got)
	}
	tt.ClickCount(ui.Point{X: 660, Y: 300}, 2)
	tt.Frame()
	if got := p.diffSideRatio.Peek(); got != 0.5 {
		t.Fatalf("diffSideRatio after double-click = %v, want 0.5", got)
	}

	// Verify narrow width wraps header controls without overlap.
	tt.Resize(540, 720)
	tt.Frame()
	stageRect, okStage := tt.Find(locales.GitWorkingTree())
	layoutRect, okLayout := tt.Find(locales.GitDiffUnified())
	sideRect, okSide := tt.Find(locales.FilesSideBySide())
	if !okStage || !okLayout || !okSide {
		t.Fatalf("header controls missing at narrow width: stage=%v layout=%v side=%v", okStage, okLayout, okSide)
	}
	if rectsOverlap(stageRect, layoutRect) || rectsOverlap(layoutRect, sideRect) || rectsOverlap(stageRect, sideRect) {
		t.Fatalf("header controls overlap at narrow width: stage=%+v layout=%+v side=%+v", stageRect, layoutRect, sideRect)
	}
	tt.Resize(1100, 720)
	tt.Frame()

	// Navigating to another single-file diff automatically follows on the right.
	diffRt.Push(route.DiffTab("mch_1", "/repo", "util.go", false))
	waitText("newUtilLine")
	waitCode(t, drain, tt, p, "diff-side", "fullUtilOnlyLine")

	// Closing the embedded side-by-side file pane leaves only the diff.
	if err := tt.Click(locales.Close()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, stillOpen := tt.AccessByRole(ui.RoleTextField, "util.go"); stillOpen || !tt.HasText("newUtilLine") {
		t.Fatalf("side file did not close cleanly: stillOpen=%v texts=%q", stillOpen, tt.Texts())
	}
	checkFilesClean(t, tt)
}

func TestDiffSideBySideAllChangesHeaderPick(t *testing.T) {
	allDiff := strings.Join([]string{
		"diff --git a/gone.go b/gone.go",
		"deleted file mode 100644",
		"--- a/gone.go",
		"+++ /dev/null",
		"@@ -1 +0,0 @@",
		"-goneLine",
		"diff --git a/alpha.go b/alpha.go",
		"--- a/alpha.go",
		"+++ b/alpha.go",
		"@@ -1 +1 @@",
		"-alphaOld",
		"+alphaNew",
		"diff --git a/beta.go b/beta.go",
		"--- a/beta.go",
		"+++ b/beta.go",
		"@@ -1 +1 @@",
		"-betaOld",
		"+betaNew",
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/git/diff"):
			_ = json.NewEncoder(w).Encode(protocol.GitDiffResult{
				Root: "/repo", Additions: 2, Deletions: 3, Diff: allDiff,
			})
		case strings.HasSuffix(r.URL.Path, "/file"):
			var req protocol.FileReadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Path {
			case "/repo/alpha.go":
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/repo/alpha.go", Kind: "text", Size: 20, Content: "alphaFullContent\n",
				})
			case "/repo/beta.go":
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/repo/beta.go", Kind: "text", Size: 20, Content: "betaFullContent\n",
				})
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
	})

	var openedTabs []string
	p := New(rem, nil, func(loc string) { openedTabs = append(openedTabs, loc) }, nil)
	diffRt := ui.NewRouter(route.DiffTab("mch_1", "/repo", "", false))
	tt := ui.NewTester(func() { diffRt.View(func(r *ui.Route) { p.DiffView(r) }) }, 1100, 720)

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	waitText("alphaNew")
	waitText("betaNew")

	// Toggling the header button with no file picked defaults to the first non-deleted file (alpha.go).
	if err := tt.Click(locales.FilesSideBySide()); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, tt, p, "diff-side", "alphaFullContent")

	// Clicking the side-file action on beta.go's header switches the right pane to beta.go.
	if err := tt.Click(locales.FilesOpenSideFile("beta.go")); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, tt, p, "diff-side", "betaFullContent")
	if !tt.HasText("alphaNew") || !tt.HasText("betaNew") {
		t.Fatalf("all-changes diff missing beside beta.go: %q", tt.Texts())
	}

	// Embedded header "Open in tab" promotes the side file to a main tab.
	if err := tt.Click(locales.PromoteToTab()); err != nil {
		t.Fatal(err)
	}
	if want := []string{route.FileTab("mch_1", "/repo/beta.go")}; !slices.Equal(openedTabs, want) {
		t.Fatalf("openedTabs = %q, want %q", openedTabs, want)
	}
	checkFilesClean(t, tt)
}

func TestOpenOnRightActions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/directories"):
			_ = json.NewEncoder(w).Encode(protocol.DirectoryList{
				Entries: []protocol.DirectoryEntry{{Name: "README.md", IsDirectory: false, Size: 14}},
			})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{
				IsRepo: true, Root: "/repo", Branch: "main",
				Changes: []protocol.GitFileChange{{Path: "README.md", Status: "M", Additions: 1}},
			})
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/README.md", Kind: "text", Size: 14, Content: "# Hello\n",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}},
	})

	var openedPanels []string
	p := New(rem, nil, nil, func() (protocol.Project, bool) {
		return protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}, true
	})
	p.SetOpenPanel(func(loc string) { openedPanels = append(openedPanels, loc) })

	waitText := func(tt *ui.Tester, want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	wantLoc := route.FileTab("mch_1", "/repo/README.md")

	// ExplorerView "Open on right".
	expRt := ui.NewRouter(route.Files)
	expTT := ui.NewTester(func() { expRt.View(func(r *ui.Route) { p.ExplorerView(r) }) }, 420, 720)
	waitText(expTT, "README.md")
	if err := expTT.Click(locales.FilesOpenOnRight()); err != nil {
		t.Fatal(err)
	}
	checkFilesClean(t, expTT)

	// ChangesView "Open on right".
	chgRt := ui.NewRouter(route.Changes)
	chgTT := ui.NewTester(func() { chgRt.View(func(r *ui.Route) { p.ChangesView(r) }) }, 420, 720)
	waitText(chgTT, "README.md")
	if err := chgTT.Click(locales.FilesOpenOnRight()); err != nil {
		t.Fatal(err)
	}
	checkFilesClean(t, chgTT)

	// FileView "Open on right".
	fileRt := ui.NewRouter(wantLoc)
	fileTT := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 960, 720)
	waitText(fileTT, "Hello")
	if err := fileTT.Click(locales.FilesOpenOnRight()); err != nil {
		t.Fatal(err)
	}
	checkFilesClean(t, fileTT)

	if want := []string{wantLoc, wantLoc, wantLoc}; !slices.Equal(openedPanels, want) {
		t.Fatalf("openedPanels = %q, want %q", openedPanels, want)
	}
}

func waitCode(t *testing.T, drain func(), tt *ui.Tester, p *Page, paneKey, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if st := p.editors.State(paneKey); st != nil && st.Buffer != nil && strings.Contains(st.Buffer.String(), want) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	got := ""
	if st := p.editors.State(paneKey); st != nil && st.Buffer != nil {
		got = st.Buffer.String()
	}
	t.Fatalf("timed out waiting for %q in code pane %q; got %q", want, paneKey, got)
}

func TestFileViewLineColJumpAndJumpStack(t *testing.T) {
	appSrc := "package main\n\nfunc main() {\n\thelper()\n}\n"
	utilSrc := "package main\n\nfunc helper() int {\n\treturn 42\n}\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/file") {
			http.NotFound(w, r)
			return
		}
		var req protocol.FileReadRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Path {
		case "/repo/app.go":
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/app.go", Kind: "text", MimeType: "text/x-go", Size: int64(len(appSrc)), Content: appSrc,
			})
		case "/repo/util.go":
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/util.go", Kind: "text", MimeType: "text/x-go", Size: int64(len(utilSrc)), Content: utilSrc,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
	})

	fileRt := ui.NewRouter(route.FileTabAt("mch_1", "/repo/app.go", 4, 2))
	p := New(rem, nil, func(loc string) { fileRt.Replace(loc) }, nil)
	tt := ui.NewTester(func() { fileRt.View(func(r *ui.Route) { p.FileView(r) }) }, 960, 720)
	defer tt.Close()

	waitCode(t, drain, tt, p, "file-main", "helper()")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 4 || col != 2 {
		t.Fatalf("initial line/col jump = (%d, %d, %v), want (4, 2, true)", line, col, ok)
	}

	// Simulate a definition jump from app.go:4:2 -> util.go:3:6.
	p.jumpTo("file-main", JumpLocation{MachineID: "mch_1", Path: "/repo/util.go", Line: 3, Col: 6})
	waitCode(t, drain, tt, p, "file-main", "func helper() int")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 3 || col != 6 {
		t.Fatalf("after jumpTo = (%d, %d, %v), want (3, 6, true)", line, col, ok)
	}

	// Header Jump Back button returns to app.go:4:2.
	if err := tt.Click(locales.FilesJumpBack()); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, tt, p, "file-main", "helper()")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 4 || col != 2 {
		t.Fatalf("after jump back = (%d, %d, %v), want (4, 2, true)", line, col, ok)
	}

	// Header Jump Forward button goes back to util.go:3:6.
	if err := tt.Click(locales.FilesJumpForward()); err != nil {
		t.Fatal(err)
	}
	waitCode(t, drain, tt, p, "file-main", "func helper() int")
	tt.Frame()
	if line, col, ok := p.editors.CursorLocation("file-main"); !ok || line != 3 || col != 6 {
		t.Fatalf("after jump forward = (%d, %d, %v), want (3, 6, true)", line, col, ok)
	}

	checkFilesClean(t, tt)
}

func TestExplorerLiveStreamingPreservesScrollAndOpensClickedFile(t *testing.T) {
	entries := make([]protocol.DirectoryEntry, 60)
	for i := range entries {
		entries[i] = protocol.DirectoryEntry{
			Name:        fmt.Sprintf("file_%02d.go", i),
			IsDirectory: false,
			Size:        int64(100 + i),
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/directories"):
			_ = json.NewEncoder(w).Encode(protocol.DirectoryList{Entries: entries})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{IsRepo: true, Root: "/repo", Branch: "main"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}},
	})

	var openedTabs []string
	p := New(rem, nil, func(loc string) { openedTabs = append(openedTabs, loc) }, func() (protocol.Project, bool) {
		return protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}, true
	})

	expRt := ui.NewRouter(route.Files)
	tt := ui.NewTester(func() { expRt.View(func(r *ui.Route) { p.ExplorerView(r) }) }, 420, 400)
	defer tt.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if tt.HasText("file_00.go") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("file_00.go") {
		t.Fatalf("initial file list did not load: %q", tt.Texts())
	}

	// Scroll down past the first page so file_45.go is squarely inside the viewport (not just overscan).
	for range 30 {
		tt.Scroll(ui.Point{X: 180, Y: 220}, 0, 60)
		tt.Frame()
		if r, ok := tt.Find("file_45.go"); ok && r.Y >= 120 && r.Y+r.H <= 360 {
			break
		}
	}
	rBefore, okBefore := tt.Find("file_45.go")
	if !okBefore || rBefore.Y < 120 || rBefore.Y+rBefore.H > 360 {
		t.Fatalf("failed to scroll file_45.go into viewport; rect=%+v ok=%v visible=%q", rBefore, okBefore, tt.Texts())
	}

	// Simulate rapid live updates from an active Codex session + unrelated Page bumps.
	for i := range 20 {
		rem.UpsertTask(protocol.Task{
			ID:        "tsk_live",
			ProjectID: "prj_1",
			Title:     fmt.Sprintf("Working step %d", i),
			State:     protocol.TaskRunning,
		})
		p.bump()
		drain()
		tt.Frame()
	}

	// Scroll position must remain intact and clicking file_45.go must open file_45.go.
	rAfter, okAfter := tt.Find("file_45.go")
	if !okAfter || rAfter != rBefore {
		t.Fatalf("live streaming moved/reset explorer scroll: before=%+v after=%+v (ok=%v)", rBefore, rAfter, okAfter)
	}
	if err := tt.Click("file_45.go"); err != nil {
		t.Fatal(err)
	}
	if want := []string{route.FileTab("mch_1", "/repo/file_45.go")}; !slices.Equal(openedTabs, want) {
		t.Fatalf("openedTabs = %q, want %q", openedTabs, want)
	}

	checkFilesClean(t, tt)
}

func TestExplorerKeepsScopeWhenActiveProjectBecomesEmptyOnFileOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/directories"):
			var req protocol.DirectoryRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Path {
			case "~/codes":
				_ = json.NewEncoder(w).Encode(protocol.DirectoryList{
					Entries: []protocol.DirectoryEntry{{Name: "codes-only.txt", Size: 10}},
				})
			case "~/codes/OnePromptChaos/solax":
				_ = json.NewEncoder(w).Encode(protocol.DirectoryList{
					Entries: []protocol.DirectoryEntry{{Name: "solax-only.go", Size: 20}},
				})
			default:
				http.NotFound(w, r)
			}
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{IsRepo: false})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	codesProj := protocol.Project{ID: "prj_codes", Name: "codes", MachineID: "mch_1", Path: "~/codes", Online: true}
	solaxProj := protocol.Project{ID: "prj_solax", Name: "solax", MachineID: "mch_1", Path: "~/codes/OnePromptChaos/solax", Online: true}
	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "local", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{codesProj, solaxProj},
	})

	activeSig := ui.NewSignal(solaxProj)
	hasActiveSig := ui.NewSignal(true)
	var openedTabs []string
	p := New(rem, nil, func(loc string) {
		openedTabs = append(openedTabs, loc)
		// Simulate main route switching to a route with no active project.
		hasActiveSig.Set(false)
	}, func() (protocol.Project, bool) {
		if !hasActiveSig.Get() {
			return protocol.Project{}, false
		}
		return activeSig.Get(), true
	})

	expRt := ui.NewRouter(route.Files)
	tt := ui.NewTester(func() { expRt.View(func(r *ui.Route) { p.ExplorerView(r) }) }, 420, 600)
	defer tt.Close()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	waitText("solax-only.go")
	if err := tt.Click("solax-only.go"); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		drain()
		tt.Frame()
	}

	// Scope must stay on solax instead of jumping to Projects()[0] (~/codes).
	if m, root := p.Scope(); m != "mch_1" || root != "~/codes/OnePromptChaos/solax" {
		t.Fatalf("scope jumped after file click: (%q, %q), want (mch_1, ~/codes/OnePromptChaos/solax)", m, root)
	}
	if !tt.HasText("solax-only.go") || tt.HasText("codes-only.txt") {
		t.Fatalf("explorer tree switched away from solax: %q", tt.Texts())
	}
	if want := []string{route.FileTab("mch_1", "~/codes/OnePromptChaos/solax/solax-only.go")}; !slices.Equal(openedTabs, want) {
		t.Fatalf("openedTabs = %q, want %q", openedTabs, want)
	}

	// Explicitly switching to another project still updates unpinned explorer scope.
	activeSig.Set(codesProj)
	hasActiveSig.Set(true)
	waitText("codes-only.txt")

	checkFilesClean(t, tt)
}

func TestExplorerSwitchingMachinesSamePathOpensCorrectMachine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/directories"):
			_ = json.NewEncoder(w).Encode(protocol.DirectoryList{
				Entries: []protocol.DirectoryEntry{{Name: "README.md", Size: 12}},
			})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{IsRepo: false})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client: client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{
			{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true},
			{ID: "mch_2", Name: "cw2", State: protocol.MachineApproved, Online: true},
		},
	})

	var openedTabs []string
	p := New(rem, nil, func(loc string) { openedTabs = append(openedTabs, loc) }, nil)
	expRt := ui.NewRouter(route.FilesAt("mch_1", "~"))
	tt := ui.NewTester(func() { expRt.View(func(r *ui.Route) { p.ExplorerView(r) }) }, 420, 600)
	defer tt.Close()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	waitText("README.md")
	if err := tt.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	// Switch to mch_2 with the exact same path "~" and click README.md again.
	expRt.Replace(route.FilesAt("mch_2", "~"))
	for range 10 {
		drain()
		tt.Frame()
		if m, _ := p.Scope(); m == "mch_2" && tt.HasText("README.md") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tt.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		route.FileTab("mch_1", "~/README.md"),
		route.FileTab("mch_2", "~/README.md"),
	}
	if !slices.Equal(openedTabs, want) {
		t.Fatalf("openedTabs = %q, want %q", openedTabs, want)
	}
	checkFilesClean(t, tt)
}

func TestFileViewSwitchingAcrossTaskTabsDoesNotShowStaleFile(t *testing.T) {
	alphaSrc := "package alpha\n\nfunc AlphaOnlySymbol() string { return \"ALPHA\" }\n"
	betaSrc := "package beta\n\nfunc BetaOnlySymbol() string { return \"BETA_DIFFERENT_LENGTH\" }\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/file") {
			http.NotFound(w, r)
			return
		}
		var req protocol.FileReadRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Path {
		case "/repo/alpha.go":
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/alpha.go", Kind: "text", MimeType: "text/x-go", Size: int64(len(alphaSrc)), Content: alphaSrc,
			})
		case "/repo/beta.go":
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/repo/beta.go", Kind: "text", MimeType: "text/x-go", Size: int64(len(betaSrc)), Content: betaSrc,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
	})

	rt := ui.NewRouter(route.FileTab("mch_1", "/repo/alpha.go"))
	rt.Transition = ui.PageNone
	p := New(rem, nil, func(loc string) { rt.Push(loc) }, nil)

	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			switch {
			case r.Match(route.File):
				p.FileView(r)
			case r.Match("/tasks/{id}"):
				ui.Text("Task " + r.Param("id"))
			}
		})
	}, 960, 640)
	defer tt.Close()

	// 1. Open alpha.go and capture rendered pixels.
	waitCode(t, drain, tt, p, "file-main", "AlphaOnlySymbol")
	tt.Frame()
	alphaImg := slices.Clone(tt.Image().Pix)
	if ink := codeViewInkPixels(tt.Image()); ink == 0 {
		t.Fatal("expected alpha.go editor to paint pixels")
	}

	// 2. Switch to a Codex task tab, then open beta.go.
	rt.Push("/tasks/tsk_1")
	tt.Frame()
	rt.Push(route.FileTab("mch_1", "/repo/beta.go"))
	waitCode(t, drain, tt, p, "file-main", "BetaOnlySymbol")

	// 3. Emit live task updates and page bumps; beta.go must stay displayed.
	for i := range 10 {
		rem.UpsertTask(protocol.Task{ID: "tsk_1", Title: fmt.Sprintf("Live %d", i), State: protocol.TaskRunning})
		p.bump()
		drain()
		tt.Frame()
	}
	if st := p.editors.State("file-main"); st == nil || !strings.Contains(st.Buffer.String(), "BetaOnlySymbol") {
		t.Fatalf("beta.go was overwritten by stale file: %v", st)
	}
	if bytes.Equal(tt.Image().Pix, alphaImg) {
		t.Fatal("rendered beta.go image unexpectedly identical to alpha.go")
	}

	// 4. Navigate back through task tab to alpha.go and emit live updates again.
	rt.Back()
	tt.Frame()
	rt.Back()
	waitCode(t, drain, tt, p, "file-main", "AlphaOnlySymbol")
	for i := range 10 {
		rem.UpsertTask(protocol.Task{ID: "tsk_1", Title: fmt.Sprintf("Back %d", i), State: protocol.TaskRunning})
		p.bump()
		drain()
		tt.Frame()
	}
	if st := p.editors.State("file-main"); st == nil || !strings.Contains(st.Buffer.String(), "AlphaOnlySymbol") {
		t.Fatalf("alpha.go after navigating back was overwritten by beta.go: %v", st)
	}
	if ink := codeViewInkPixels(tt.Image()); ink == 0 {
		t.Fatal("expected alpha.go editor to repaint after returning from another tab")
	}

	checkFilesClean(t, tt)
}

func TestUnifiedTwoBarFileHeaderAndConditionalNotice(t *testing.T) {
	agentsSrc := "# Repository Guidelines\n\nDesign a solid architecture easy to extend and scale.\n\n* Use Simplified Technical English.\n* Use conventional commits.\n"
	truncatedSrc := "package lsp\n\n// Manager coordinates workspace language servers.\ntype Manager struct{}\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			var req protocol.FileReadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if strings.HasSuffix(req.Path, "AGENTS.md") {
				_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
					AbsolutePath: "/Users/austie/codes/OnePromptChaos/solax/AGENTS.md",
					Kind:         "text",
					MimeType:     "text/markdown",
					Size:         443,
					Permissions:  "-rw-r--r--",
					Content:      agentsSrc,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/Users/austie/codes/OnePromptChaos/solax/internal/lsp/manager.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         1048576,
				Permissions:  "-rw-r--r--",
				Content:      truncatedSrc,
				Truncated:    true,
				NextOffset:   int64(len(truncatedSrc)),
			})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{
				IsRepo: true,
				Root:   "/Users/austie/codes/OnePromptChaos/solax",
				Branch: "main",
				Changes: []protocol.GitFileChange{
					{Path: "AGENTS.md", Status: "M", Additions: 2, Deletions: 1},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "AustiedeMacBook-Pro.local", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "/Users/austie/codes/OnePromptChaos/solax", Online: true}},
	})
	p := New(rem, nil, nil, func() (protocol.Project, bool) {
		return protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "/Users/austie/codes/OnePromptChaos/solax", Online: true}, true
	})
	p.loadGitStatus("mch_1", "/Users/austie/codes/OnePromptChaos/solax")

	rt := ui.NewRouter(route.FileTab("mch_1", "/Users/austie/codes/OnePromptChaos/solax/AGENTS.md"))
	tt := ui.NewTester(func() { rt.View(func(r *ui.Route) { p.FileView(r) }) }, 1040, 680)
	defer tt.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if tt.HasText("Repository Guidelines") && tt.HasText("443 B") && tt.HasText(locales.FilesDiffShort()) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("443 B") || !tt.HasText("›") || !tt.HasText("AGENTS.md") {
		t.Fatalf("expected compact breadcrumb separator, filename, and inline size 443 B: %q", tt.Texts())
	}
	if tt.HasText(locales.ProjectFilesReadOnly()) {
		t.Fatalf("permanent Read-only metadata bar must be removed: %q", tt.Texts())
	}
	// Uniform 24x24 icon buttons for Copy content and Copy path (no bulky text pills).
	copyPathRect, okPath := tt.Find(locales.FilesCopyPath())
	copyContentRect, okContent := tt.Find(locales.FilesCopyContent())
	if !okPath || !okContent || copyPathRect.W != 24 || copyPathRect.H != 24 || copyContentRect.W != 24 || copyContentRect.H != 24 {
		t.Fatalf("expected uniform 24x24 copy icon buttons: path=%+v content=%+v", copyPathRect, copyContentRect)
	}
	// Subtle Diff pill is present and clickable.
	if _, ok := tt.Find(locales.FilesViewDiff()); !ok {
		t.Fatalf("expected subtle Diff badge in header: %q", tt.Texts())
	}
	// Clicking Copy path copies absolute path and switches label to Copied.
	if err := tt.Click(locales.FilesCopyPath()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(locales.FilesCopied()); !ok {
		t.Fatalf("expected Copied tooltip after clicking Copy path: %q", tt.Texts())
	}

	// Navigating to a truncated file shows the thin conditional Load more notice bar.
	rt.Push(route.FileTab("mch_1", "/Users/austie/codes/OnePromptChaos/solax/internal/lsp/manager.go"))
	waitCode(t, drain, tt, p, "file-main", "type Manager struct")
	if !tt.HasText(locales.ProjectBrowseLoadMore()) {
		t.Fatalf("expected conditional truncated notice bar with Load more: %q", tt.Texts())
	}
	if tt.HasText(locales.ProjectFilesReadOnly()) {
		t.Fatalf("unexpected permanent Read-only chip on truncated file: %q", tt.Texts())
	}

	checkFilesClean(t, tt)
}
