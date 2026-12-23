package files

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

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

	rem := remote.New(func(fn func()) { fn() })
	t.Cleanup(rem.Disconnect)
	rem.Seed(remote.Snapshot{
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
	waitText(fileTT, "# Solax")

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
