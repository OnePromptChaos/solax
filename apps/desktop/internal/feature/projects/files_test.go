package projects

import (
	"testing"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestFilePaginationAndRangeHelpers(t *testing.T) {
	entries := []protocol.DirectoryEntry{{Name: ".env"}, {Name: "main.go", IsDirectory: false}, {Name: "internal", IsDirectory: true}}
	if got := filterHiddenEntries(entries, false); len(got) != 2 {
		t.Fatalf("hidden entries = %#v", got)
	}
	if got := fileRangeOffset(protocol.FileReadResult{Size: 30, NextOffset: 99}); got != 30 {
		t.Fatalf("range offset = %d", got)
	}
	if got := fileRangeOffset(protocol.FileReadResult{Size: 30, NextOffset: 10}); got != 10 {
		t.Fatalf("range offset = %d", got)
	}
	if got := appendFileContent("one", protocol.FileReadResult{Kind: "text", Content: "\ntwo"}); got != "one\ntwo" {
		t.Fatalf("content = %q", got)
	}
	if got := numberedLines("one\ntwo"); len(got) != 2 || got[1] != "two" {
		t.Fatalf("lines = %#v", got)
	}
}

func TestFileErrorMapping(t *testing.T) {
	for _, test := range []struct {
		status int
		want   fileStatus
	}{
		{400, fileNotFound}, {403, fileDenied}, {404, fileNotFound}, {503, fileOffline},
	} {
		if got := mapFileStatus(&client.Error{Status: test.status}); got != test.want {
			t.Errorf("status %d = %q, want %q", test.status, got, test.want)
		}
	}
}

func TestWithinProject(t *testing.T) {
	root := "~/codes/solax"
	for path, want := range map[string]bool{
		root:                          true,
		"~/codes/solax/internal":      true,
		"~/codes/solax-other":         false,
		"~/codes/other":               false,
		"/tmp/solax":                  false,
		"~/codes/solax/internal/x.go": true,
	} {
		if got := withinProject(path, root); got != want {
			t.Errorf("withinProject(%q, %q) = %v, want %v", path, root, got, want)
		}
	}
}

func TestFileViewerKeepsCachedListingOffline(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(remote.Snapshot{Machines: []protocol.Machine{{ID: "mac", State: protocol.MachineApproved, Online: false}}})
	v := newFileViewer(rem)
	v.machineID = "mac"
	v.root.Set("~/codes/solax")
	v.cwd.Set("~/codes/solax")
	v.cache[v.cwd.Peek()] = fileListingCache{entries: []protocol.DirectoryEntry{{Name: "main.go"}}}
	v.load(false)
	if v.status.Peek() != fileOffline {
		t.Fatalf("status = %q", v.status.Peek())
	}
	if got := v.entries.Peek(); len(got) != 1 || got[0].Name != "main.go" {
		t.Fatalf("cached entries = %#v", got)
	}
}
