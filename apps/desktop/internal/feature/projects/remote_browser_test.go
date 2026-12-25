package projects

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRecentFoldersAreUniqueAndLimitedPerMachine(t *testing.T) {
	saved := recentFolders{}
	rememberRecentFolder(&saved, "mac", "~/one")
	rememberRecentFolder(&saved, "mac", "~/two")
	rememberRecentFolder(&saved, "mac", "~/three")
	rememberRecentFolder(&saved, "mac", "~/four")
	rememberRecentFolder(&saved, "spark", "~/spark")
	rememberRecentFolder(&saved, "mac", "~/two")
	if got, want := saved.Machines["mac"], []string{"~/two", "~/four", "~/three"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("mac recents = %#v, want %#v", got, want)
	}
	if got := saved.Machines["spark"]; len(got) != 1 || got[0] != "~/spark" {
		t.Fatalf("spark recents = %#v", got)
	}
}

func TestRecentFoldersStore(t *testing.T) {
	store := local.New(filepath.Join(t.TempDir(), "app.json"), func(fn func()) { fn() })
	store.SetProfile("default", "http://server")
	saved := recentFolders{}
	rememberRecentFolder(&saved, "mac", "~/codes")
	writeRecentFolders(store, saved)
	got := readRecentFolders(store)
	if len(got.Machines["mac"]) != 1 || got.Machines["mac"][0] != "~/codes" {
		t.Fatalf("stored recents = %#v", got.Machines)
	}
}

func TestFilterHiddenEntries(t *testing.T) {
	entries := []protocol.DirectoryEntry{{Name: ".git", IsDirectory: true}, {Name: "src", IsDirectory: true}, {Name: "README.md", IsDirectory: false}}
	visible := filterHiddenDirectories(entries, false)
	if len(visible) != 1 || visible[0].Name != "src" {
		t.Fatalf("visible directories = %#v", visible)
	}
	allDirs := filterHiddenDirectories(entries, true)
	if len(allDirs) != 2 {
		t.Fatalf("all directories = %#v", allDirs)
	}
}

func TestDirectoryPaginationOffset(t *testing.T) {
	if got := nextDirectoryOffset(0, 50); got != 50 {
		t.Fatalf("offset = %d", got)
	}
	if got := nextDirectoryOffset(-1, -5); got != 0 {
		t.Fatalf("negative offset = %d", got)
	}
}

func TestBrowserPathNormalizesHomeAndTrailingSlash(t *testing.T) {
	machine := protocol.Machine{ID: "mac"}
	for input, want := range map[string]string{"": "~", "~/": "~", "~/codes/": "~/codes", "/": "/", "/tmp/": "/tmp"} {
		if got := browserPath(machine, input); got != want {
			t.Errorf("browserPath(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestBrowserSegments(t *testing.T) {
	got := browserSegments("~/codes/OnePromptChaos/solax")
	if len(got) != 4 || got[0].path != "~" || got[3].path != "~/codes/OnePromptChaos/solax" {
		t.Fatalf("segments = %#v", got)
	}
	long := browserSegments("/a/b/c/d/e/f")
	if len(long) != 5 || long[1].label != "…" {
		t.Fatalf("long segments = %#v", long)
	}
}

func TestBrowserErrorMapping(t *testing.T) {
	for _, test := range []struct {
		status int
		want   browserStatus
	}{
		{400, browserNotFound}, {403, browserDenied}, {404, browserNotFound}, {503, browserOffline},
	} {
		if got := mapBrowserError(&client.Error{Status: test.status}); got != test.want {
			t.Errorf("status %d = %q, want %q", test.status, got, test.want)
		}
	}
	if got := mapBrowserError(remote.ErrNoClient); got != browserOffline {
		t.Fatalf("no client = %q", got)
	}
	if got := mapBrowserError(errors.New("network")); got != browserOffline {
		t.Fatalf("network = %q", got)
	}
}

func TestBrowserKeepsCachedListingOffline(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(remote.Snapshot{Machines: []protocol.Machine{{ID: "mac", State: protocol.MachineApproved, Online: false}}})
	b := newFolderBrowser(rem, nil)
	b.machine.Set("mac")
	b.cwd.Set("~")
	b.cache[b.key()] = directoryCache{entries: []protocol.DirectoryEntry{{Name: "cached", IsDirectory: true}}}
	b.load(false)
	if b.status.Peek() != browserOffline {
		t.Fatalf("status = %q", b.status.Peek())
	}
	if got := b.entries.Peek(); len(got) != 1 || got[0].Name != "cached" {
		t.Fatalf("cached entries = %#v", got)
	}
}

func TestBrowserUseSetsPathAndPersistsRecentFolder(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(remote.Snapshot{Machines: []protocol.Machine{{ID: "mac", State: protocol.MachineApproved, Online: false}}})
	store := local.New(filepath.Join(t.TempDir(), "app.json"), func(fn func()) { fn() })
	store.SetProfile("default", "http://server")
	b := newFolderBrowser(rem, store)
	b.machine.Set("mac")
	b.cwd.Set("~")
	b.cache[b.key()] = directoryCache{entries: []protocol.DirectoryEntry{{Name: "codes", IsDirectory: true}}}
	var used string
	b.Open("mac", "~", func(path string) { used = path })
	b.choose(0)
	b.use()
	if used != "~/codes" {
		t.Fatalf("used path = %q", used)
	}
	got := readRecentFolders(store)
	if len(got.Machines["mac"]) != 1 || got.Machines["mac"][0] != "~/codes" {
		t.Fatalf("recent folders = %#v", got.Machines)
	}
}
