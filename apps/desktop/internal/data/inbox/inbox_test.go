package inbox

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
)

func discard(func()) {}

func open(t *testing.T, path, profile string) (*local.Store, *State) {
	t.Helper()
	st := local.New(path, discard)
	st.SetProfile(profile, "https://"+profile)
	return st, New(st)
}

func flush(t *testing.T, st *local.Store) {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	seen := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

	st, in := open(t, path, "work")
	if !in.MarkUnread("tsk_b") || !in.MarkUnread("tsk_a") || !in.MarkUnread("tsk_c") {
		t.Fatal("MarkUnread of a new ID reports no change")
	}
	if in.MarkUnread("tsk_a") {
		t.Fatal("MarkUnread of an unread ID reports a change")
	}
	if !in.MarkRead("tsk_c") || in.MarkRead("tsk_c") || in.MarkRead("tsk_x") {
		t.Fatal("MarkRead reports the wrong change")
	}
	in.SetSeenAt(seen)
	flush(t, st)

	st2, in2 := open(t, path, "work")
	if got := in2.IDs(); !slices.Equal(got, []string{"tsk_a", "tsk_b"}) {
		t.Fatalf("IDs = %v", got)
	}
	if !in2.Unread("tsk_a") || in2.Unread("tsk_c") {
		t.Fatalf("Unread a %v c %v", in2.Unread("tsk_a"), in2.Unread("tsk_c"))
	}
	if !in2.SeenAt().Equal(seen) {
		t.Fatalf("SeenAt = %v, want %v", in2.SeenAt(), seen)
	}

	if in2.Keep(func(string) bool { return true }) {
		t.Fatal("Keep of every ID reports a change")
	}
	if !in2.Keep(func(id string) bool { return id == "tsk_b" }) {
		t.Fatal("Keep reports no change")
	}
	flush(t, st2)

	_, in3 := open(t, path, "work")
	if got := in3.IDs(); !slices.Equal(got, []string{"tsk_b"}) {
		t.Fatalf("IDs after Keep = %v", got)
	}
}

func TestProfileIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	seen := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	st, in := open(t, path, "a")
	in.MarkUnread("tsk_a")
	in.SetSeenAt(seen)

	st.SetProfile("b", "https://b")
	in.Reload()
	if len(in.IDs()) != 0 || !in.SeenAt().IsZero() {
		t.Fatalf("profile b sees a's inbox: %v %v", in.IDs(), in.SeenAt())
	}
	in.MarkUnread("tsk_b")

	st.SetProfile("a", "https://a")
	in.Reload()
	if got := in.IDs(); !slices.Equal(got, []string{"tsk_a"}) || !in.SeenAt().Equal(seen) {
		t.Fatalf("profile a = %v %v", got, in.SeenAt())
	}
	flush(t, st)

	_, in2 := open(t, path, "b")
	if got := in2.IDs(); !slices.Equal(got, []string{"tsk_b"}) {
		t.Fatalf("profile b after restart = %v", got)
	}
}

func TestNoProfileKeepsNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	st := local.New(path, discard)
	in := New(st)
	in.MarkUnread("tsk_a")
	if !in.Unread("tsk_a") {
		t.Fatal("in-memory mark is lost")
	}
	in.Reload()
	if len(in.IDs()) != 0 {
		t.Fatalf("no profile saves unread IDs: %v", in.IDs())
	}
}

func TestServerChangeClearsInbox(t *testing.T) {
	st, in := open(t, "", "work")
	in.MarkUnread("tsk_a")
	st.SetProfile("work", "https://other")
	in.Reload()
	if len(in.IDs()) != 0 {
		t.Fatalf("inbox stays after server change: %v", in.IDs())
	}
}
