package tasks

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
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
	f.p = New(f.rem, errText, func(loc string) { f.rt.Push(loc) })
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
	task := protocol.Task{ID: "tsk_1", TargetKind: protocol.TargetBot, Bot: "coder", SessionID: "ses_1", State: "running", Title: "Fix the bug", Prompt: "Fix the bug", CreatedAt: time.Now()}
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
	f.rt.Replace(route.Task("tsk_3"))
	f.tt.Frame()
	if a, _ := f.tt.AccessNamed(field); a.Value != "and tests" {
		t.Fatalf("switch lost draft: %q", a.Value)
	}
	f.rt.Replace(route.Task("tsk_2"))
	f.tt.Frame()
	if a, _ := f.tt.AccessNamed(locales.TaskFollowUp("reviewer")); a.Value != "why" {
		t.Fatalf("reviewer draft = %q", a.Value)
	}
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
	if len(f.p.stopping) != 0 || len(f.errs) != 2 {
		t.Fatalf("stopping %v after failed stops: errors %v", f.p.stopping, f.errs)
	}
	if f.tt.HasText(locales.TaskCancel()) {
		t.Fatalf("duplicate cancel button still shown in task header: %q", f.tt.Texts())
	}
}

func TestStagingTrayShowsParentAndSteer(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	snap.Tasks[0].SessionID = "ses_live"
	now := time.Now()
	snap.Sessions["ses_live"] = remote.Session{
		Events: []protocol.Event{
			remotetest.Event(1, now, protocol.UserMessage("in_initial", "initial prompt")),
			remotetest.Event(2, now, protocol.Running(protocol.CauseInput)),
			remotetest.Event(3, now, protocol.UserMessage("in_2", "only look at BiuBot")),
		},
		Inputs: []protocol.PendingInput{
			{ID: "in_1", SessionID: "ses_live", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "delegate", Text: "check BiuBot callback"},
			{ID: "in_2", SessionID: "ses_live", Mode: protocol.ModeSteer, State: protocol.InputSteering, Author: "human", Text: "only look at BiuBot"},
		},
	}
	f := open(t, &snap, route.Task("tsk_1"), 1240, 820)
	for _, want := range []string{"initial prompt", "check BiuBot callback", "only look at BiuBot", locales.StagedQueued(), locales.StagedSteering(), locales.ParentSession(), locales.StagedSteerNow()} {
		if !f.tt.HasText(want) {
			t.Fatalf("tasks staging tray missing %q: %q", want, f.tt.Texts())
		}
	}
	count := 0
	for _, txt := range f.tt.Texts() {
		if txt == "only look at BiuBot" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("staged input appeared %d times, want 1: %q", count, f.tt.Texts())
	}
}

func TestTaskAccessByParent(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	j := &snap.Tasks[0]
	j.RequestedBy, j.ParentSessionID, j.TurnBy = "delegate", "task/parent", "human"
	f := open(t, &snap, route.Task(j.ID), 1240, 820)
	if f.tt.HasText(locales.TaskCancel()) {
		t.Fatalf("delegated task controls = %q", f.tt.Texts())
	}
	if _, ok := f.tt.AccessNamed(locales.TaskQueue(j.TargetLabel())); !ok {
		t.Fatalf("delegated task missing original follow-up field: %q", f.tt.Texts())
	}
	j.ParentSessionID = ""
	f = open(t, &snap, route.Task(j.ID), 1240, 820)
	if _, ok := f.tt.AccessNamed(locales.Send()); ok {
		t.Fatal("an orphan delegated task has a send button")
	}
	j.WorkflowID, j.ParentSessionID = "wfl_1", "workflow/wfl_1"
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
	snap.Bots = append(snap.Bots, protocol.Bot{
		ID: "b_codex", Name: "tester", Runtime: protocol.KindCodex, Model: "gpt-5.4", Effort: "high",
		Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", Online: true,
	})
	j := protocol.Task{
		ID: "tsk_child", Number: 3, TargetKind: protocol.TargetBot, BotID: "b_codex", Bot: "tester",
		Project: "codes", ProjectID: "prj_1", RequestedBy: "delegate", ParentSessionID: "task/parent",
		State: protocol.TaskDone, Title: "Say hi to the user", Prompt: "Say hi",
		CreatedAt: now, UpdatedAt: now,
	}
	snap.Tasks = append([]protocol.Task{j}, snap.Tasks...)

	f := open(t, &snap, route.Task(j.ID), 1240, 820)
	f.tt.Advance(time.Second)
	for _, want := range []string{"tester", "gpt-5.4", "high", "codes", "AustiedeMacBook-Pro.local"} {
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

func TestMatchingSessions(t *testing.T) {
	rows := []protocol.Task{{ID: "a", Number: 15, Title: "Build server", TargetKind: protocol.TargetBot, Bot: "Coder", Project: "Client"}, {ID: "b", Title: "Other"}}
	for _, q := range []string{"t-15", " build ", "CODER", "client"} {
		matched := matchingSessions(rows, q)
		if len(matched) != 1 || matched[0].ID != "a" {
			t.Fatalf("filter %q: %+v", q, matched)
		}
	}
}

func TestDraftCompletedAfterNavigation(t *testing.T) {
	d := &composerState{draft: ui.NewSignal("message"), sending: ui.NewSignal(true)}
	p := &Page{drafts: map[string]*composerState{"task": d}}
	p.releaseDraft("task", d)
	if p.drafts["task"] != d {
		t.Fatal("lost pending message")
	}
	d.sending.Set(false)
	p.releaseDraft("task", d)
	if p.drafts["task"] != d {
		t.Fatal("lost draft after failed send")
	}
	d.draft.Set("")
	p.releaseDraft("task", d)
	if len(p.drafts) != 0 {
		t.Fatal("kept sent draft after closing the tab")
	}
}

func TestQueuedTaskCanStop(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	snap.Tasks[0].State = protocol.TaskQueued
	f := open(t, &snap, route.Task("tsk_1"), 1240, 820)
	f.click(t, locales.Stop())
	if len(f.errs) != 1 || !errors.Is(f.errs[0], remote.ErrNoClient) {
		t.Fatalf("queued stop errors = %v, want ErrNoClient", f.errs)
	}
}

func TestLineageBarsOpenParentAndWorker(t *testing.T) {
	now := time.Now()
	snap := remotetest.Snapshot(now)
	parent := protocol.Task{
		ID: "tsk_114", Number: 114, RequestedBy: "human", ProjectID: "prj_1", Project: "solax",
		TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex,
		State: protocol.TaskDone, Title: "Main coordination session", CreatedAt: now.Add(-time.Minute),
	}
	worker := protocol.Task{
		ID: "tsk_115", Number: 115, RequestedBy: "delegate", ParentSessionID: "task/tsk_114",
		ProjectID: "prj_1", Project: "solax", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex,
		State: protocol.TaskRunning, Title: "Implement worker changes", CreatedAt: now,
	}
	snap.Tasks = append([]protocol.Task{worker, parent}, snap.Tasks...)

	f := open(t, &snap, route.Task("tsk_114"), 1240, 820)
	if f.tt.HasText(locales.TaskWorkers()) || f.tt.HasText("Implement worker changes") {
		t.Fatalf("parent session should not show top Workers strip: %q", f.tt.Texts())
	}

	f.rt.Replace(route.Task("tsk_115"))
	f.tt.Frame()
	for _, want := range []string{locales.ParentSession(), "T-114", "Main coordination session"} {
		if !f.tt.HasText(want) {
			t.Fatalf("worker missing %q: %q", want, f.tt.Texts())
		}
	}
	f.click(t, locales.ParentSession()+" T-114 · Main coordination session")
	if f.rt.Location() != route.Task("tsk_114") {
		t.Fatalf("parent pill opened %q, want %q", f.rt.Location(), route.Task("tsk_114"))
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

func TestTaskCodeQuotes(t *testing.T) {
	snap := remotetest.Snapshot(time.Now())
	f := open(t, &snap, route.Task("tsk_2"), 1240, 820)

	var openedTabs []string
	var viewedTasks []string
	f.p.SetOpenTab(func(loc string) { openedTabs = append(openedTabs, loc) })
	f.p.SetOnOpenTask(func(taskID string) { viewedTasks = append(viewedTasks, taskID) })

	q := widget.CodeQuote{
		MachineID: "mch_1",
		FilePath:  "/repo/apps/desktop/main.go",
		RelPath:   "apps/desktop/main.go",
		Language:  "go",
		StartLine: 12,
		EndLine:   15,
		Text:      "func main() {\n\treturn\n}",
	}
	f.p.AttachQuote("tsk_3", q)
	f.p.AttachQuote("tsk_3", q)
	if got := f.p.quotes.List("tsk_3"); len(got) != 1 || got[0].ID == "" {
		t.Fatalf("attached quotes = %+v, want 1 deduplicated quote with ID", got)
	}

	f.rt.Replace(route.Task("tsk_3"))
	f.tt.Frame()
	if len(viewedTasks) == 0 || viewedTasks[len(viewedTasks)-1] != "tsk_3" {
		t.Fatalf("onOpenTask = %v, want tsk_3", viewedTasks)
	}
	if !f.tt.HasText("main.go:12-15") {
		t.Fatalf("missing quote chip in task composer: %q", f.tt.Texts())
	}

	f.click(t, "main.go:12-15")
	wantLoc := route.FileTabAt("mch_1", "/repo/apps/desktop/main.go", 12, 1)
	if len(openedTabs) != 1 || openedTabs[0] != wantLoc {
		t.Fatalf("openedTabs = %v, want [%q]", openedTabs, wantLoc)
	}

	f.rt.Replace(route.Task("tsk_2"))
	f.tt.Frame()
	if f.p.drafts["tsk_3"] == nil {
		t.Fatal("draft with attached quote was dropped after navigation")
	}
	f.rt.Replace(route.Task("tsk_3"))
	f.tt.Frame()
	if !f.tt.HasText("main.go:12-15") {
		t.Fatalf("quote lost after returning to task: %q", f.tt.Texts())
	}

	var sentPayloads []string
	var nextErr error
	f.p.sendTask = func(_ protocol.Task, body string, _ []acp.ContentBlockImage, done func(error)) {
		sentPayloads = append(sentPayloads, body)
		done(nextErr)
	}
	nextErr = errors.New("network")
	f.click(t, locales.Send())
	if len(sentPayloads) != 1 {
		t.Fatalf("sentPayloads = %v, want 1", sentPayloads)
	}
	wantOnlyQuote := widget.FormatCodeQuotes([]widget.CodeQuote{q}, "")
	if sentPayloads[0] != wantOnlyQuote {
		t.Fatalf("quote-only payload =\n%s\nwant:\n%s", sentPayloads[0], wantOnlyQuote)
	}
	if !f.tt.HasText("main.go:12-15") {
		t.Fatal("quote cleared after failed send")
	}

	nextErr = nil
	f.click(t, locales.TaskFollowUp("coder"))
	f.tt.Type("Please review")
	f.click(t, locales.Send())
	wantWithBody := widget.FormatCodeQuotes([]widget.CodeQuote{q}, "Please review")
	if len(sentPayloads) != 2 || sentPayloads[1] != wantWithBody {
		t.Fatalf("quote+body payload =\n%q\nwant:\n%q", sentPayloads, wantWithBody)
	}
	if f.tt.HasText("main.go:12-15") {
		t.Fatalf("quote chip not cleared after successful send: %q", f.tt.Texts())
	}

	f.p.AttachQuote("tsk_3", q)
	f.tt.Frame()
	if !f.tt.HasText("main.go:12-15") {
		t.Fatal("re-attached quote chip missing")
	}
	f.click(t, locales.Close()+" main.go:12-15")
	if f.tt.HasText("main.go:12-15") {
		t.Fatal("quote chip not removed on close click")
	}
	f.p.AttachQuote("tsk_3", q)
	f.tt.Frame()
	f.p.Reset()
	f.tt.Frame()
	if f.tt.HasText("main.go:12-15") {
		t.Fatal("quote chip survived Reset")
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

func makeTaskTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTaskMentionsAndImages(t *testing.T) {
	var fileHits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/machines/mac_1/files" {
			http.NotFound(w, r)
			return
		}
		fileHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, protocol.WorkspaceFilesResult{
			Root: "~/codes/solax",
			Entries: []protocol.WorkspaceFileEntry{
				{Path: "apps/desktop", IsDirectory: true},
				{Path: "apps/desktop/composer.go"},
				{Path: "README.md"},
			},
		})
	}))
	t.Cleanup(ts.Close)

	queue := make(chan func(), 32)
	rem := remote.New(func(fn func()) { queue <- fn })
	t.Cleanup(rem.Disconnect)
	snap := remotetest.Snapshot(time.Now())
	snap.Client = client.New(ts.URL, "")
	rem.Seed(snap)

	p := New(rem, errText, func(loc string) {})
	rt := ui.NewRouter(route.Task("tsk_1"))
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			rt.View(func(r *ui.Route) {
				if r.Match("/tasks/{id}") {
					p.View(r)
					return
				}
				ui.Text("page " + r.Path())
			})
		})
	}, 1240, 820)

	drainUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for !cond() {
			select {
			case fn := <-queue:
				fn()
				tt.Frame()
			case <-deadline:
				t.Fatalf("timed out waiting for workspace files, texts=%q", tt.Texts())
			}
		}
	}

	field := locales.TaskQueue("claude")
	if err := tt.Click(field); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("@comp")
	drainUntil(func() bool { return tt.HasText("composer.go") })
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if a, _ := tt.AccessNamed(field); a.Value != "@apps/desktop/composer.go " {
		t.Fatalf("mention commit draft = %q", a.Value)
	}

	type sentCall struct {
		body   string
		images []acp.ContentBlockImage
	}
	var calls []sentCall
	var nextErr error
	p.sendTask = func(_ protocol.Task, body string, images []acp.ContentBlockImage, done func(error)) {
		calls = append(calls, sentCall{body: body, images: images})
		done(nextErr)
	}

	pngBytes := makeTaskTestPNG(t)
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if !p.images.Has("tsk_1") {
		t.Fatal("pasted image did not attach to tsk_1")
	}

	nextErr = errors.New("offline")
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(calls) != 1 || len(calls[0].images) != 1 || !p.images.Has("tsk_1") {
		t.Fatalf("failed send should keep attached image: calls=%d has=%v", len(calls), p.images.Has("tsk_1"))
	}

	nextErr = nil
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(calls) != 2 || calls[1].body != "@apps/desktop/composer.go" || len(calls[1].images) != 1 || p.images.Has("tsk_1") {
		t.Fatalf("successful send = %+v, has=%v", calls, p.images.Has("tsk_1"))
	}

	if err := tt.Click(field); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(calls) != 3 || calls[2].body != "" || len(calls[2].images) != 1 || p.images.Has("tsk_1") {
		t.Fatalf("image-only send = %+v, has=%v", calls[2], p.images.Has("tsk_1"))
	}

	if err := tt.Click(field); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	rt.Replace(route.Task("tsk_2"))
	tt.Frame()
	if !p.images.Has("tsk_1") || p.drafts["tsk_1"] == nil {
		t.Fatal("pending image draft lost on navigation")
	}

	if err := tt.Click(locales.TaskFollowUp("reviewer")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	hitsBefore := fileHits.Load()
	tt.Type("@")
	if !tt.HasText(locales.FilesLspOffline()) || fileHits.Load() != hitsBefore {
		t.Fatalf("offline task mention should show offline hint without RPC: hits=%d texts=%q", fileHits.Load(), tt.Texts())
	}

	if err := p.images.AddBytes("tsk_deleted", "stale.png", "image/png", pngBytes); err != nil {
		t.Fatal(err)
	}
	rem.Disconnect()
	p.Reset()
	tt.Frame()
	if p.images.Has("tsk_1") || p.images.Has("tsk_deleted") {
		t.Fatal("Reset after Disconnect did not clear all pending images")
	}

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
