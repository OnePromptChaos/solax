package main

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestShots(t *testing.T) {
	dir := os.Getenv("SOLAX_SHOTS")
	if dir == "" {
		t.Skip("set SOLAX_SHOTS to a folder to draw the pages")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{true, false} {
		shots := map[string]func(cn *connector){
			"chat": func(cn *connector) { cn.sh.Replace(route.Chat()) },
			"chat-empty": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) { s.Messages = nil })
			},
			"chat-working": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) {
					s.Messages = append(s.Messages, protocol.Message{ID: "m5", Seq: 5, Author: protocol.Author{Kind: "human"}, Text: "give coder the README task"})
				})
				cn.rem.SetSuperWaiting(true)
			},
			"chat-events": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) {
					sys := func(id, text string) protocol.Message {
						return protocol.Message{ID: id, Seq: int64(len(s.Messages) + 1), Author: protocol.Author{Kind: "system"}, Text: text}
					}
					s.Messages = append(s.Messages,
						sys("e1", "[task tsk_3] agent coder: done"),
						sys("e2", "[task tsk_2] agent reviewer: failed"),
						sys("e3", "[workflow wfl_1] fix-until-pass: asks: The demo loop ran 3 rounds. Ship it?"),
						sys("e4", "[workflow wfl_2] update-and-review: done"),
						sys("e5", "[task tsk_1] agent coder: cancelled by the user"),
					)
				})
			},
			"tasks": func(cn *connector) { cn.sh.Replace(route.Tasks()) },
			"task":  func(cn *connector) { cn.sh.Replace(route.Task("tsk_3")) },
			"task-live": func(cn *connector) {
				cn.sh.Replace(route.Task("tsk_1"))
				seedSample(cn, liveSession(longSteps(time.Now())))
			},
			"agents":          func(cn *connector) { cn.sh.Replace(route.Agents()) },
			"agent-new":       func(cn *connector) { cn.sh.Replace(route.Agents()) },
			"projects":        func(cn *connector) { cn.sh.Replace(route.Projects()) },
			"project-new":     func(cn *connector) { cn.sh.Replace(route.Projects()) },
			"project-managed": func(cn *connector) { cn.sh.Replace(route.Project("prj_3")) },
			"machines":        func(cn *connector) { cn.sh.Replace(route.Machines()) },
			"settings":        func(cn *connector) { cn.sh.Replace(route.Settings()) },
			"tasks-agent":     func(cn *connector) { cn.sh.Replace(route.Tasks()) },
			"tasks-empty": func(cn *connector) {
				cn.sh.Replace(route.Tasks())
				seedSample(cn, func(s *remote.Snapshot) { s.Tasks = nil })
			},
			"chat-unset": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) { s.Agents, s.Messages = nil, nil })
			},
			"palette":       func(cn *connector) { cn.sh.Run("palette.open") },
			"confirm":       func(cn *connector) { cn.sh.Replace(route.Task("tsk_1")) },
			"tasks-flat":    func(cn *connector) { cn.sh.Replace(route.Tasks()) },
			"workflows":     func(cn *connector) { cn.sh.Replace(route.Workflows()) },
			"workflow-run":  func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_1")) },
			"workflow-done": func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-live": func(cn *connector) {
				cn.sh.Replace(route.Workflow("wfl_3"))
				followSample(cn)
			},
			"workflow-live-rail": func(cn *connector) {
				cn.sh.Replace(route.Workflow("wfl_2"))
				followSample(cn)
			},
			"workflow-run-rail":    func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-failed-rail": func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-failed":      func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_4")) },
			"workflow-saved":       func(cn *connector) { cn.sh.Replace(route.Workflow("fix-until-pass")) },
		}
		drive := map[string]func(*connector, *ui.Tester) error{
			"task":        click("2 tools used"),
			"agent-new":   click("New agent"),
			"project-new": click("New project"),
			"confirm":     click("Cancel task"),
			"tasks-agent": groupBy("By agent"),
			"tasks-flat":  groupBy("By none"),

			"workflow-live-rail":   railThen(route.Workflow("wfl_3")),
			"workflow-run-rail":    railThen(route.Workflow("wfl_1")),
			"workflow-failed-rail": railThen(route.Workflow("wfl_4")),
		}
		for page, setup := range shots {
			cn := sampleConnector(t)
			setup(cn)
			tt := ui.NewTester(cn.sh.View, 1000, 640)
			tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
			tt.SetDark(dark)
			tt.SetScale(2)
			if fn, ok := drive[page]; ok {
				if err := fn(cn, tt); err != nil {
					t.Fatalf("%s: %v", page, err)
				}
				tt.Move(0, 0)
			}
			tt.Advance(time.Second)
			tt.Frame()
			name := page
			if dark {
				name += "-dark"
			}
			writePNG(t, filepath.Join(dir, name+".png"), tt)
		}
	}
}

func click(label string) func(*connector, *ui.Tester) error {
	return func(_ *connector, tt *ui.Tester) error { return tt.Click(label) }
}

func railThen(loc string) func(*connector, *ui.Tester) error {
	return func(cn *connector, tt *ui.Tester) error {
		if err := tt.Click("Rail"); err != nil {
			return err
		}
		cn.sh.Replace(loc)
		return nil
	}
}

func groupBy(item string) func(*connector, *ui.Tester) error {
	return func(_ *connector, tt *ui.Tester) error {
		if err := tt.Click("Group tasks"); err != nil {
			return err
		}
		return tt.ChooseMenuItem(item)
	}
}

func writePNG(t *testing.T, path string, tt *ui.Tester) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func sampleConnector(t *testing.T) *connector {
	cn := testConnector(t)
	seedSample(cn, nil)
	return cn
}

func seedSample(cn *connector, edit func(*remote.Snapshot)) {
	s := sampleSnapshot(time.Now())
	if edit != nil {
		edit(&s)
	}
	cn.rem.Seed(s)
	cn.inb.MarkUnread("tsk_2")
}

func followSample(cn *connector) {
	seedSample(cn, liveSession([]ir.Event{{Seq: 1, Type: ir.ItemStarted, At: time.Now(),
		Item: &ir.Item{ID: "t1", Kind: ir.ItemToolCall, Status: ir.StatusInProgress, Tool: bash("go test ./internal/auth/...")}}}))
}

func liveSession(evs []ir.Event) func(*remote.Snapshot) {
	return func(s *remote.Snapshot) {
		s.Tasks[0].SessionID = "ses_1"
		s.Sessions["ses_1"] = remote.Session{Events: evs}
	}
}

func sampleSnapshot(now time.Time) remote.Snapshot {
	workflows := sampleWorkflows(now)
	saved := workflows.Saved[0]
	saved.Source = sampleSource
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "AustiedeMacBook-Pro.local", State: protocol.MachineApproved, Online: true, LastSeen: now,
				Runtimes: []protocol.RuntimeProbe{{Kind: "claude", Version: "2.1.0", OK: true}, {Kind: "pi", Version: "0.9.2", OK: true}, {Kind: "codex", Problem: "not found in PATH"}}},
			{ID: "mac_2", Name: "build-box", State: protocol.MachinePending, LastSeen: now.Add(-3 * time.Hour)},
		},
		Agents: []protocol.Agent{
			{ID: "a1", Name: "coder", Runtime: "pi", Online: true, Machine: "AustiedeMacBook-Pro.local",
				Description: "General coder: implements features, refactors and fixes code"},
			{ID: "a2", Name: "solax", Role: "super", Runtime: "pi", Online: true, Machine: "AustiedeMacBook-Pro.local"},
			{ID: "a3", Name: "reviewer", Runtime: "claude", Machine: "build-box", Model: "haiku",
				Description:  "Reads diffs and points out bugs before merge",
				Instructions: "Review only the diff. Report each bug with a failing test; do not change the style."},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", Kind: "local", MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Path: "~/codes/solax", Online: true,
				Description: "The Solax server, daemon and desktop app"},
			{ID: "prj_2", Name: "app", Kind: "local", MachineID: "mac_2", Machine: "build-box", Path: "~/src/app"},
			{ID: "prj_3", Name: "you-are-doing-a-readme-pass", Kind: "managed", MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local",
				Path: "~/.solax/projects/you-are-doing-a-readme-pass", Online: true, Description: "You are doing a README pass"},
		},
		Tasks: []protocol.Task{
			{ID: "tsk_1", Agent: "coder", Project: "solax", ProjectID: "prj_1", State: "running", Title: "Add a README to the repo", CreatedAt: now.Add(-2 * time.Minute)},
			{ID: "tsk_2", Agent: "reviewer", Project: "app", ProjectID: "prj_2", State: "failed", Title: "Review the auth change", CreatedAt: now.Add(-50 * time.Minute)},
			{ID: "tsk_3", Agent: "coder", Project: "you-are-doing-a-readme-pass", ProjectID: "prj_3", State: "done", Title: "You are doing a README pass", CreatedAt: now.Add(-time.Hour), SessionID: "ses_3",
				Prompt: "Read the repo and write a short README."},
		},
		Workflows: workflows,
		Items: map[string]protocol.WorkflowItem{
			"wfl_1":          sampleRun(now),
			"wfl_2":          sampleDoneRun(now),
			"wfl_3":          sampleLiveRun(now),
			"wfl_4":          sampleFailedRun(now),
			"fix-until-pass": {Saved: &saved, Runs: workflows.Runs[:1]},
		},
		Messages: []protocol.Message{
			{ID: "m1", Seq: 1, Author: protocol.Author{Kind: "human"}, Text: "hello", CreatedAt: now},
			{ID: "m2", Seq: 2, Author: protocol.Author{Kind: "super"}, Text: "Hi! I'm the Solax router. I dispatch work to your coding agents on your machines. What would you like done today?", CreatedAt: now},
			{ID: "m3", Seq: 3, Author: protocol.Author{Kind: "human"}, Text: "can you add another pi as coder?", CreatedAt: now},
			{ID: "m4", Seq: 4, Author: protocol.Author{Kind: "super"}, Text: "You can run it yourself in a terminal:\n\n```bash\nsolax agent add coder --runtime pi --dir ~/codes \\\n    --desc \"General coder: implements features\"\n```\n\nThen tell me what to give it.", CreatedAt: now},
		},
		Sessions: map[string]remote.Session{"ses_3": {Events: []ir.Event{
			done(1, ir.Item{ID: "u1", Kind: ir.ItemUserMessage, Text: "Read the repo and write a short README."}, now),
			done(2, ir.Item{ID: "r1", Kind: ir.ItemReasoning, Text: "Look at the layout of the repo first, then at the commands."}, now.Add(3*time.Second)),
			done(3, ir.Item{ID: "t1", Kind: ir.ItemToolCall, Tool: bash("ls -la")}, now),
			done(4, ir.Item{ID: "t2", Kind: ir.ItemToolCall, Tool: bash("go list ./...")}, now),
			done(5, ir.Item{ID: "a1", Kind: ir.ItemAgentMessage, Text: "I wrote `README.md`. It covers:\n\n- what Solax is\n- how to run the server and the daemon\n- how to pair a machine"}, now),
			done(6, ir.Item{ID: "u2", Kind: ir.ItemUserMessage, Text: "Add a section on the desktop app too."}, now),
			done(7, ir.Item{ID: "t3", Kind: ir.ItemToolCall, Tool: bash("cat apps/desktop/README.md")}, now),
			done(8, ir.Item{ID: "a2", Kind: ir.ItemAgentMessage, Text: "Done. The new section links to `apps/desktop/README.md`."}, now),
		}}},
	}
}

func longSteps(now time.Time) []ir.Event {
	evs := []ir.Event{done(1, ir.Item{ID: "u1", Kind: ir.ItemUserMessage, Text: "Add a README to the repo."}, now)}
	thoughts := []string{
		"The command failed: unknown command \"job\". The CLI may have changed; the help said \"task send\". Let me check the current help.",
		"The CLI has been updated: job is now task. The command is solax task send. Let me use that.",
		"Look at the layout of the repo first, then at the commands it has.",
	}
	for i := range 9 {
		seq := uint64(2 + 2*i)
		evs = append(evs,
			done(seq, ir.Item{ID: fmt.Sprintf("r%d", i), Kind: ir.ItemReasoning, Text: thoughts[i%len(thoughts)]}, now),
			done(seq+1, ir.Item{ID: fmt.Sprintf("t%d", i), Kind: ir.ItemToolCall, Tool: bash(fmt.Sprintf("solax task send tester step %d", i))}, now))
	}
	return evs
}

func bash(cmd string) *ir.ToolCall {
	return &ir.ToolCall{Name: "Bash", Class: ir.ToolShell, Input: json.RawMessage(`{"command":"` + cmd + `"}`), Output: "ok"}
}

func done(seq uint64, it ir.Item, at time.Time) ir.Event {
	if it.Status == "" {
		it.Status = ir.StatusCompleted
	}
	return ir.Event{Seq: seq, Type: ir.ItemCompleted, Item: &it, At: at}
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
