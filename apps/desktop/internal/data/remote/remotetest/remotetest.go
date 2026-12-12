package remotetest

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func Snapshot(now time.Time) remote.Snapshot {
	list := workflows(now)
	saved := list.Saved[0]
	saved.Source = source
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "AustiedeMacBook-Pro.local", State: protocol.MachineApproved, Online: true, LastSeen: now,
				Runtimes: []protocol.RuntimeProbe{
					{Kind: "claude", Version: "2.1.0", OK: true, Caps: protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeSteer: true, protocol.ModeFollowUp: true, protocol.ModeInterrupt: true, protocol.ModeCommand: true}}, Commands: []command.Command{
						{Name: "clear", Description: "Clear conversation history", Aliases: []string{"reset", "new"}, Source: command.SourceBuiltin, Scope: command.ScopeSuper, Resets: true},
						{Name: "compact", Description: "Compact conversation history", ArgsHint: "[instructions]", Source: command.SourceBuiltin},
						{Name: "vim", Description: "Toggle Vim editor mode", Source: command.SourceBuiltin, Unsupported: command.UnsupportedTerminal},
					}},
					{Kind: "pi", Version: "0.9.2", OK: true, Caps: protocol.Caps{Native: map[protocol.InputMode]bool{protocol.ModePrompt: true, protocol.ModeSteer: true, protocol.ModeFollowUp: true, protocol.ModeInterrupt: true, protocol.ModeCommand: true}}, Commands: []command.Command{
						{Name: "new", Description: "Start a new session", Aliases: []string{"clear", "reset"}, Source: command.SourceBuiltin, Scope: command.ScopeSuper, Resets: true},
						{Name: "compact", Description: "Compact session context", ArgsHint: "[instructions]", Source: command.SourceBuiltin},
						{Name: "tree", Description: "Browse conversation tree in TUI", Source: command.SourceBuiltin, Unsupported: command.UnsupportedTerminal},
					}},
					{Kind: "codex", Problem: "not found in PATH"},
				}},
			{ID: "mac_2", Name: "build-box", State: protocol.MachinePending, LastSeen: now.Add(-3 * time.Hour)},
		},
		Agents: []protocol.Agent{
			{ID: "a1", Name: "coder", Runtime: "pi", Online: true, Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", MaxConcurrent: 4,
				Description: "General coder: implements features, refactors and fixes code"},
			{ID: "a2", Name: "solax", Role: "super", Runtime: "pi", Online: true, Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", MaxConcurrent: 4},
			{ID: "a3", Name: "reviewer", Runtime: "claude", Machine: "build-box", MachineID: "mac_2", Model: "haiku", MaxConcurrent: 4,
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
		Workflows: list,
		Items: map[string]protocol.WorkflowItem{
			"wfl_1":          waitingRun(now),
			"wfl_2":          doneRun(now),
			"wfl_3":          liveRun(now),
			"wfl_4":          failedRun(now),
			"wfl_5":          startedRun(now),
			"fix-until-pass": {Saved: &saved, Runs: list.Runs[:1]},
		},
		Messages: []protocol.Message{
			{ID: "m1", Seq: 1, Author: protocol.Author{Kind: "human"}, Text: "hello", CreatedAt: now},
			{ID: "m2", Seq: 2, Author: protocol.Author{Kind: "super"}, Text: "Hi! I'm the Solax router. I dispatch work to your coding agents on your machines. What would you like done today?", CreatedAt: now},
			{ID: "m3", Seq: 3, Author: protocol.Author{Kind: "human"}, Text: "can you add another pi as coder?", CreatedAt: now},
			{ID: "m4", Seq: 4, Author: protocol.Author{Kind: "super"}, Text: "You can run it yourself in a terminal:\n\n```bash\nsolax agent add coder --runtime pi --dir ~/codes \\\n    --desc \"General coder: implements features\"\n```\n\nThen tell me what to give it.", CreatedAt: now},
		},
		Sessions: map[string]remote.Session{"ses_3": {Events: []protocol.Event{
			Completed(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "Read the repo and write a short README."}, now),
			Completed(2, protocol.Item{ID: "r1", Kind: protocol.ItemReasoning, Text: "Look at the layout of the repo first, then at the commands."}, now.Add(3*time.Second)),
			Completed(3, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: Bash("ls -la")}, now),
			Completed(4, protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Tool: Bash("go list ./...")}, now),
			Completed(5, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "I wrote `README.md`. It covers:\n\n- what Solax is\n- how to run the server and the daemon\n- how to pair a machine"}, now),
			Completed(6, protocol.Item{ID: "u2", Kind: protocol.ItemUserMessage, Text: "Add a section on the desktop app too."}, now),
			Completed(7, protocol.Item{ID: "t3", Kind: protocol.ItemToolCall, Tool: Bash("cat apps/desktop/README.md")}, now),
			Completed(8, protocol.Item{ID: "a2", Kind: protocol.ItemAgentMessage, Text: "Done. The new section links to `apps/desktop/README.md`."}, now),
		}}},
	}
}

func LongSession(now time.Time) []protocol.Event {
	evs := []protocol.Event{Completed(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "Add a README to the repo."}, now)}
	thoughts := []string{
		"The command failed: unknown command \"job\". The CLI may have changed; the help said \"task send\". Let me check the current help.",
		"The CLI has been updated: job is now task. The command is solax task send. Let me use that.",
		"Look at the layout of the repo first, then at the commands it has.",
	}
	for i := range 9 {
		seq := uint64(2 + 2*i)
		evs = append(evs,
			Completed(seq, protocol.Item{ID: fmt.Sprintf("r%d", i), Kind: protocol.ItemReasoning, Text: thoughts[i%len(thoughts)]}, now),
			Completed(seq+1, protocol.Item{ID: fmt.Sprintf("t%d", i), Kind: protocol.ItemToolCall, Tool: Bash(fmt.Sprintf("solax task send tester step %d", i))}, now))
	}
	return evs
}

func Bash(cmd string) *protocol.ToolCall {
	return &protocol.ToolCall{Name: "Bash", Class: protocol.ToolShell, Input: json.RawMessage(`{"command":"` + cmd + `"}`), Output: "ok"}
}

func Completed(seq uint64, it protocol.Item, at time.Time) protocol.Event {
	if it.Status == "" {
		it.Status = protocol.StatusCompleted
	}
	return protocol.Event{Seq: seq, At: at, UpdateSessionNotification: acp.UpdateSessionNotification{Update: protocol.FinishItem(it)}}
}

const source = `export const meta = { name: "fix-until-pass", description: "Coder fixes, reviewer checks, until the review passes" };

export async function run(wf, args) {
  let code = await wf.task("coder", args.goal);
  let review = await wf.task("reviewer", "Review: " + args.goal, { schema: VERDICT });
  return review.data;
}`

func workflows(at time.Time) protocol.WorkflowList {
	return protocol.WorkflowList{
		Saved: []protocol.SavedWorkflow{{
			Name: "fix-until-pass", Description: "Coder fixes, reviewer checks, until the review passes",
			Meta: fixMeta(),
		}},
		Runs: []protocol.Workflow{
			{ID: "wfl_1", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "super", State: "waiting", CreatedAt: at.Add(-12 * time.Minute)},
			{ID: "wfl_2", Title: "update-and-review", RequestedBy: "human", State: "done", CreatedAt: at.Add(-2 * time.Hour)},
		},
	}
}

func fixMeta() protocol.WorkflowMeta {
	return protocol.WorkflowMeta{
		Name: "fix-until-pass", WhenToUse: "A change that must pass a review",
		Phases: []protocol.WorkflowPhase{{Title: "Code"}, {Title: "Review", Detail: "Up to 5 rounds"}, {Title: "Ship", Detail: "Open a pull request"}},
	}
}

func waitingRun(at time.Time) protocol.WorkflowItem {
	w := workflows(at).Runs[0]
	w.Source, w.Meta, w.Logs = source, fixMeta(), "round 2: 3 issues\nround 3: 1 issues\n"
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

func liveRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_3", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "human", State: "running",
		Source: source, Meta: fixMeta(), CreatedAt: at.Add(-3 * time.Minute)}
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

func startedRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_5", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "super", State: "running",
		Source: source, Meta: fixMeta(), CreatedAt: at.Add(-4 * time.Second)}
	return protocol.WorkflowItem{Run: &w}
}

func failedRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_4", Title: "update-and-review", RequestedBy: "human", State: "failed",
		Error: "task tsk_2 (agent reviewer) failed: go test: 3 failures", Source: source,
		Meta:      protocol.WorkflowMeta{Phases: []protocol.WorkflowPhase{{Title: "Update"}, {Title: "Review"}, {Title: "Release"}}},
		CreatedAt: at.Add(-20 * time.Minute), UpdatedAt: at.Add(-11 * time.Minute)}
	t := func(m, s int) time.Time {
		return w.CreatedAt.Add(time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
	}
	w.Steps = []protocol.WorkflowStep{
		{Key: "task:aa:0", Seq: 1, Kind: "task", Target: "tsk_1", Phase: "Update", State: "done", CreatedAt: t(0, 1), UpdatedAt: t(2, 30)},
		{Key: "task:bb:0", Seq: 2, Kind: "task", Target: "tsk_2", Phase: "Review", State: "done", CreatedAt: t(2, 30), UpdatedAt: t(4, 0)},
		{Key: "reply:cc:0", Seq: 3, Kind: "reply", Target: "tsk_1", Phase: "Review", Label: "fix 2 issues", State: "done", CreatedAt: t(4, 0), UpdatedAt: t(6, 40)},
		{Key: "reply:dd:0", Seq: 4, Kind: "reply", Target: "tsk_2", Phase: "Review", Label: "review again", State: "failed", CreatedAt: t(6, 40), UpdatedAt: t(9, 0)},
	}
	return protocol.WorkflowItem{Run: &w}
}

func doneRun(at time.Time) protocol.WorkflowItem {
	w := workflows(at).Runs[1]
	w.ResumeFrom = "wfl_0"
	w.UpdatedAt = w.CreatedAt.Add(4 * time.Minute)
	w.Result = json.RawMessage(`[{"pkg":"internal/auth","pass":true,"issues":[]}]`)
	w.Steps = []protocol.WorkflowStep{{Key: "task:aa:0", Kind: "task", Target: "tsk_3", State: "done",
		CreatedAt: w.CreatedAt.Add(time.Second), UpdatedAt: w.CreatedAt.Add(4 * time.Minute)}}
	return protocol.WorkflowItem{Run: &w}
}
