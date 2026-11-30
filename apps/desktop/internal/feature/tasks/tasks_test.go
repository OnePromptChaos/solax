package tasks

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	setTestLocale("en")
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

func setTestLocale(tag string) { testLocale.Store(&tag) }

func inLocale(t *testing.T, tag string) {
	t.Helper()
	setTestLocale(tag)
	t.Cleanup(func() { setTestLocale("en") })
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func noPost(func()) {}

func profileStore(path string) *local.Store {
	store := local.New(path, noPost)
	store.SetProfile("home", "http://home")
	return store
}

type fixture struct {
	p     *Page
	rem   *remote.State
	inb   *inbox.State
	store *local.Store
	rt    *ui.Router
	tt    *ui.Tester
	errs  []error
}

func newPage(store *local.Store) (*Page, *remote.State, *inbox.State, *widget.Confirm) {
	rem := remote.New(func(fn func()) { fn() })
	inb := inbox.New(store)
	confirm := &widget.Confirm{}
	return New(rem, inb, store, confirm, errText), rem, inb, confirm
}

func open(t *testing.T, snap *remote.Snapshot, loc string, w, h int) *fixture {
	t.Helper()
	store := profileStore("")
	p, rem, inb, confirm := newPage(store)
	f := &fixture{p: p, rem: rem, inb: inb, store: store}
	rem.OnError = func(err error) { f.errs = append(f.errs, err) }
	if snap != nil {
		rem.Seed(*snap)
	}
	f.rt = ui.NewRouter(loc)
	f.rt.Transition = ui.TransitionNone
	f.tt = ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			ui.Column(c.Key("side")).Width(260).Shrink(0).Children(func() {
				ui.Scroll(c.Key("tree")).Grow(1).Children(func() { p.Sidebar(c, f.rt) })
				ui.Row(c.Key("footer")).Height(44).Shrink(0).AlignItems(ui.Center).Children(func() { p.Footer(c, f.rt) })
			})
			ui.Column(c.Key("main")).Grow(1).MinWidth(0).Children(func() {
				f.rt.View(c, func(r *ui.Route) {
					if r.Match("/tasks/{id...}") {
						p.View(c, r)
						return
					}
					ui.Text(c, "page "+r.Path())
				})
			})
		})
		confirm.View(c)
	}, w, h)
	return f
}

func (f *fixture) click(t *testing.T, label string) {
	t.Helper()
	if err := f.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	f.tt.Frame()
}

func (f *fixture) back() {
	f.rt.Back()
	f.tt.Frame()
}

func TestTaskTranscript(t *testing.T) {
	task := protocol.Task{ID: "tsk_1", Agent: "coder", SessionID: "ses_1", State: "running", Title: "Fix the bug", Prompt: "Fix the bug", CreatedAt: time.Now()}
	tool := &ir.ToolCall{Name: "Bash", Class: ir.ToolShell, Input: json.RawMessage(`{"command":"go test ./..."}`), Output: "ok"}
	snap := remote.Snapshot{
		Tasks: []protocol.Task{task},
		Sessions: map[string]remote.Session{"ses_1": {
			Events: []ir.Event{
				{Seq: 1, Type: ir.TurnStarted, Turn: &ir.Turn{Cause: ir.CauseInput}},
				{Seq: 2, Type: ir.ItemCompleted, Item: &ir.Item{ID: "t1", Kind: ir.ItemToolCall, Status: ir.StatusCompleted, Tool: tool}},
			},
			Live: map[string]remote.Live{"a1": {Kind: "text", Text: "Fixed"}},
		}},
	}
	f := open(t, &snap, route.Task("tsk_1"), 1240, 820)
	for _, want := range []string{"coder", "Fix the bug", locales.ToolsUsed(1), "Fixed"} {
		if !f.tt.HasText(want) {
			t.Fatalf("tasks page lacks %q: %q", want, f.tt.Texts())
		}
	}
	if f.tt.HasText("go test ./...") {
		t.Fatal("a closed group shows its steps")
	}
	f.click(t, locales.ToolsUsed(1))
	f.tt.Advance(time.Second)
	if !f.tt.HasText("go test ./...") || !f.tt.HasText(locales.ToolRan()) {
		t.Fatalf("an open group lacks its steps: %q", f.tt.Texts())
	}

	task.State, task.Result = "done", "All tests pass."
	f.rem.UpsertTask(task)
	if f.p.count(active) != 0 || len(f.rem.Tasks()) != 1 {
		t.Fatalf("tasks = %+v", f.rem.Tasks())
	}
}

func TestTasksOverview(t *testing.T) {
	snap := remote.Snapshot{Tasks: []protocol.Task{{ID: "tsk_1", Agent: "coder", State: "queued", Title: "Write docs", CreatedAt: time.Now()}}}
	f := open(t, &snap, route.Tasks(), 1240, 820)
	if !f.tt.HasText(locales.TasksCount(1, 1)) {
		t.Fatalf("overview not shown: %q", f.tt.Texts())
	}
	if err := f.tt.Click("Write docs"); err != nil {
		t.Fatal(err)
	}
	if f.rt.Location() != route.Task("tsk_1") {
		t.Fatalf("the list row opened %q", f.rt.Location())
	}
	f.back()
	if f.rt.Location() != route.Tasks() {
		t.Fatalf("the list row replaced the list: back opened %q", f.rt.Location())
	}
}

func TestStatus(t *testing.T) {
	store := profileStore("")
	p, rem, _, _ := newPage(store)
	snap := remotetest.Snapshot(time.Now())
	snap.Tasks = append(snap.Tasks, protocol.Task{ID: "tsk_4", State: "queued", Title: "Queued"})
	rem.Seed(snap)
	tt := ui.NewTester(func(c *ui.Context) { ui.Row(c).Children(func() { p.Status(c) }) }, 200, 100)
	if !tt.HasText("2") {
		t.Fatalf("status = %q, want 2 live tasks", tt.Texts())
	}
}

func TestMissingTask(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Tasks(), 1240, 820)
	f.rt.Push(route.Task("tsk_gone"))
	f.tt.Frame()
	if !f.tt.HasText(locales.TaskNotFound()) || !f.tt.HasText("tsk_gone") {
		t.Fatalf("no not-found page: %q", f.tt.Texts())
	}
	f.click(t, locales.AllTasks())
	if f.rt.Location() != route.Tasks() || !f.tt.HasText(locales.TasksCount(3, 1)) {
		t.Fatalf("All tasks opened %q: %q", f.rt.Location(), f.tt.Texts())
	}
	f.back()
	if f.rt.Location() != route.Tasks() {
		t.Fatalf("All tasks pushed: back opened %q", f.rt.Location())
	}
}

func TestOfflineTask(t *testing.T) {
	f := open(t, nil, route.Task("tsk_1"), 1240, 820)
	if !f.tt.HasText(locales.OfflineTitle()) || f.tt.HasText(locales.Loading()) {
		t.Fatalf("no offline page: %q", f.tt.Texts())
	}
	f.click(t, locales.OpenSettings())
	if f.rt.Location() != route.Settings() {
		t.Fatalf("Open Settings opened %q", f.rt.Location())
	}
}

func TestStepsWindowFollowsEnd(t *testing.T) {
	now := time.Now()
	evs := remotetest.LongSession(now)
	seed := func(f *fixture) {
		snap := remotetest.Snapshot(time.Now())
		snap.Tasks[0].SessionID = "ses_1"
		snap.Sessions["ses_1"] = remote.Session{Events: evs}
		f.rem.Seed(snap)
	}
	f := open(t, nil, route.Task("tsk_1"), 1260, 640)
	seed(f)
	f.tt.Frame()
	f.tt.Advance(time.Second)
	if !f.tt.HasText("solax task send tester step 8") || f.tt.HasText("solax task send tester step 0") {
		t.Fatalf("the window does not show the newest step: %q", f.tt.Texts())
	}
	add := func(id, cmd string) {
		evs = append(evs, remotetest.Completed(uint64(len(evs)+1), ir.Item{ID: id, Kind: ir.ItemToolCall, Tool: remotetest.Bash(cmd)}, now))
		seed(f)
		f.tt.Frame()
		f.tt.Advance(time.Second)
	}
	add("t9", "echo newest")
	r, ok := f.tt.Find("echo newest")
	if !ok || r.H == 0 {
		t.Fatalf("the window does not slide to a new step: %q", f.tt.Texts())
	}
	f.tt.Scroll(r.X, r.Y, 0, -400)
	f.tt.Advance(time.Second)
	add("t10", "echo hidden")
	if f.tt.HasText("echo hidden") {
		t.Fatalf("the window follows the end after the user scrolled up")
	}
}

func TestTreeOpensTasks(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Chat(), 1240, 820)
	f.click(t, "Add a README to the repo")
	if f.rt.Location() != route.Task("tsk_1") {
		t.Fatalf("the tree opened %q", f.rt.Location())
	}
	f.click(t, "You are doing a README pass")
	if f.rt.Location() != route.Task("tsk_3") {
		t.Fatalf("the tree opened %q", f.rt.Location())
	}
	f.back()
	if f.rt.Location() != route.Chat() {
		t.Fatalf("a lateral pick pushed: back opened %q", f.rt.Location())
	}
}

func TestFooterChips(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	snap.Tasks = append(snap.Tasks, protocol.Task{ID: "tsk_4", Agent: "coder", AgentID: "a1", Project: "solax", ProjectID: "prj_1", State: "failed", Title: "Fix the build"})
	f := open(t, &snap, route.Chat(), 1240, 820)
	f.inb.MarkUnread("tsk_2")
	f.inb.MarkUnread("tsk_4")
	f.inb.MarkUnread("tsk_3")
	f.tt.Frame()
	for _, want := range []string{locales.FooterLive(1), locales.FooterFailed(2), locales.FooterDone(1)} {
		if _, ok := f.tt.Find(want); !ok {
			t.Fatalf("no chip %q: %q", want, f.tt.Texts())
		}
	}
	f.click(t, locales.FooterFailed(2))
	if f.rt.Location() != route.Task("tsk_4") {
		t.Fatalf("the chip opened %q, want the first failed task of the tree", f.rt.Location())
	}
	f.click(t, locales.FooterFailed(2))
	if f.rt.Location() != route.Task("tsk_2") {
		t.Fatalf("the chip opened %q, want the next failed task", f.rt.Location())
	}
	f.click(t, locales.FooterFailed(2))
	if f.rt.Location() != route.Task("tsk_4") {
		t.Fatalf("the chip opened %q, want the cycle to start again", f.rt.Location())
	}
	f.back()
	if f.rt.Location() != route.Chat() {
		t.Fatalf("the chip pushed a second task: back opened %q", f.rt.Location())
	}

	f.inb.MarkRead("tsk_2")
	f.inb.MarkRead("tsk_4")
	f.tt.Frame()
	if _, ok := f.tt.Find(locales.FooterFailed(2)); ok {
		t.Fatalf("read failed tasks keep their chip: %q", f.tt.Texts())
	}
}

func TestOpenGroupOf(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	snap.Tasks = append(snap.Tasks, protocol.Task{ID: "tsk_4", Agent: "coder", Project: "app", ProjectID: "prj_2", State: "done", Title: "Write docs"})
	f := open(t, &snap, route.Chat(), 1240, 820)
	f.click(t, "app")
	if !f.p.groupClosed("project:prj_2") || f.tt.HasText("Write docs") {
		t.Fatalf("the group did not close: %q", f.tt.Texts())
	}
	f.rt.Push(route.Task("tsk_4"))
	f.tt.Frame()
	if f.p.groupClosed("project:prj_2") {
		t.Fatal("opening a task did not open its group")
	}
	f.click(t, "app")
	f.tt.Frame()
	if !f.p.groupClosed("project:prj_2") {
		t.Fatal("the group of the open task opened again after the user closed it")
	}
	f.rt.Push(route.Task("tsk_2"))
	f.tt.Frame()
	if f.p.groupClosed("project:prj_2") {
		t.Fatal("opening another task did not open its group")
	}

	f.click(t, "app")
	f.p.Reset()
	f.tt.Frame()
	if f.p.groupClosed("project:prj_2") {
		t.Fatal("after Reset the open task did not open its group")
	}
}

func TestPrefs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	store := profileStore(path)
	p, rem, _, _ := newPage(store)
	if p.grouping != defaultGrouping {
		t.Fatalf("grouping = %q, want the default", p.grouping)
	}
	rem.Seed(remotetest.Snapshot(time.Now()))
	tt := ui.NewTester(func(c *ui.Context) { p.Sidebar(c, ui.NewRouter(route.Chat())) }, 400, 600)
	if err := tt.Click(locales.GroupTasks()); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.GroupByAgent()); err != nil {
		t.Fatal(err)
	}
	if p.grouping != "agent" || !tt.HasText("reviewer") {
		t.Fatalf("grouping = %q: %q", p.grouping, tt.Texts())
	}
	p.setGroupClosed("agent:coder", true)
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}

	store = profileStore(path)
	p, _, _, _ = newPage(store)
	if p.grouping != "agent" || !p.groupClosed("agent:coder") {
		t.Fatalf("restored grouping %q closed %v", p.grouping, p.closedGroups)
	}

	store.SetProfile("work", "http://work")
	p.Reset()
	if p.groupClosed("agent:coder") || p.grouping != "agent" {
		t.Fatalf("work: grouping %q closed %v", p.grouping, p.closedGroups)
	}
	store.SetProfile("home", "http://home")
	p.Reset()
	if !p.groupClosed("agent:coder") {
		t.Fatalf("home lost its closed groups: %v", p.closedGroups)
	}
	store.SetProfile("home", "http://moved")
	p.Reset()
	if p.groupClosed("agent:coder") || p.grouping != "agent" {
		t.Fatalf("after the server moved: grouping %q closed %v", p.grouping, p.closedGroups)
	}
}

func TestFollowUp(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Task("tsk_3"), 1240, 820)
	field := locales.TaskFollowUp("coder")
	f.click(t, field)
	f.tt.Type("and tests")
	if a, _ := f.tt.Access(field); a.Value != "and tests" {
		t.Fatalf("draft = %q", a.Value)
	}
	f.click(t, "Review the auth change")
	if a, ok := f.tt.Access(locales.TaskFollowUp("reviewer")); !ok || a.Value != "" {
		t.Fatalf("another task kept the draft: %+v", a)
	}
	f.click(t, locales.TaskFollowUp("reviewer"))
	f.tt.Type("why")
	f.p.Reset()
	f.tt.Frame()
	if a, _ := f.tt.Access(locales.TaskFollowUp("reviewer")); a.Value != "" {
		t.Fatalf("Reset kept the draft %q", a.Value)
	}

	f.click(t, locales.TaskFollowUp("reviewer"))
	f.tt.Type("why")
	f.tt.Key(0, ui.KeyEnter)
	f.tt.Frame()
	if a, _ := f.tt.Access(locales.TaskFollowUp("reviewer")); a.Value != "" || len(f.errs) != 1 || !errors.Is(f.errs[0], remote.ErrNoClient) {
		t.Fatalf("send: draft %q errors %v", a.Value, f.errs)
	}
}

func TestStopAndCancel(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Task("tsk_1"), 1240, 820)
	for range 2 {
		f.click(t, locales.Stop())
	}
	if f.p.stopping || len(f.errs) != 2 {
		t.Fatalf("stopping %v after failed stops: errors %v", f.p.stopping, f.errs)
	}
	f.click(t, locales.TaskCancel())
	if !f.tt.HasText(locales.TaskCancelQuestion()) || !f.tt.HasText(locales.TaskCancelDetail("coder", "Add a README to the repo")) {
		t.Fatalf("no question: %q", f.tt.Texts())
	}
	f.click(t, locales.TaskCancel())
	if f.tt.HasText(locales.TaskCancelQuestion()) || len(f.errs) != 3 {
		t.Fatalf("the cancel did not run: errors %v: %q", f.errs, f.tt.Texts())
	}
}

func TestLocalizedGrouping(t *testing.T) {
	inLocale(t, "zh-Hans")
	p, _, _, _ := newPage(profileStore(""))
	tt := ui.NewTester(p.GroupingView, 500, 400)
	if err := tt.Click("项目"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("不分组"); err != nil {
		t.Fatal(err)
	}
	if p.grouping != "none" {
		t.Fatalf("grouping = %q, want none", p.grouping)
	}
}

func TestGroupLabelsFollowLocale(t *testing.T) {
	inLocale(t, "en")
	if got := groupingLabel("project"); got != "Project" {
		t.Fatalf("English label = %q", got)
	}
	setTestLocale("zh-Hans")
	if got := groupingLabel("project"); got != "项目" {
		t.Fatalf("Chinese label = %q", got)
	}
	if got := groupOf(protocol.Task{}, nil, nil, "project"); got.title != "无项目" || got.key != "project:" {
		t.Fatalf("no-project task group = %+v", got)
	}
}
