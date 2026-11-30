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
		shots := map[string]func(d *desktop){
			"chat": func(d *desktop) { d.sh.Replace(route.Chat()) },
			"chat-empty": func(d *desktop) {
				d.sh.Replace(route.Chat())
				seedSample(d, func(s *remote.Snapshot) { s.Messages = nil })
			},
			"chat-working": func(d *desktop) {
				d.sh.Replace(route.Chat())
				seedSample(d, func(s *remote.Snapshot) {
					s.Messages = append(s.Messages, protocol.Message{ID: "m5", Seq: 5, Author: protocol.Author{Kind: "human"}, Text: "give coder the README task"})
				})
				d.rem.SetSuperWaiting(true)
			},
			"chat-events": func(d *desktop) {
				d.sh.Replace(route.Chat())
				seedSample(d, func(s *remote.Snapshot) {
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
			"tasks": func(d *desktop) { d.sh.Replace(route.Tasks()) },
			"task":  func(d *desktop) { d.sh.Replace(route.Task("tsk_3")) },
			"task-live": func(d *desktop) {
				d.sh.Replace(route.Task("tsk_1"))
				seedSample(d, liveSession(longSteps(time.Now())))
			},
			"agents":          func(d *desktop) { d.sh.Replace(route.Agents()) },
			"agent-new":       func(d *desktop) { d.sh.Replace(route.Agents()) },
			"projects":        func(d *desktop) { d.sh.Replace(route.Projects()) },
			"project-new":     func(d *desktop) { d.sh.Replace(route.Projects()) },
			"project-managed": func(d *desktop) { d.sh.Replace(route.Project("prj_3")) },
			"machines":        func(d *desktop) { d.sh.Replace(route.Machines()) },
			"settings":        func(d *desktop) { d.sh.Replace(route.Settings()) },
			"tasks-agent":     func(d *desktop) { d.sh.Replace(route.Tasks()) },
			"tasks-empty": func(d *desktop) {
				d.sh.Replace(route.Tasks())
				seedSample(d, func(s *remote.Snapshot) { s.Tasks = nil })
			},
			"chat-unset": func(d *desktop) {
				d.sh.Replace(route.Chat())
				seedSample(d, func(s *remote.Snapshot) { s.Agents, s.Messages = nil, nil })
			},
			"palette":       func(d *desktop) { d.sh.Run("palette.open") },
			"confirm":       func(d *desktop) { d.sh.Replace(route.Task("tsk_1")) },
			"tasks-flat":    func(d *desktop) { d.sh.Replace(route.Tasks()) },
			"workflows":     func(d *desktop) { d.sh.Replace(route.Workflows()) },
			"workflow-run":  func(d *desktop) { d.sh.Replace(route.Workflow("wfl_1")) },
			"workflow-done": func(d *desktop) { d.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-live": func(d *desktop) {
				d.sh.Replace(route.Workflow("wfl_3"))
				followSample(d)
			},
			"workflow-live-rail": func(d *desktop) {
				d.sh.Replace(route.Workflow("wfl_3"))
				d.wf.view = viewRail
				followSample(d)
			},
			"workflow-run-rail": func(d *desktop) {
				d.sh.Replace(route.Workflow("wfl_1"))
				d.wf.view = viewRail
			},
			"workflow-failed-rail": func(d *desktop) {
				d.sh.Replace(route.Workflow("wfl_4"))
				d.wf.view = viewRail
			},
			"workflow-failed": func(d *desktop) { d.sh.Replace(route.Workflow("wfl_4")) },
			"workflow-saved":  func(d *desktop) { d.sh.Replace(route.Workflow("fix-until-pass")) },
		}
		drive := map[string]func(*ui.Tester) error{
			"task":        click("2 tools used"),
			"agent-new":   click("New agent"),
			"project-new": click("New project"),
			"confirm":     click("Cancel task"),
			"tasks-agent": groupBy("By agent"),
			"tasks-flat":  groupBy("By none"),
		}
		for page, setup := range shots {
			d := sampleDesktop(t)
			setup(d)
			tt := ui.NewTester(d.sh.View, 1000, 640)
			tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
			tt.SetDark(dark)
			tt.SetScale(2)
			if fn, ok := drive[page]; ok {
				if err := fn(tt); err != nil {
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

func click(label string) func(*ui.Tester) error {
	return func(tt *ui.Tester) error { return tt.Click(label) }
}

func groupBy(item string) func(*ui.Tester) error {
	return func(tt *ui.Tester) error {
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

func sampleDesktop(t *testing.T) *desktop {
	d := testDesktop(t)
	seedSample(d, nil)
	return d
}

func seedSample(d *desktop, edit func(*remote.Snapshot)) {
	s := sampleSnapshot(time.Now())
	if edit != nil {
		edit(&s)
	}
	d.rem.Seed(s)
	d.inb.MarkUnread("tsk_2")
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
