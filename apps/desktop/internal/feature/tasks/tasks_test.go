package tasks

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	setTestLocale("en")
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

func setTestLocale(tag string) { testLocale.Store(&tag) }

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type fixture struct {
	p    *Page
	rem  *remote.State
	rt   *ui.Router
	tt   *ui.Tester
	errs []error
}

func open(t *testing.T, snap *remote.Snapshot, loc string, w, h int) *fixture {
	t.Helper()
	f := &fixture{rem: remote.New(func(fn func()) { fn() })}
	confirm := &widget.Confirm{}
	f.p = New(f.rem, confirm, errText, func(loc string) { f.rt.Push(loc) })
	p, rem := f.p, f.rem
	rem.OnError = func(err error) { f.errs = append(f.errs, err) }
	if snap != nil {
		rem.Seed(*snap)
	}
	f.rt = ui.NewRouter(loc)
	f.rt.Transition = ui.PageNone
	f.tt = ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			f.rt.View(func(r *ui.Route) {
				if r.Match("/tasks/{id}") {
					p.View(r)
					return
				}
				ui.Text("page " + r.Path())
			})
		})
		confirm.View()
	}, float32(w), float32(h))
	return f
}

func (f *fixture) click(t *testing.T, label string) {
	t.Helper()
	if err := f.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	f.tt.Frame()
}

func TestTaskTranscript(t *testing.T) {
	task := protocol.Task{ID: "tsk_1", Agent: "coder", SessionID: "ses_1", State: "running", Title: "Fix the bug", Prompt: "Fix the bug", CreatedAt: time.Now()}
	snap := remote.Snapshot{
		Tasks: []protocol.Task{task},
		Sessions: map[string]remote.Session{"ses_1": {
			Events: []protocol.Event{
				remotetest.Event(1, task.CreatedAt, protocol.Running(protocol.CauseInput)),
				remotetest.Event(2, task.CreatedAt, remotetest.Bash("t1", "go test ./...", acp.ToolCallStatusCompleted)),
				remotetest.Event(0, task.CreatedAt, protocol.MessageChunk("a1", "Fixed")),
			},
		}},
	}
	f := open(t, &snap, route.Task("tsk_1"), 1240, 820)
	f.tt.Advance(time.Second)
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
	if f.rem.Tasks()[0].State.Active() || len(f.rem.Tasks()) != 1 {
		t.Fatalf("tasks = %+v", f.rem.Tasks())
	}
}

func TestMissingTask(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Task("tsk_gone"), 1240, 820)
	if !f.tt.HasText(locales.TaskNotFound()) || !f.tt.HasText("tsk_gone") || f.tt.HasText(locales.OpenSettings()) {
		t.Fatalf("no not-found page: %q", f.tt.Texts())
	}
}

func TestOfflineTask(t *testing.T) {
	f := open(t, nil, route.Task("tsk_1"), 1240, 820)
	if !f.tt.HasText(locales.OfflineTitle()) || f.tt.HasText(locales.Loading()) {
		t.Fatalf("no offline page: %q", f.tt.Texts())
	}
	f.click(t, locales.OpenSettings())
	if f.rt.Location() != route.Settings {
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
		evs = append(evs, remotetest.Event(uint64(len(evs)+1), now, remotetest.Bash(id, cmd, acp.ToolCallStatusCompleted)))
		seed(f)
		f.tt.Frame()
		f.tt.Advance(time.Second)
	}
	add("t9", "echo newest")
	r, ok := f.tt.Find("echo newest")
	if !ok || r.H == 0 {
		t.Fatalf("the window does not slide to a new step: %q", f.tt.Texts())
	}
	f.tt.Scroll(ui.Point{X: r.X, Y: r.Y}, 0, -400)
	f.tt.Advance(time.Second)
	add("t10", "echo hidden")
	if f.tt.HasText("echo hidden") {
		t.Fatalf("the window follows the end after the user scrolled up")
	}
}

func TestFollowUp(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Task("tsk_3"), 1240, 820)
	field := locales.TaskFollowUp("coder")
	f.click(t, field)
	f.tt.Type("and tests")
	if a, _ := f.tt.AccessNamed(field); a.Value != "and tests" {
		t.Fatalf("draft = %q", a.Value)
	}
	f.rt.Replace(route.Task("tsk_2"))
	f.tt.Frame()
	if a, ok := f.tt.AccessNamed(locales.TaskFollowUp("reviewer")); !ok || a.Value != "" {
		t.Fatalf("another task kept the draft: %+v", a)
	}
	f.click(t, locales.TaskFollowUp("reviewer"))
	f.tt.Type("why")
	f.p.Reset()
	f.tt.Frame()
	if a, _ := f.tt.AccessNamed(locales.TaskFollowUp("reviewer")); a.Value != "" {
		t.Fatalf("Reset kept the draft %q", a.Value)
	}

	f.click(t, locales.TaskFollowUp("reviewer"))
	f.tt.Type("why")
	f.tt.Key(0, ui.KeyEnter)
	f.tt.Frame()
	if a, _ := f.tt.AccessNamed(locales.TaskFollowUp("reviewer")); a.Value != "why" || len(f.errs) != 1 || !errors.Is(f.errs[0], remote.ErrNoClient) {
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
	if f.tt.HasText(locales.TaskCancel()) {
		t.Fatalf("duplicate cancel button still shown in task header: %q", f.tt.Texts())
	}
}

func TestStagingTrayShowsSuperForwardedAndSteer(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	snap.Tasks[0].SessionID = "ses_live"
	snap.Sessions["ses_live"] = remote.Session{
		Inputs: []protocol.PendingInput{
			{ID: "in_1", SessionID: "ses_live", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "super", Text: "check BiuBot callback"},
			{ID: "in_2", SessionID: "ses_live", Mode: protocol.ModeSteer, State: protocol.InputSteering, Author: "human", Text: "only look at BiuBot"},
		},
	}
	f := open(t, &snap, route.Task("tsk_1"), 1240, 820)
	for _, want := range []string{"check BiuBot callback", "only look at BiuBot", locales.StagedQueued(), locales.StagedSteering(), locales.NavChat(), locales.StagedSteerNow()} {
		if !f.tt.HasText(want) {
			t.Fatalf("tasks staging tray missing %q: %q", want, f.tt.Texts())
		}
	}
}

func TestTaskAccessByParent(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	j := &snap.Tasks[0]
	j.RequestedBy, j.ChatID, j.TurnBy = "super", "c1", "human"
	f := open(t, &snap, route.Task(j.ID), 1240, 820)
	if f.tt.HasText(locales.TaskViaSuper()) || f.tt.HasText(locales.TaskCancel()) {
		t.Fatalf("delegated task controls = %q", f.tt.Texts())
	}
	if _, ok := f.tt.AccessNamed(locales.TaskQueue(j.Agent)); !ok {
		t.Fatalf("delegated task missing original follow-up field: %q", f.tt.Texts())
	}
	j.WorkflowID = "wfl_1"
	f = open(t, &snap, route.Task(j.ID), 1240, 820)
	if f.tt.HasText(locales.TaskCancel()) {
		t.Fatalf("workflow child has cancel: %q", f.tt.Texts())
	}
	if _, ok := f.tt.AccessNamed(locales.Send()); ok {
		t.Fatal("workflow child has a send button")
	}
}

func TestTaskMetaShowsHarnessModelEffortProjectAndMachine(t *testing.T) {
	now := time.Now()
	snap := remotetest.Snapshot(now)
	snap.Agents = append(snap.Agents, protocol.Agent{
		ID: "a_codex", Name: "tester", Runtime: protocol.KindCodex, Model: "gpt-5.4", Effort: "high",
		Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", Online: true,
	})
	j := protocol.Task{
		ID: "tsk_super", Number: 3, AgentID: "a_codex", Agent: "tester",
		Project: "codes", ProjectID: "prj_1", RequestedBy: "super", ChatID: "cht_main",
		State: protocol.TaskDone, Title: "Say hi to the user", Prompt: "Say hi",
		CreatedAt: now, UpdatedAt: now,
	}
	snap.Tasks = append([]protocol.Task{j}, snap.Tasks...)

	// Delegated task uses the original composer style (no "Send via Super") and shows worker info + model/effort.
	f := open(t, &snap, route.Task(j.ID), 1240, 820)
	f.tt.Advance(time.Second)
	if f.tt.HasText(locales.TaskViaSuper()) {
		t.Fatalf("delegated task still shows Send via Super: %q", f.tt.Texts())
	}
	for _, want := range []string{"tester", "gpt-5.4", "· high", "codes", "AustiedeMacBook-Pro.local"} {
		if !f.tt.HasText(want) {
			t.Fatalf("delegated task missing %q: %q", want, f.tt.Texts())
		}
	}
	if u := f.tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := f.tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := f.tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}

	// Read-only workflow child task (no composer) still shows worker info + model/effort in the footer.
	snap.Tasks[0].WorkflowID = "wfl_1"
	f = open(t, &snap, route.Task(j.ID), 1240, 820)
	for _, want := range []string{"tester", "gpt-5.4", "· high", "codes", "AustiedeMacBook-Pro.local"} {
		if !f.tt.HasText(want) {
			t.Fatalf("workflow child task missing %q: %q", want, f.tt.Texts())
		}
	}
}

func TestTaskInfoTab(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.TaskInfo("tsk_3"), 1240, 820)
	f.tt.Advance(time.Second)
	for _, want := range []string{
		locales.TaskInfoSection(),
		locales.TaskDetailsSection(),
		"You are doing a README pass",
		"Read the repo and write a short README.",
		"coder · pi",
		"ses_3",
		locales.TaskViewTranscript(),
	} {
		if !f.tt.HasText(want) {
			t.Fatalf("task info tab missing %q: %q", want, f.tt.Texts())
		}
	}
	f.click(t, locales.TaskViewTranscript())
	if f.rt.Location() != route.Task("tsk_3") {
		t.Fatalf("View transcript opened %q", f.rt.Location())
	}
	if u := f.tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := f.tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := f.tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
