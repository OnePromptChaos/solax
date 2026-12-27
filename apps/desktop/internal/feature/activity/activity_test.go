package activity

import (
	"fmt"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	tag := "en"
	testLocale.Store(&tag)
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

type fixture struct {
	s      *Sidebar
	rem    *remote.State
	inb    *inbox.State
	tt     *ui.Tester
	detail *ui.Signal[string]
	opened []string
}

func open(t *testing.T, snap remote.Snapshot) *fixture {
	t.Helper()
	store := local.New("", nil)
	store.SetProfile("home", "http://home")
	f := &fixture{
		rem:    remote.New(func(fn func()) { fn() }),
		inb:    inbox.New(store),
		detail: ui.NewSignal(""),
	}
	f.rem.Seed(snap)
	f.s = New(f.rem, f.inb, func(loc string) {
		f.opened = append(f.opened, loc)
		f.detail.Set(loc)
	})
	f.tt = ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(300), s.Height(s.Fill)).Children(func() {
			f.s.NeedsYouStrip(func(loc string) bool { return f.detail.Get() == loc })
		})
	}, 300, 1200)
	return f
}

func (f *fixture) click(t *testing.T, label string) {
	t.Helper()
	if err := f.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	f.tt.Frame()
}

func TestNeedsYouStrip(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, snap)
	f.inb.MarkUnread("tsk_2")
	f.tt.Frame()
	for _, want := range []string{locales.SideNeedsYou(), "fix-until-pass", locales.TagAsks(), "Review the auth change", locales.TagFailed()} {
		if !f.tt.HasText(want) {
			t.Errorf("no %q in %q", want, f.tt.Texts())
		}
	}

	f.click(t, "Review the auth change")
	f.click(t, "fix-until-pass")
	if want := []string{route.Task("tsk_2"), route.Workflow("wfl_1")}; !slices.Equal(f.opened, want) {
		t.Fatalf("opened %q, want %q", f.opened, want)
	}
	f.click(t, "fix-until-pass")
	if len(f.opened) != 2 {
		t.Fatalf("a click on the open row opened it again: %q", f.opened)
	}

	f.inb.MarkRead("tsk_2")
	f.tt.Frame()
	if f.tt.HasText(locales.TagFailed()) || f.tt.HasText("Review the auth change") {
		t.Fatalf("read failed task still shown: %q", f.tt.Texts())
	}
}

func TestNeedsYouStripCollapseAndShowMore(t *testing.T) {
	now := time.Now()
	var runs []protocol.Workflow
	for i := range needsShown + 2 {
		runs = append(runs, protocol.Workflow{
			ID: fmt.Sprintf("wfl_%d", i), Title: fmt.Sprintf("Waiting %d", i),
			State: protocol.WorkflowWaiting, CreatedAt: now, UpdatedAt: now,
		})
	}
	f := open(t, remote.Snapshot{Workflows: protocol.WorkflowList{Runs: runs}})
	if f.tt.HasText("Waiting 5") || !f.tt.HasText(locales.ShowMore(2)) {
		t.Fatalf("missing show more: %q", f.tt.Texts())
	}
	f.click(t, locales.ShowMore(2))
	if !f.tt.HasText("Waiting 5") || !f.tt.HasText(locales.ShowLess()) {
		t.Fatalf("show more did not expand: %q", f.tt.Texts())
	}
	f.s.Reset()
	f.tt.Frame()
	if f.tt.HasText("Waiting 5") {
		t.Fatalf("reset did not collapse show more: %q", f.tt.Texts())
	}
}
