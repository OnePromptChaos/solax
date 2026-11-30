package local

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type look struct {
	Theme        string  `json:"theme,omitempty"`
	SidebarWidth float32 `json:"sidebarWidth,omitempty"`
}

type shell struct {
	Location string `json:"location,omitempty"`
}

func discard(func()) {}

func appPath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "solax", "desktop", "app.json")
}

func readFile(t *testing.T, path string) file {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func flush(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTrip(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	s.Write("look", look{Theme: "paper", SidebarWidth: 300})
	s.SetProfile("work", "https://a")
	s.WriteProfile("shell", shell{Location: "/tasks/tsk_7"})
	flush(t, s)

	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("app.json mode = %v, %v", fi.Mode(), err)
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil || di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v, %v", di.Mode(), err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("tmp file stays: %v", err)
	}

	s2 := New(path, discard)
	var l look
	if !s2.Read("look", &l) || l != (look{Theme: "paper", SidebarWidth: 300}) {
		t.Fatalf("look = %+v", l)
	}
	var sh shell
	if s2.ReadProfile("shell", &sh) {
		t.Fatalf("profile section read with no active profile: %+v", sh)
	}
	s2.SetProfile("work", "https://a")
	if !s2.ReadProfile("shell", &sh) || sh.Location != "/tasks/tsk_7" {
		t.Fatalf("shell = %+v", sh)
	}
	if s2.Read("missing", &l) || s2.ReadProfile("missing", &sh) {
		t.Fatal("missing section reads as present")
	}
	var wrong int
	if s2.Read("look", &wrong) {
		t.Fatal("section decodes into the wrong type")
	}
}

func TestUnchangedWriteIsClean(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	s.Write("look", look{Theme: "paper"})
	s.SetProfile("work", "https://a")
	s.WriteProfile("shell", shell{Location: "/chat"})
	flush(t, s)

	s2 := New(path, discard)
	s2.Write("look", look{Theme: "paper"})
	s2.SetProfile("work", "https://a")
	s2.WriteProfile("shell", shell{Location: "/chat"})
	if s2.dirty || s2.timer != nil {
		t.Fatal("writing the saved values marks the store dirty")
	}
}

func TestGlobalAndProfileIsolation(t *testing.T) {
	s := New(appPath(t), discard)
	s.Write("look", look{Theme: "petal"})
	s.SetProfile("a", "https://a")
	s.WriteProfile("shell", shell{Location: "/tasks"})
	s.WriteProfile("look", look{Theme: "per-profile"})

	s.SetProfile("b", "https://b")
	var sh shell
	if s.ReadProfile("shell", &sh) {
		t.Fatalf("profile b reads a's shell: %+v", sh)
	}
	var l look
	if !s.Read("look", &l) || l.Theme != "petal" {
		t.Fatalf("global look in b = %+v", l)
	}
	s.WriteProfile("shell", shell{Location: "/agents"})

	s.SetProfile("a", "https://a")
	if !s.ReadProfile("shell", &sh) || sh.Location != "/tasks" {
		t.Fatalf("a's shell = %+v", sh)
	}
	l = look{}
	if !s.ReadProfile("look", &l) || l.Theme != "per-profile" {
		t.Fatalf("a's look = %+v", l)
	}
	if !s.Read("look", &l) || l.Theme != "petal" {
		t.Fatalf("global look = %+v", l)
	}
	if name, server := s.Profile(); name != "a" || server != "https://a" {
		t.Fatalf("Profile() = %q %q", name, server)
	}
}

func TestServerChangeDeletesSections(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	s.SetProfile("a", "https://old")
	s.WriteProfile("shell", shell{Location: "/tasks/tsk_1"})
	s.SetProfile("b", "https://b")
	s.WriteProfile("shell", shell{Location: "/agents"})
	flush(t, s)

	s2 := New(path, discard)
	s2.SetProfile("a", "https://new")
	var sh shell
	if s2.ReadProfile("shell", &sh) {
		t.Fatalf("section stays after server change: %+v", sh)
	}
	s2.WriteProfile("shell", shell{Location: "/chat"})
	s2.SetProfile("a", "https://new")
	if !s2.ReadProfile("shell", &sh) || sh.Location != "/chat" {
		t.Fatalf("same server deletes sections: %+v", sh)
	}
	flush(t, s2)

	f := readFile(t, path)
	if f.Profiles["a"].Server != "https://new" {
		t.Fatalf("saved server = %q", f.Profiles["a"].Server)
	}
	if string(f.Profiles["b"].Sections["shell"]) == "" {
		t.Fatal("server change of a deletes b")
	}
}

func TestNoProfileIgnoresWrites(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	s.SetProfile("", "")
	s.WriteProfile("shell", shell{Location: "/tasks"})
	var sh shell
	if s.ReadProfile("shell", &sh) {
		t.Fatalf("read under no profile: %+v", sh)
	}
	if s.dirty || s.timer != nil {
		t.Fatal("write under no profile marks the store dirty")
	}

	s.SetProfile("a", "https://a")
	s.WriteProfile("shell", shell{Location: "/agents"})
	s.SetProfile("", "")
	if s.ReadProfile("shell", &sh) {
		t.Fatalf("no profile reads a's section: %+v", sh)
	}
	flush(t, s)
	if _, ok := readFile(t, path).Profiles[""]; ok {
		t.Fatal(`app.json has a profile named ""`)
	}
}

func TestKeepAndDeleteProfiles(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	for _, name := range []string{"a", "b", "c", "d"} {
		s.SetProfile(name, "https://"+name)
		s.WriteProfile("shell", shell{Location: "/" + name})
	}
	flush(t, s)

	s2 := New(path, discard)
	s2.KeepProfiles([]string{"b", "c", "e"})
	s2.DeleteProfile("c")
	s2.DeleteProfile("missing")
	flush(t, s2)

	f := readFile(t, path)
	var names []string
	for name := range f.Profiles {
		names = append(names, name)
	}
	if !slices.Equal(names, []string{"b"}) {
		t.Fatalf("profiles = %v", names)
	}
}

func TestDebouncedWriteGoesThroughPost(t *testing.T) {
	path := appPath(t)
	posted := make(chan func(), 8)
	s := New(path, func(fn func()) { posted <- fn })
	s.Write("look", look{Theme: "a"})
	s.Write("look", look{Theme: "b"})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("app.json written before the timer: %v", err)
	}

	select {
	case fn := <-posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("timer did not post the save")
	}
	s.saves.Wait()
	var l look
	if err := json.Unmarshal(readFile(t, path).Global["look"], &l); err != nil || l.Theme != "b" {
		t.Fatalf("saved look = %+v, %v", l, err)
	}
	if s.dirty || s.seq != 1 {
		t.Fatalf("after save dirty = %v seq = %d", s.dirty, s.seq)
	}
	flush(t, s)
}

func TestFlushWinsOverOlderWrite(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	s.Write("look", look{Theme: "old"})
	s.encode()
	oldSeq, old := s.seq, s.last

	s.Write("look", look{Theme: "new"})
	flush(t, s)
	if err := s.write(oldSeq, old); err != nil {
		t.Fatal(err)
	}

	var l look
	if err := json.Unmarshal(readFile(t, path).Global["look"], &l); err != nil || l.Theme != "new" {
		t.Fatalf("saved look = %+v, %v", l, err)
	}
	if s.written != oldSeq+1 {
		t.Fatalf("written = %d, want %d", s.written, oldSeq+1)
	}
}

func TestFlushWritesLastSave(t *testing.T) {
	path := appPath(t)
	s := New(path, discard)
	s.Write("look", look{Theme: "a"})
	s.encode()
	flush(t, s)
	var l look
	if err := json.Unmarshal(readFile(t, path).Global["look"], &l); err != nil || l.Theme != "a" {
		t.Fatalf("saved look = %+v, %v", l, err)
	}
}

func TestNoPathStartsNothing(t *testing.T) {
	s := New("", func(func()) { t.Error("post called with no path") })
	s.Write("look", look{Theme: "paper"})
	s.SetProfile("a", "https://a")
	s.WriteProfile("shell", shell{Location: "/tasks"})
	s.KeepProfiles(nil)
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if s.timer != nil || s.dirty || s.seq != 0 || s.last != nil {
		t.Fatalf("no-path store started work: timer %v dirty %v seq %d", s.timer, s.dirty, s.seq)
	}
	var l look
	if !s.Read("look", &l) || l.Theme != "paper" {
		t.Fatalf("in-memory look = %+v", l)
	}
}
