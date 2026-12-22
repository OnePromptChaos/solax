package remotetest

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func earlierToday(now time.Time, back time.Duration) time.Time {
	t := now.Add(-back)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if t.Before(start) {
		return start
	}
	return t
}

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
		Bots: []protocol.Bot{
			{ID: "b1", Name: "coder", Runtime: "pi", Online: true, Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", MaxConcurrent: 4,
				Description: "General coder: implements features, refactors and fixes code"},
			{ID: "b2", Name: "solax", Runtime: "pi", Online: true, Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", MaxConcurrent: 4},
			{ID: "b3", Name: "reviewer", Runtime: "claude", Machine: "build-box", MachineID: "mac_2", Model: "haiku", MaxConcurrent: 4,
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
			{ID: "tsk_1", TargetKind: protocol.TargetDirect, MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Runtime: protocol.KindClaude, Project: "solax", ProjectID: "prj_1", State: "running", Title: "Add a README to the repo", CreatedAt: now.Add(-2 * time.Minute)},
			{ID: "tsk_2", TargetKind: protocol.TargetBot, Bot: "reviewer", BotID: "b3", MachineID: "mac_2", Machine: "build-box", Runtime: protocol.KindClaude, Project: "app", ProjectID: "prj_2", State: "failed", Title: "Review the auth change", CreatedAt: now.Add(-50 * time.Minute)},
			{ID: "tsk_3", TargetKind: protocol.TargetBot, Bot: "coder", BotID: "b1", MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Runtime: protocol.KindPi, Project: "you-are-doing-a-readme-pass", ProjectID: "prj_3", State: "done", Title: "You are doing a README pass", CreatedAt: earlierToday(now, time.Hour), SessionID: "ses_3",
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
		Chats: []protocol.Chat{{ID: "cht_main", SessionID: "ses_s"}},
		Sessions: map[string]remote.Session{
			"ses_s": {Events: []protocol.Event{
				Event(1, now, protocol.UserMessage("m1", "hello")),
				Event(2, now, protocol.AgentMessage("m2", "Hi! I'm the Solax router. I dispatch work to your coding agents on your machines. What would you like done today?")),
				Event(3, now, protocol.UserMessage("m3", "can you add another pi as coder?")),
				Event(4, now, protocol.AgentMessage("m4", "You can run it yourself in a terminal:\n\n```bash\nsolax bot add coder --runtime pi \\\n    --desc \"General coder: implements features\"\n```\n\nThen tell me what to give it.")),
			}},
			"ses_3": {Events: []protocol.Event{
				Event(1, now, protocol.UserMessage("u1", "Read the repo and write a short README.")),
				Event(2, now.Add(3*time.Second), protocol.AgentThought("r1", "Look at the layout of the repo first, then at the commands.")),
				Event(3, now, Bash("t1", "ls -la", acp.ToolCallStatusCompleted)),
				Event(4, now, Bash("t2", "go list ./...", acp.ToolCallStatusCompleted)),
				Event(5, now, protocol.AgentMessage("a1", "I wrote `README.md`. It covers:\n\n- what Solax is\n- how to run the server and the daemon\n- how to pair a machine")),
				Event(6, now, protocol.UserMessage("u2", "Add a section on the desktop app too.")),
				Event(7, now, Bash("t3", "cat apps/desktop/README.md", acp.ToolCallStatusCompleted)),
				Event(8, now, protocol.AgentMessage("a2", "Done. The new section links to `apps/desktop/README.md`.")),
			}}},
	}
}

func LongSession(now time.Time) []protocol.Event {
	evs := []protocol.Event{Event(1, now, protocol.UserMessage("u1", "Add a README to the repo."))}
	thoughts := []string{
		"The command failed: unknown command \"job\". The CLI may have changed; the help said \"task send\". Let me check the current help.",
		"The CLI has been updated: job is now task. The command is solax task send. Let me use that.",
		"Look at the layout of the repo first, then at the commands it has.",
	}
	for i := range 9 {
		seq := uint64(2 + 2*i)
		evs = append(evs,
			Event(seq, now, protocol.AgentThought(fmt.Sprintf("r%d", i), thoughts[i%len(thoughts)])),
			Event(seq+1, now, Bash(fmt.Sprintf("t%d", i), fmt.Sprintf("solax task send tester step %d", i), acp.ToolCallStatusCompleted)))
	}
	return evs
}

// Bash returns a Bash tool call with the status. A completed call printed
// "ok".
func Bash(id, cmd string, status acp.ToolCallStatus) acp.SessionUpdate {
	call := acp.SessionUpdateToolCallUpdate{
		ToolCallID: acp.ToolCallID(id),
		Name:       optional.Of("Bash"),
		Kind:       optional.Of(acp.ToolKindExecute),
		Status:     optional.Of(status),
		RawInput:   jsontext.Value(`{"command":"` + cmd + `"}`),
	}
	if status == acp.ToolCallStatusCompleted {
		call.Content = protocol.ToolOutput("ok")
	}
	return call
}

func Event(seq uint64, at time.Time, u acp.SessionUpdate) protocol.Event {
	e := protocol.NewEvent("", u)
	e.Seq, e.At = seq, at
	return e
}

func AddReport(s *remote.Session, kind, id, name, state, question string) {
	child := acp.SessionID(protocol.PublicSessionID(kind, id))
	root := acp.SessionID("chat/cht_main")
	var meta acp.Meta
	_ = meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: kind, ID: id, ParentID: string(root), RootID: string(root)})
	sub := acp.SessionUpdateSubagentUpdate{
		SessionID: child, Title: optional.Of(name), Meta: optional.Of(meta),
		State: optional.Of(protocol.ChildState(protocol.TaskState(state), "")),
	}
	var report acp.Meta
	_ = report.Set(protocol.ACPChildKey, protocol.Child{Kind: protocol.ChildKind(kind), State: state, Question: question})
	m := acp.SessionUpdateSessionMessage{
		MessageID:          acp.MessageID(fmt.Sprintf("report-%d", len(s.Events))),
		RecipientSessionID: optional.Of(root), SenderSessionID: optional.Of(child),
		Content: optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: name + " " + state}}),
		Meta:    optional.Of(report),
	}
	s.Events = append(s.Events, Event(0, time.Now(), sub), Event(uint64(len(s.Events)+1), time.Now(), m))
}

const source = `export const meta = {
  name: "fix-until-pass",
  description: "Coder fixes, reviewer checks, until the review passes",
  whenToUse: "A change that must pass a review",
  phases: [
    { title: "Code" },
    { title: "Review", detail: "Up to 5 rounds" },
    { title: "Ship", detail: "Open a pull request" },
  ],
};

const VERDICT = {
  type: "object",
  properties: { pass: { type: "boolean" }, issues: { type: "array", items: { type: "string" } } },
  required: ["pass", "issues"],
};

export async function run(wf: Workflow, args: { goal: string; branch: string; maxRounds?: number }) {
  const max = args.maxRounds ?? 5;
  wf.phase("Code");
  let code = await wf.task("coder", ` + "`Implement: ${args.goal} on branch ${args.branch}`" + `, { label: "Implement changes" });

  wf.phase("Review");
  wf.round("fix", 1, max);
  let review = await wf.task("reviewer", ` + "`Review ${args.branch} for: ${args.goal}`" + `, { label: "Review diff", schema: VERDICT });
  for (let round = 2; !review.data.pass && round <= max; round++) {
    wf.round("fix", round, max);
    code = await wf.reply(code.id, "Fix review issues:\n" + review.data.issues.join("\n"), { label: "Apply fixes" });
    review = await wf.reply(review.id, "Re-review the pushed fixes.", { label: "Re-review", schema: VERDICT });
  }
  wf.round(null);

  if (!review.data.pass) {
    const a = await wf.ask("The review still fails after 5 rounds. Keep the branch?", ["keep", "drop"]);
    return { pass: false, choice: a.choice };
  }
  return { pass: true, summary: code.result };
}`

func workflows(at time.Time) protocol.WorkflowList {
	return protocol.WorkflowList{
		Saved: []protocol.SavedWorkflow{{
			Name: "fix-until-pass", Description: "Coder fixes, reviewer checks, until the review passes",
			Meta: fixMeta(),
		}},
		Runs: []protocol.Workflow{
			{ID: "wfl_1", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "human", State: "waiting", CreatedAt: at.Add(-12 * time.Minute)},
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
		{Key: "ask:ee:0", Seq: 5, Kind: "ask", Question: &protocol.WorkflowQuestion{Prompt: "The review still fails after 5 rounds. Keep the branch?", Options: []string{"keep", "drop"}},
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
		{Key: "bots:aa:0", Seq: 1, Kind: "bots", Phase: "Code", State: "done", CreatedAt: t(0, 0), UpdatedAt: t(0, 1)},
		{Key: "task:bb:0", Seq: 2, Kind: "task", Target: "tsk_3", Phase: "Code", State: "done", CreatedAt: t(0, 1), UpdatedAt: t(2, 14)},
		{Key: "task:cc:0", Seq: 3, Kind: "task", Target: "tsk_2", Phase: "Review", Loop: "fix", Round: 1, MaxRounds: 3,
			State: "pending", CreatedAt: t(2, 14), UpdatedAt: t(2, 14)},
		{Key: "task:dd:0", Seq: 4, Kind: "task", Target: "tsk_1", Phase: "Review", Label: "go test ./internal/auth/...", Loop: "fix", Round: 1, MaxRounds: 3,
			State: "pending", CreatedAt: t(2, 15), UpdatedAt: t(2, 15)},
	}
	return protocol.WorkflowItem{Run: &w}
}

func startedRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_5", Name: "fix-until-pass", Title: "fix-until-pass", RequestedBy: "human", State: "running",
		Source: source, Meta: fixMeta(), CreatedAt: at.Add(-4 * time.Second)}
	return protocol.WorkflowItem{Run: &w}
}

func failedRun(at time.Time) protocol.WorkflowItem {
	w := protocol.Workflow{ID: "wfl_4", Title: "update-and-review", RequestedBy: "human", State: "failed",
		Error: "task tsk_2 (bot reviewer) failed: go test: 3 failures", Source: source,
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
