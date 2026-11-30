package workflows

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	tag := "en"
	testLocale.Store(&tag)
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

const sampleSource = `export const meta = { name: "fix-until-pass", description: "Coder fixes, reviewer checks, until the review passes" };

export async function run(wf, args) {
  let code = await wf.task("coder", args.goal);
  let review = await wf.task("reviewer", "Review: " + args.goal, { schema: VERDICT });
  return review.data;
}`

func sampleWorkflows(at time.Time) protocol.WorkflowList {
	return protocol.WorkflowList{
		Saved: []protocol.SavedWorkflow{{
			Name: "fix-until-pass", Description: "Coder fixes, reviewer checks, until the review passes",
			Meta: protocol.WorkflowMeta{
				Name: "fix-until-pass", WhenToUse: "A change that must pass a review",
				Phases: []protocol.WorkflowPhase{{Title: "Code"}, {Title: "Review", Detail: "Up to 5 rounds"}, {Title: "Ship", Detail: "Open a pull request"}},
			},
		}},
		Runs: []protocol.Workflow{
			{ID: "wfl_1", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "super", State: "waiting", CreatedAt: at.Add(-12 * time.Minute)},
			{ID: "wfl_2", Title: "update-and-review", RequestedBy: "human", State: "done", CreatedAt: at.Add(-2 * time.Hour)},
		},
	}
}

func sampleRun(at time.Time) protocol.WorkflowItem {
	w := sampleWorkflows(at).Runs[0]
	w.Source, w.Logs = sampleSource, "round 2: 3 issues\nround 3: 1 issues\n"
	t := func(m, s int) time.Time {
		return w.CreatedAt.Add(time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
	}
	w.Steps = []protocol.WorkflowStep{
		{Key: "task:aa:0", Seq: 1, Kind: "task", Target: "tsk_1", Phase: "Code", State: "done", CreatedAt: t(0, 2), UpdatedAt: t(2, 14)},
		{Key: "task:bb:0", Seq: 2, Kind: "task", Target: "tsk_2", Phase: "Review", Label: "auth", Loop: "fix", Round: 1, MaxRounds: 3,
			State: "done", CreatedAt: t(2, 14), UpdatedAt: t(4, 15)},
		{Key: "reply:cc:0", Seq: 3, Kind: "reply", Target: "tsk_1", Phase: "Review", Label: "fix round 2", Loop: "fix", Round: 2, MaxRounds: 3,
			State: "done", CreatedAt: t(4, 15), UpdatedAt: t(6, 24)},
		{Key: "reply:dd:0", Seq: 4, Kind: "reply", Target: "tsk_2", Phase: "Review", Label: "review round 2", Loop: "fix", Round: 2, MaxRounds: 3,
			State: "done", CreatedAt: t(6, 24), UpdatedAt: t(7, 46)},
		{Key: "ask:ee:0", Seq: 5, Kind: "ask", Target: `{"prompt":"The review still fails after 5 rounds. Keep the branch?","options":["keep","drop"]}`,
			Phase: "Review", State: "pending", CreatedAt: t(7, 46), UpdatedAt: t(7, 46)},
	}
	return protocol.WorkflowItem{Run: &w}
}

func sampleLiveRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_3", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "human", State: "running",
		Source: sampleSource, CreatedAt: at.Add(-3 * time.Minute)}
	t := func(m, s int) time.Time {
		return w.CreatedAt.Add(time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
	}
	w.Steps = []protocol.WorkflowStep{
		{Key: "agents:aa:0", Seq: 1, Kind: "agents", Phase: "Code", State: "done", CreatedAt: t(0, 0), UpdatedAt: t(0, 1)},
		{Key: "task:bb:0", Seq: 2, Kind: "task", Target: "tsk_3", Phase: "Code", State: "done", CreatedAt: t(0, 1), UpdatedAt: t(2, 14)},
		{Key: "task:cc:0", Seq: 3, Kind: "task", Target: "tsk_2", Phase: "Review", Loop: "fix", Round: 1, MaxRounds: 3,
			State: "pending", CreatedAt: t(2, 14), UpdatedAt: t(2, 14)},
		{Key: "task:dd:0", Seq: 4, Kind: "task", Target: "tsk_1", Phase: "Review", Label: "go test ./internal/auth/...", Loop: "fix", Round: 1, MaxRounds: 3,
			State: "pending", CreatedAt: t(2, 15), UpdatedAt: t(2, 15)},
	}
	return protocol.WorkflowItem{Run: &w}
}

func sampleFailedRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_4", Title: "update-and-review", RequestedBy: "human", State: "failed",
		Error: "task tsk_2 (agent reviewer) failed: go test: 3 failures", Source: sampleSource,
		CreatedAt: at.Add(-20 * time.Minute), UpdatedAt: at.Add(-11 * time.Minute)}
	t := func(m, s int) time.Time {
		return w.CreatedAt.Add(time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
	}
	w.Steps = []protocol.WorkflowStep{
		{Key: "task:aa:0", Seq: 1, Kind: "task", Target: "tsk_1", State: "done", CreatedAt: t(0, 1), UpdatedAt: t(2, 30)},
		{Key: "task:bb:0", Seq: 2, Kind: "task", Target: "tsk_2", State: "done", CreatedAt: t(2, 30), UpdatedAt: t(4, 0)},
		{Key: "reply:cc:0", Seq: 3, Kind: "reply", Target: "tsk_1", Label: "fix 2 issues", State: "done", CreatedAt: t(4, 0), UpdatedAt: t(6, 40)},
		{Key: "reply:dd:0", Seq: 4, Kind: "reply", Target: "tsk_2", Label: "review again", State: "failed", CreatedAt: t(6, 40), UpdatedAt: t(9, 0)},
	}
	return protocol.WorkflowItem{Run: &w}
}

func sampleDoneRun(at time.Time) protocol.WorkflowItem {
	w := sampleWorkflows(at).Runs[1]
	w.ResumeFrom = "wfl_0"
	w.UpdatedAt = w.CreatedAt.Add(4 * time.Minute)
	w.Result = json.RawMessage(`[{"pkg":"internal/auth","pass":true,"issues":[]}]`)
	w.Steps = []protocol.WorkflowStep{{Key: "task:aa:0", Kind: "task", Target: "tsk_3", State: "done",
		CreatedAt: w.CreatedAt.Add(time.Second), UpdatedAt: w.CreatedAt.Add(4 * time.Minute)}}
	return protocol.WorkflowItem{Run: &w}
}

func sample(now time.Time) remote.Snapshot {
	workflows := sampleWorkflows(now)
	saved := workflows.Saved[0]
	saved.Source = sampleSource
	return remote.Snapshot{
		Tasks: []protocol.Task{
			{ID: "tsk_1", Agent: "coder", State: "running", Title: "Add a README", SessionID: "ses_1", CreatedAt: now.Add(-2 * time.Minute)},
			{ID: "tsk_2", Agent: "reviewer", State: "failed", Title: "Review the auth change", CreatedAt: now.Add(-50 * time.Minute)},
			{ID: "tsk_3", Agent: "coder", State: "done", Title: "Write docs", CreatedAt: now.Add(-time.Hour)},
		},
		Workflows: workflows,
		Items: map[string]protocol.WorkflowItem{
			"wfl_1":          sampleRun(now),
			"wfl_2":          sampleDoneRun(now),
			"wfl_3":          sampleLiveRun(now),
			"wfl_4":          sampleFailedRun(now),
			"fix-until-pass": {Saved: &saved, Runs: workflows.Runs[:1]},
		},
		Sessions: map[string]remote.Session{"ses_1": {Events: []ir.Event{{Seq: 1, Type: ir.ItemStarted, At: now,
			Item: &ir.Item{ID: "t1", Kind: ir.ItemToolCall, Status: ir.StatusInProgress, Tool: &ir.ToolCall{
				Name: "Bash", Class: ir.ToolShell, Input: json.RawMessage(`{"command":"go test ./internal/auth/..."}`)}}}}}},
	}
}

type fixture struct {
	p       *Page
	rem     *remote.State
	rt      *ui.Router
	tt      *ui.Tester
	errs    []error
	reports []string
}

func open(t *testing.T, store *local.Store, snap remote.Snapshot, loc string) *fixture {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	confirm := &widget.Confirm{}
	f := &fixture{rem: rem}
	f.p = New(rem, store, confirm, errText, func(msg string) { f.reports = append(f.reports, msg) })
	rem.OnError = func(err error) { f.errs = append(f.errs, err) }
	rem.Seed(snap)
	f.rt = ui.NewRouter(loc)
	f.rt.Transition = ui.TransitionNone
	f.tt = ui.NewTester(func(c *ui.Context) {
		f.rt.View(c, func(r *ui.Route) {
			if r.Match("/workflows/{ref...}") {
				f.p.View(c, r)
				return
			}
			ui.Text(c, "page "+r.Path())
		})
		confirm.View(c)
	}, 1240, 820)
	return f
}

func openSample(t *testing.T, loc string) *fixture {
	t.Helper()
	return open(t, local.New("", nil), sample(time.Now()), loc)
}

func (f *fixture) click(t *testing.T, label string) {
	t.Helper()
	if err := f.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	f.tt.Frame()
}

func (f *fixture) press(t *testing.T, role ui.Role, name string) {
	t.Helper()
	a, ok := f.tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no %v %q: %q", role, name, f.tt.Texts())
	}
	f.tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
	f.tt.Frame()
}

func (f *fixture) want(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if !f.tt.HasText(s) {
			t.Errorf("no %q in %q", s, f.tt.Texts())
		}
	}
}

func (f *fixture) value(t *testing.T, field string) string {
	t.Helper()
	a, ok := f.tt.Access(field)
	if !ok {
		t.Fatalf("no field %q: %q", field, f.tt.Texts())
	}
	return a.Value
}

func (f *fixture) back() {
	f.rt.Back()
	f.tt.Frame()
}

func TestList(t *testing.T) {
	f := openSample(t, route.Workflows())
	f.want(t, "Workflows", "Runs", "Saved", "fix-until-pass", "update-and-review", "asks", "Coder fixes, reviewer checks, until the review passes")
	f.click(t, "update-and-review")
	if f.rt.Location() != route.Workflow("wfl_2") {
		t.Fatalf("the row opened %q", f.rt.Location())
	}
	f.back()
	if f.rt.Location() != route.Workflows() {
		t.Fatalf("the row replaced the list: back opened %q", f.rt.Location())
	}
}

func TestPushes(t *testing.T) {
	f := open(t, local.New("", nil), remote.Snapshot{}, route.Workflows())
	f.rem.UpsertWorkflow(protocol.Workflow{ID: "wfl_1", Title: "Fix the auth bug", State: "running"})
	f.rem.UpsertWorkflow(protocol.Workflow{ID: "wfl_2", Title: "Update the docs", State: "running"})
	f.rem.UpsertWorkflow(protocol.Workflow{ID: "wfl_1", Title: "Fix the auth bug", State: "waiting"})
	runs := f.rem.Workflows().Runs
	if len(runs) != 2 || runs[0].ID != "wfl_2" || runs[1].State != "waiting" {
		t.Fatalf("runs = %+v", runs)
	}
	f.tt.Frame()
	f.want(t, "Fix the auth bug", "Update the docs", "asks")
}

func TestStatus(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	p := New(rem, local.New("", nil), &widget.Confirm{}, errText, func(string) {})
	rem.Seed(remote.Snapshot{Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{
		{ID: "wfl_1", State: "running"}, {ID: "wfl_2", State: "running"}, {ID: "wfl_3", State: "done"},
	}}})
	tt := ui.NewTester(func(c *ui.Context) { ui.Row(c).Children(func() { p.Status(c) }) }, 200, 40)
	if !tt.HasText("2") {
		t.Fatalf("no live count: %q", tt.Texts())
	}
	rem.UpsertWorkflow(protocol.Workflow{ID: "wfl_4", State: "waiting"})
	tt.Frame()
	if tt.HasText("2") {
		t.Fatalf("a waiting run shows the live count: %q", tt.Texts())
	}
}

func TestRun(t *testing.T) {
	f := openSample(t, route.Workflow("wfl_1"))
	f.want(t,
		"The workflow asks", "The review still fails after 5 rounds. Keep the branch?", "keep", "drop",
		"Progress", "Graph", "Rail", "Code", "Review", "Ship", "Waits for your answer", "fix", "2 of 3 rounds", "R2", "R2 · fix round 2",
		"Log", "round 3: 1 issues", "Script", "Cancel workflow",
	)

	f = openSample(t, route.Workflow("wfl_2"))
	f.want(t, "Result", "wfl_0", "\"pass\": true")
	if f.tt.HasText("Cancel workflow") || f.tt.HasText("The workflow asks") {
		t.Error("a done run offers cancel or a question")
	}
}

func TestMissing(t *testing.T) {
	f := openSample(t, route.Workflow("wfl_9"))
	f.want(t, "Workflow not found", "All workflows")
	f.click(t, "All workflows")
	if f.rt.Location() != route.Workflows() {
		t.Fatalf("the action opened %q", f.rt.Location())
	}
	f.back()
	if f.rt.Location() == route.Workflow("wfl_9") {
		t.Fatal("the action pushed the list over the missing run")
	}
}

func TestCancel(t *testing.T) {
	f := openSample(t, route.Workflow("wfl_1"))
	f.click(t, "Cancel workflow")
	f.want(t, "Cancel this workflow?", "Keep running")
	f.click(t, "Cancel workflow")
	if f.tt.HasText("Cancel this workflow?") || len(f.errs) != 1 || !errors.Is(f.errs[0], remote.ErrNoClient) {
		t.Fatalf("after the answer: errors %v: %q", f.errs, f.tt.Texts())
	}
}

func TestOpenQuestionAndResult(t *testing.T) {
	q, ok := openQuestion(*sampleRun(time.Now()).Run)
	if !ok || q.Prompt == "" || len(q.Options) != 2 {
		t.Fatalf("openQuestion = %+v %v", q, ok)
	}
	if _, ok := openQuestion(*sampleDoneRun(time.Now()).Run); ok {
		t.Fatal("a done run has an open question")
	}
	for raw, want := range map[string]string{
		`"plain text"`: "plain text",
		`{"a":1}`:      "{\n  \"a\": 1\n}",
		`42`:           "42",
	} {
		if got := resultText(json.RawMessage(raw)); got != want {
			t.Errorf("resultText(%s) = %q, want %q", raw, got, want)
		}
	}
}

const argsField = `{"goal": "…"}`

func TestSavedWorkflow(t *testing.T) {
	loc := route.Workflow("fix-until-pass")
	f := openSample(t, loc)
	f.want(t, "Run it", "A change that must pass a review", "Phase 2: Review", "Up to 5 rounds", "Arguments", "Run")
	f.click(t, argsField)
	f.tt.Type("{not json")
	f.click(t, "Run")
	if len(f.reports) != 1 || f.reports[0] != "The arguments are not valid JSON." || len(f.errs) != 0 || f.p.busy || f.rt.Location() != loc {
		t.Fatalf("bad arguments: reports %q errors %v busy %v at %q", f.reports, f.errs, f.p.busy, f.rt.Location())
	}

	f = openSample(t, loc)
	f.click(t, "Run")
	if len(f.reports) != 0 || len(f.errs) != 1 || !errors.Is(f.errs[0], remote.ErrNoClient) || f.p.busy || f.rt.Location() != loc {
		t.Fatalf("no arguments: reports %q errors %v busy %v at %q", f.reports, f.errs, f.p.busy, f.rt.Location())
	}
}

func TestRunSummary(t *testing.T) {
	f := openSample(t, route.Workflow("wfl_2"))
	f.want(t, "Status", "Done", "Duration", "Steps", "1 task", "Started by", "You", "wfl_2", "Resumes", "wfl_0")
	f.click(t, "wfl_0")
	if f.rt.Location() != route.Workflow("wfl_0") {
		t.Fatalf("the resume link opened %q", f.rt.Location())
	}
	f.back()
	if f.rt.Location() != route.Workflow("wfl_2") {
		t.Fatalf("the resume link replaced the run: back opened %q", f.rt.Location())
	}

	f = openSample(t, route.Workflow("wfl_4"))
	f.want(t, "“review again” failed in round 2", "go test: 3 failures", "Open task", "Run again from here", "stopped in round 2", "1 failed")
	f.click(t, "Open task")
	if f.rt.Location() != route.Task("tsk_2") {
		t.Fatalf("the failed step opened %q", f.rt.Location())
	}
	f.back()
	if f.rt.Location() != route.Workflow("wfl_4") {
		t.Fatalf("the failed step replaced the run: back opened %q", f.rt.Location())
	}
}

func TestActivity(t *testing.T) {
	f := openSample(t, route.Workflow("wfl_3"))
	if got := f.p.activity("tsk_1"); !strings.Contains(got, "go test ./internal/auth/...") {
		t.Fatalf("activity = %q", got)
	}
	if got := f.p.activity("tsk_3"); got != "" {
		t.Fatalf("a done task has activity %q", got)
	}
	f.want(t, "fix", "round 1 of 3", "planned")
}

func TestViewPref(t *testing.T) {
	store := local.New("", nil)
	f := open(t, store, sample(time.Now()), route.Workflow("wfl_3"))
	f.click(t, "Rail")
	if a, ok := f.tt.AccessByRole(ui.RoleTab, "Rail"); !ok || !a.Selected {
		t.Fatalf("Rail tab = %+v %v", a, ok)
	}
	f.want(t, "2 steps")
	if f.tt.HasText("Write docs") {
		t.Fatalf("the rail shows a step of a folded phase: %q", f.tt.Texts())
	}
	f.press(t, ui.RoleButton, "Code")
	f.want(t, "Write docs")

	f = open(t, store, sample(time.Now()), route.Workflow("wfl_3"))
	if a, ok := f.tt.AccessByRole(ui.RoleTab, "Rail"); !ok || !a.Selected {
		t.Fatalf("a new page did not read the view: Rail tab = %+v %v", a, ok)
	}
	if f.tt.HasText("Write docs") {
		t.Fatalf("a new page kept the open phase: %q", f.tt.Texts())
	}
}

func TestRounds(t *testing.T) {
	f := openSample(t, route.Workflow("wfl_1"))
	f.want(t, "R2 · fix round 2")
	f.click(t, "round 1")
	f.want(t, "R1 · auth")
	if f.tt.HasText("R2 · fix round 2") {
		t.Fatalf("round 2 still shows: %q", f.tt.Texts())
	}
	f.p.Reset()
	f.tt.Frame()
	f.want(t, "R2 · fix round 2")
}

func TestReset(t *testing.T) {
	f := openSample(t, route.Workflow("fix-until-pass"))
	f.click(t, argsField)
	f.tt.Type(`{"goal": "x"}`)
	f.tt.Frame()
	if f.value(t, argsField) == "" {
		t.Fatal("the arguments field took no text")
	}
	f.p.Reset()
	f.tt.Frame()
	if got := f.value(t, argsField); got != "" {
		t.Fatalf("arguments = %q after Reset", got)
	}
}
