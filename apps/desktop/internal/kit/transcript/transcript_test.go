package transcript

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func shell(id, cmd string, status acp.ToolCallStatus) acp.SessionUpdate {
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

func event(seq uint64, at time.Time, u acp.SessionUpdate) protocol.Event {
	e := protocol.NewEvent("", u)
	e.Seq, e.At = seq, at
	return e
}

func kinds(bs []Block) []blockKind {
	out := make([]blockKind, len(bs))
	for i, b := range bs {
		out[i] = b.kind
	}
	return out
}

func TestEventBlocks(t *testing.T) {
	t0 := time.Unix(1000, 0)
	evs := []protocol.Event{
		event(1, t0, protocol.UserMessage("u1", "fix it")),
		event(2, t0, protocol.ThoughtStart("r1")),
		event(3, t0.Add(2*time.Second), protocol.AgentThought("r1", "Let me look.")),
		event(4, t0, shell("t1", "ls", acp.ToolCallStatusInProgress)),
		event(5, t0.Add(time.Second), shell("t1", "ls", acp.ToolCallStatusCompleted)),
		event(6, t0, protocol.AgentThought("r2", "")),
		event(7, t0, protocol.AgentMessage("a1", "Done.")),
		event(8, t0, shell("t2", "go test", acp.ToolCallStatusInProgress)),
	}
	bs := eventBlocks(evs, nil, true)
	want := []blockKind{blockUser, blockSteps, blockReply, blockSteps}
	if got := kinds(bs); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	g := bs[1]
	if len(g.steps) != 2 || g.live || g.key != "steps-thought/r1" {
		t.Fatalf("first group = %+v", g)
	}
	if g.steps[0].took != 2*time.Second || stepsTitle(g) != "1 tool used" {
		t.Fatalf("took = %v, title = %q", g.steps[0].took, stepsTitle(g))
	}
	if last := bs[3]; !last.live || stepsTitle(last) != "Running go test" {
		t.Fatalf("live group = %+v, title %q", last, stepsTitle(last))
	}

	live := map[int]string{7: "hmm", 8: "Almost"}
	active := append(slices.Clone(evs[:7]), event(0, t0, protocol.ThoughtStart("r9")), event(0, t0, protocol.MessageStart("z9")))
	bs = eventBlocks(active, live, true)
	if got := kinds(bs); !slices.Equal(got, []blockKind{blockUser, blockSteps, blockReply, blockSteps, blockReply}) {
		t.Fatalf("live kinds = %v", got)
	}
	if !bs[3].live || stepsTitle(bs[3]) != "Thinking" || !bs[4].live {
		t.Fatalf("live blocks = %+v", bs[3:])
	}
}

func TestEndTurnStopsOpenSteps(t *testing.T) {
	t0 := time.Unix(1000, 0)
	open := event(1, t0, shell("t1", "cat x", acp.ToolCallStatusInProgress))
	for _, end := range []struct {
		update acp.SessionUpdate
		want   acp.ToolCallStatus
	}{
		{protocol.EndTurn("", nil), acp.ToolCallStatusCompleted},
		{protocol.Cancelled(nil), acp.ToolCallStatusCancelled},
		{protocol.Failed("boom", nil), acp.ToolCallStatusCancelled},
	} {
		bs := eventBlocks([]protocol.Event{open, event(2, t0, end.update)}, nil, false)
		if len(bs) == 0 || bs[0].live || bs[0].steps[0].status != end.want {
			t.Errorf("turn %s: blocks %+v; want a stopped step with status %s", end.update.Tag(), bs, end.want)
		}
	}
	if bs := eventBlocks([]protocol.Event{open}, nil, true); !bs[0].steps[0].running() {
		t.Error("open turn: the step does not run")
	}
}

func TestLateCompletionStopsEarlierGroup(t *testing.T) {
	t0 := time.Unix(1000, 0)
	evs := []protocol.Event{
		event(1, t0, shell("t1", "python3 slow.py", acp.ToolCallStatusInProgress)),
		event(2, t0, protocol.AgentMessage("a1", "The test still runs.")),
		event(3, t0, shell("t2", "rg epoch", acp.ToolCallStatusInProgress)),
		event(4, t0.Add(30*time.Second), shell("t1", "python3 slow.py", acp.ToolCallStatusCompleted)),
	}
	bs := eventBlocks(evs, nil, true)
	if got, want := kinds(bs), []blockKind{blockSteps, blockReply, blockSteps}; !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if first := bs[0]; first.live || len(first.steps) != 1 || first.steps[0].running() || first.steps[0].took != 30*time.Second {
		t.Fatalf("first group = %+v; want one completed step", first)
	}
	if last := bs[2]; !last.live || len(last.steps) != 1 || last.steps[0].id != "t2" {
		t.Fatalf("live group = %+v; want only t2", last)
	}
}

func association(id acp.SessionID, obj protocol.ACPObject, state acp.StateUpdate) acp.SessionUpdateSubagentUpdate {
	var meta acp.Meta
	_ = meta.Set(protocol.ACPObjectKey, obj)
	return acp.SessionUpdateSubagentUpdate{SessionID: id, Title: optional.Of("coder"), State: optional.Of(state), Meta: optional.Of(meta)}
}

func report(id, body string, sender acp.SessionID) acp.SessionUpdateSessionMessage {
	return acp.SessionUpdateSessionMessage{
		MessageID: acp.MessageID(id), SenderSessionID: optional.Of(sender),
		Content: optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: body}}),
	}
}

func TestChatBlocks(t *testing.T) {
	t0 := time.Unix(1000, 0)
	child := association("opaque", protocol.ACPObject{ID: "tsk_1", Kind: "task", Code: "T-12"}, protocol.ChildState(protocol.TaskDone, ""))
	evs := []protocol.Event{
		event(0, t0, child),
		event(1, t0, protocol.UserMessage("same", "add a README")),
		event(2, t0, shell("t1", "solax task send coder", acp.ToolCallStatusCompleted)),
		event(3, t0, protocol.AgentMessage("same", "Done.")),
		event(4, t0, report("same", "README is ready.", "opaque")),
		event(5, t0, shell("t2", "solax task get tsk_1", acp.ToolCallStatusCompleted)),
		event(6, t0, protocol.AgentMessage("a2", "Done.")),
		event(7, t0, shell("t3", "solax tasks", acp.ToolCallStatusCompleted)),
	}
	bs := ChatBlocks(evs, nil, true)
	want := []blockKind{blockUser, blockSteps, blockReply, blockEvent, blockSteps, blockReply, blockSteps}
	if got := kinds(bs); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if bs[1].steps[0].id != "t1" || bs[4].steps[0].id != "t2" || bs[3].ev != (chatEvent{kind: "task", id: "tsk_1", name: "coder", code: "T-12", state: "done", detail: "README is ready."}) {
		t.Fatalf("blocks = %+v", bs)
	}
	if bs[0].key == bs[2].key || bs[2].key == bs[3].key || bs[2].key == bs[5].key {
		t.Fatal("messages with the same ID or text share a row")
	}
	if !bs[6].live || bs[6].key != "steps-t3" {
		t.Fatalf("tail = %+v", bs[6])
	}
	if bs := ChatBlocks(evs[3:5], nil, false); len(bs) != 2 || bs[0].text != "Done." || bs[1].text != "README is ready." {
		t.Fatalf("unlinked report missing: %+v", bs)
	}
}

func TestTranscriptFontSize(t *testing.T) {
	t.Cleanup(func() { theme.SetFontSize(theme.DefaultFontSize) })
	var v Viewer
	blocks := []Block{
		{kind: blockUser, key: "u", text: "User message"},
		{kind: blockReply, key: "r", text: "Agent reply"},
	}
	tt := ui.NewTester(func() {
		v.View(func() []Block { return blocks }, nil)
	}, 800, 400)
	height := func(text string) float32 {
		t.Helper()
		bounds, ok := tt.Find(text)
		if !ok {
			t.Fatalf("missing %q in %v", text, tt.Texts())
		}
		return bounds.H
	}
	user, reply := height("User message"), height("Agent reply")
	theme.SetFontSize(theme.MaxFontSize)
	tt.Frame()
	if height("User message") <= user || height("Agent reply") <= reply {
		t.Fatal("changing the font size did not resize both messages")
	}
}

func TestFolds(t *testing.T) {
	var v Viewer
	f := v.foldFor("g", true)
	if !f.open.Peek() {
		t.Fatal("a live group is closed")
	}
	ls := func(status acp.ToolCallStatus) []step {
		call, _ := shell("t1", "ls", status).(acp.SessionUpdateToolCallUpdate)
		return []step{{id: "t1", kind: stepTool, call: call, status: status}}
	}
	blocks := ui.NewSignalFunc([]Block{
		{kind: blockSteps, key: "g", live: true, steps: ls(acp.ToolCallStatusInProgress)},
	}, nil)
	tt := ui.NewTester(func() {
		v.View(blocks.Get, nil)
	}, 800, 400)
	if !f.open.Peek() {
		t.Fatal("a live group closed on mount")
	}
	blocks.Set([]Block{
		{kind: blockSteps, key: "g", live: false, steps: ls(acp.ToolCallStatusCompleted)},
	})
	tt.Frame()
	if f.open.Peek() {
		t.Fatal("a done group stays open")
	}
	f.open.Set(true)
	f.set = true
	blocks.Set([]Block{
		{kind: blockSteps, key: "g", live: false, steps: ls(acp.ToolCallStatusCompleted)},
	})
	tt.Frame()
	if !f.open.Peek() {
		t.Fatal("the user's choice did not hold")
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

func TestExpandedThoughtShowsBody(t *testing.T) {
	var v Viewer
	body := strings.Repeat("Inspecting the repository layout and verifying each package.\n", 20)
	blocks := ui.NewSignalFunc([]Block{
		{
			kind: blockSteps,
			key:  "steps-thought/r1",
			steps: []step{{
				id:     "thought/r1",
				kind:   stepThought,
				text:   strings.TrimSpace(body),
				status: acp.ToolCallStatusCompleted,
				took:   111 * time.Second,
			}},
		},
	}, nil)
	tt := ui.NewTester(func() {
		v.View(blocks.Get, nil)
	}, 900, 600)
	if err := tt.Click("Thought for 1m 51s"); err != nil {
		t.Fatalf("click thought trigger: %v", err)
	}
	tt.Frame()
	var bodyH float32
	for _, info := range tt.AccessAll() {
		if strings.HasPrefix(info.Name, "Inspecting the repository layout") {
			bodyH = info.Bounds.H
			break
		}
	}
	if bodyH < 100 {
		t.Fatalf("expanded thought body height = %.1f, want visible multi-line body", bodyH)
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

func TestWithWorking(t *testing.T) {
	user := Block{kind: blockUser, key: "u"}
	cases := []struct {
		name   string
		blocks []Block
		busy   bool
		want   bool
	}{
		{"idle", []Block{user}, false, false},
		{"sent, no turn yet", []Block{user}, true, true},
		{"empty chat, message on its way", nil, true, true},
		{"live steps show it", []Block{user, {kind: blockSteps, key: "s", live: true}}, true, false},
		{"streaming reply shows it", []Block{user, {kind: blockReply, key: "r", live: true}}, true, false},
		{"done steps, turn still busy", []Block{user, {kind: blockSteps, key: "s"}}, true, true},
	}
	for _, c := range cases {
		got := WithWorking(c.blocks, c.busy)
		has := len(got) > 0 && got[len(got)-1].kind == blockWorking
		if has != c.want {
			t.Errorf("%s: working = %v, want %v", c.name, has, c.want)
		}
	}
}

func TestChatFollowUpDuringReply(t *testing.T) {
	at := time.Unix(1000, 0)
	evs := []protocol.Event{
		event(1, at, protocol.UserMessage("u1", "list agents")),
		event(2, at, protocol.Running("")),
		event(3, at, shell("t1", "solax agents", acp.ToolCallStatusCompleted)),
		event(4, at, protocol.MessageStart("a1")),
		event(5, at, protocol.UserMessage("u2", "say hi")),
	}
	bs := ChatBlocks(evs, map[int]string{3: "Three"}, true)
	if got := kinds(bs); !slices.Equal(got, []blockKind{blockUser, blockSteps, blockReply, blockUser}) || !bs[2].live {
		t.Fatalf("live reply changed position: %+v", bs)
	}
	evs[3].Update = protocol.AgentMessage("a1", "Three agents.")
	evs = append(evs, event(6, at, protocol.AgentMessage("a2", "Hi!")))
	bs = ChatBlocks(evs, nil, false)
	if len(bs) != 5 || bs[2].text != "Three agents." || bs[3].text != "say hi" || bs[4].text != "Hi!" {
		t.Fatalf("final reply changed position: %+v", bs)
	}
}

func TestChildEvent(t *testing.T) {
	for _, state := range []protocol.TaskState{protocol.TaskDone, protocol.TaskFailed, protocol.TaskCancelled, protocol.TaskRunning} {
		sub := association("sub", protocol.ACPObject{Kind: "task", ID: "tsk_9", Code: "T-12"}, protocol.ChildState(state, ""))
		got, ok := childEvent(report("msg", "report", "sub"), map[acp.SessionID]acp.SessionUpdateSubagentUpdate{"sub": sub})
		if !ok || got != (chatEvent{kind: protocol.ChildTask, id: "tsk_9", code: "T-12", name: "coder", state: string(state)}) {
			t.Errorf("childEvent = %+v, %v", got, ok)
		}
	}
	sub := association("w", protocol.ACPObject{Kind: "workflow", ID: "wfl_1"}, protocol.ChildState(protocol.WorkflowDone, ""))
	m := report("m", "Ship it?", "w")
	var meta acp.Meta
	_ = meta.Set(protocol.ACPChildKey, protocol.Child{Kind: protocol.ChildWorkflow, State: "waiting", Question: "Ship it?"})
	m.Meta = optional.Of(meta)
	got, ok := childEvent(m, map[acp.SessionID]acp.SessionUpdateSubagentUpdate{"w": sub})
	if !ok || got.question != "Ship it?" || got.state != "waiting" || got.id != "wfl_1" {
		t.Errorf("lost the historical question: %+v", got)
	}
}

func TestSecondsInChinese(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	if got := seconds(125e9); got != "2 分 5 秒" {
		t.Errorf("seconds = %q", got)
	}
}

func TestActivity(t *testing.T) {
	t0 := time.Unix(1000, 0)
	running := event(2, t0, shell("t1", "go test ./internal/auth/...", acp.ToolCallStatusInProgress))
	user := event(1, t0, protocol.UserMessage("u1", "fix it"))
	if got := Activity([]protocol.Event{user, running}, nil); got != "Running go test ./internal/auth/..." {
		t.Errorf("a running tool: activity %q", got)
	}
	reply := event(3, t0, protocol.AgentMessage("a1", "Done."))
	if got := Activity([]protocol.Event{user, running, reply}, nil); got != "" {
		t.Errorf("after the reply: activity %q", got)
	}
	thought := event(2, t0, protocol.ThoughtStart("r1"))
	if got := Activity([]protocol.Event{user, thought}, map[int]string{1: "hm"}); got != "Thinking" {
		t.Errorf("live thought: activity %q", got)
	}
}

func TestChatSessionReset(t *testing.T) {
	evs := []protocol.Event{
		event(1, time.Time{}, protocol.UserMessage("m1", "/new")),
		event(2, time.Time{}, protocol.Lifecycle{Kind: protocol.LifecycleReset}.Update()),
	}
	bs := ChatBlocks(evs, nil, false)
	if len(bs) != 2 || bs[1].kind != blockNote || bs[1].text != locales.SessionReset() {
		t.Fatalf("blocks = %+v, want the user message and a session reset note", bs)
	}
}

func TestStagedMessagesUseIDs(t *testing.T) {
	at := time.Unix(1000, 0)
	evs := []protocol.Event{
		event(1, at, protocol.UserMessage("u1", "again")),
		event(2, at, protocol.Running("")),
		event(3, at, shell("t1", "step1", acp.ToolCallStatusCompleted)),
		event(4, at, protocol.UserMessage("u2", "again")),
		event(5, at, shell("t2", "step2", acp.ToolCallStatusCompleted)),
		event(6, at, protocol.AgentMessage("a1", "done")),
	}
	pending := protocol.PendingInput{ID: "in_2", MessageID: "u2", Text: "again", State: protocol.InputSteering}
	bs := ChatBlocks(evs[:4], nil, true, pending)
	if len(bs) != 2 || bs[0].key != "user/u1" || bs[1].key != "steps-t1" {
		t.Fatalf("staged blocks = %+v", bs)
	}
	taskEvs := []protocol.Event{
		event(1, at, protocol.UserMessage("inp_1", "first")),
		event(2, at, protocol.Running("")),
		event(3, at, shell("t1", "step1", acp.ToolCallStatusCompleted)),
		event(4, at, protocol.UserMessage("inp_2", "queued follow-up")),
	}
	queuedByID := protocol.PendingInput{ID: "inp_2", Text: "queued follow-up", State: protocol.InputQueued}
	bs = TaskBlocks(protocol.Task{ID: "tsk_1", State: protocol.TaskRunning}, taskEvs, nil, queuedByID)
	if got := kinds(bs); !slices.Equal(got, []blockKind{blockUser, blockSteps}) || bs[0].key != "user/inp_1" {
		t.Fatalf("staged task follow-up leaked into transcript: %+v", bs)
	}
	bs = ChatBlocks(evs, nil, false)
	if got := kinds(bs); !slices.Equal(got, []blockKind{blockUser, blockSteps, blockUser, blockSteps, blockReply}) || bs[2].key != "user/u2" {
		t.Fatalf("consumed blocks = %+v", bs)
	}
}

func TestZeroSequenceIdleStopsTools(t *testing.T) {
	at := time.Unix(1000, 0)
	start := event(1, at, shell("t", "go test", acp.ToolCallStatusInProgress))
	end := event(0, at, protocol.Failed("boom", nil))
	for _, evs := range [][]protocol.Event{{start, end}, {start, end, end}} {
		bs := TaskBlocks(protocol.Task{State: protocol.TaskFailed, Error: "boom"}, evs, nil)
		if len(bs) != 2 || bs[0].live || bs[0].steps[0].running() || !bs[1].warn || bs[1].text != locales.TurnFailed("boom") {
			t.Fatalf("failed turn = %+v", bs)
		}
		if got := Activity(evs, nil); got != "" {
			t.Fatalf("failed tool still active: %q", got)
		}
		if bs := TaskBlocks(protocol.Task{State: protocol.TaskRunning}, evs, nil); len(bs) != 2 || bs[0].live {
			t.Fatalf("late inventory kept the task active: %+v", bs)
		}
	}
	start.TurnID = "old"
	later := event(3, at, shell("next", "go vet", acp.ToolCallStatusInProgress))
	later.TurnID = "new"
	bs := ChatBlocks([]protocol.Event{start, later}, nil, true)
	if len(bs) != 1 || bs[0].steps[0].running() || !bs[0].steps[1].running() {
		t.Fatalf("replay kept an old tool open: %+v", bs)
	}
}

func TestLocalLinkPath(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"file:///tmp/Sample%20Project/README.md#L10", "/tmp/Sample Project/README.md"},
		{"/tmp/example.md#L10", "/tmp/example.md"},
		{"file://other-host/tmp/example.md", ""},
		{"//other-host/tmp/example.md", ""},
		{"#heading", ""},
		{"relative.md", ""},
		{"https://example.com/guide", ""},
		{"file:///tmp/invalid%00name", ""},
	} {
		if got, ok := localLinkPath(tc.in); got != tc.want || ok != (tc.want != "") {
			t.Errorf("localLinkPath(%q) = %q, %v; want %q", tc.in, got, ok, tc.want)
		}
	}
}

func TestToolCallPatches(t *testing.T) {
	t0 := time.Unix(1000, 0)
	exit := 2
	start := acp.SessionUpdateToolCallUpdate{
		ToolCallID: "t1",
		Name:       optional.Of("apply_patch"),
		Kind:       optional.Of(acp.ToolKindEdit),
		Status:     optional.Of(acp.ToolCallStatusInProgress),
		RawInput:   jsontext.Value(`{"path":"/src/a.go"}`),
	}
	end := acp.SessionUpdateToolCallUpdate{
		ToolCallID: "t1",
		Status:     optional.Of(acp.ToolCallStatusFailed),
		Content: optional.Of([]acp.ToolCallContent{
			protocol.FileDiff(acp.DiffChangeModify{Path: "/src/a.go"}, ""),
			acp.ToolCallContentDiff{Changes: []acp.DiffChange{nil}},
			protocol.FileDiff(acp.DiffChangeMove{OldPath: "/src/b.go", Path: "/src/c.go"}, ""),
		}),
		Meta: protocol.ToolMeta{ExitCode: &exit}.Meta(),
	}
	bs := eventBlocks([]protocol.Event{
		event(1, t0, start),
		event(2, t0.Add(3*time.Second), end),
	}, nil, false)
	if len(bs) != 1 || len(bs[0].steps) != 1 {
		t.Fatalf("blocks = %+v, want one step", bs)
	}
	s := bs[0].steps[0]
	if s.call.Name.Or("") != "apply_patch" || s.status != acp.ToolCallStatusFailed || s.took != 3*time.Second {
		t.Fatalf("step = %+v, want the merged call", s)
	}
	if toolVerb(s) != locales.ToolEdited() || toolArg(s) != "/src/a.go, /src/c.go" {
		t.Fatalf("head = %q %q", toolVerb(s), toolArg(s))
	}
	if !failed(s) || failure(s) != locales.StepExit(2) {
		t.Fatalf("failure = %v %q, want exit 2", failed(s), failure(s))
	}
	var lines []string
	for _, c := range fileChanges(s.call) {
		lines = append(lines, changeLine(c))
	}
	if want := []string{"modify /src/a.go", "move /src/b.go → /src/c.go"}; !slices.Equal(lines, want) {
		t.Fatalf("changes = %q, want %q", lines, want)
	}
}

func TestToolVerbs(t *testing.T) {
	tool := func(name string, kind acp.ToolKind, class protocol.ToolClass, input string) step {
		call := acp.SessionUpdateToolCallUpdate{ToolCallID: "t", Name: optional.Of(name), Kind: optional.Of(kind), RawInput: jsontext.Value(input)}
		return step{id: "t", kind: stepTool, call: call, meta: protocol.ToolMeta{Class: class}}
	}
	for _, tc := range []struct {
		step      step
		verb, arg string
	}{
		{tool("Bash", acp.ToolKindExecute, "", `{"command":"ls"}`), locales.ToolRan(), "ls"},
		{tool("Read", acp.ToolKindRead, "", `{"file_path":"/a"}`), locales.ToolRead(), "/a"},
		{tool("Grep", acp.ToolKindSearch, "", `{"pattern":"x"}`), locales.ToolSearched(), "x"},
		{tool("WebFetch", acp.ToolKindFetch, "", `{"url":"https://example.com"}`), locales.ToolFetched(), "https://example.com"},
		{tool("Task", acp.ToolKindOther, protocol.ToolSubagent, `{"description":"review"}`), locales.ToolDelegated(), "review"},
		{tool("codemode", acp.ToolKindExecute, protocol.ToolScript, `{}`), locales.ToolRanScript(), "codemode"},
		{tool("mcp__db__query", acp.ToolKindOther, "", `{}`), locales.ToolUsed("mcp__db__query"), ""},
	} {
		if verb, arg := toolVerb(tc.step), toolArg(tc.step); verb != tc.verb || arg != tc.arg {
			t.Errorf("%s: head = %q %q, want %q %q", tc.step.call.Name.Or(""), verb, arg, tc.verb, tc.arg)
		}
	}
	declined := tool("Bash", acp.ToolKindExecute, "", `{}`)
	declined.status, declined.meta.Declined = acp.ToolCallStatusCancelled, true
	if !failed(declined) || failure(declined) != locales.StepDeclined() {
		t.Fatalf("declined: failed %v, failure %q", failed(declined), failure(declined))
	}
}

func testPNGData(t *testing.T, w, h int, c color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestUserImageBlocks(t *testing.T) {
	at := time.Unix(1000, 0)
	img := acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}
	evs := []protocol.Event{
		event(1, at, protocol.UserMessageBlocks("u1", []acp.ContentBlock{img})),
		event(2, at, protocol.UserMessageBlocks("u2", []acp.ContentBlock{acp.ContentBlockText{Text: "look"}, img, img})),
	}
	bs := ChatBlocks(evs, nil, false)
	if len(bs) != 2 {
		t.Fatalf("blocks = %+v", bs)
	}
	if bs[0].text != "" || len(bs[0].images) != 1 || bs[0].images[0].Data != "YWJj" {
		t.Fatalf("image-only block = %+v", bs[0])
	}
	if bs[1].text != "look" || len(bs[1].images) != 2 {
		t.Fatalf("text+image block = %+v", bs[1])
	}

	b1 := Block{kind: blockUser, key: "u1", text: "hi", images: []acp.ContentBlockImage{img}}
	b2 := Block{kind: blockUser, key: "u1", text: "hi", images: []acp.ContentBlockImage{img}}
	b3 := Block{kind: blockUser, key: "u1", text: "hi", images: []acp.ContentBlockImage{{MIMEType: "image/png", Data: "ZGVm"}}}
	if !blockEqual(b1, b2) {
		t.Fatalf("identical image blocks compared unequal")
	}
	if blockEqual(b1, b3) {
		t.Fatalf("different image blocks compared equal")
	}
}

func TestImageThumbCacheEviction(t *testing.T) {
	cache := newImageThumbCache(2)
	i1 := acp.ContentBlockImage{MIMEType: "image/png", Data: testPNGData(t, 20, 20, color.NRGBA{R: 255, A: 255})}
	i2 := acp.ContentBlockImage{MIMEType: "image/png", Data: testPNGData(t, 20, 20, color.NRGBA{G: 255, A: 255})}
	i3 := acp.ContentBlockImage{MIMEType: "image/png", Data: testPNGData(t, 20, 20, color.NRGBA{B: 255, A: 255})}

	c1 := cache.get(i1)
	if c1.thumb == nil || c1.sizeBytes == 0 {
		t.Fatalf("expected decoded thumb for i1: %+v", c1)
	}
	_ = cache.get(i2)
	if hit := cache.get(i1); hit.thumb != c1.thumb {
		t.Fatalf("expected cache hit returning same bitmap")
	}
	_ = cache.get(i3)
	if len(cache.entries) != 2 {
		t.Fatalf("cache len = %d, want 2", len(cache.entries))
	}
	if _, ok := cache.entries[imageCacheKey(i2)]; ok {
		t.Fatalf("expected LRU entry i2 to be evicted")
	}
}

func TestViewerRendersUserImagesAndPreview(t *testing.T) {
	at := time.Unix(1000, 0)
	pngImg := acp.ContentBlockImage{MIMEType: "image/png", Data: testPNGData(t, 80, 60, color.NRGBA{R: 40, G: 120, B: 220, A: 255})}
	webpImg := acp.ContentBlockImage{MIMEType: "image/webp", Data: base64.StdEncoding.EncodeToString([]byte("RIFF\x18\x00\x00\x00WEBPVP8 "))}
	evs := []protocol.Event{
		event(1, at, protocol.UserMessageBlocks("u1", []acp.ContentBlock{pngImg})),
		event(2, at, protocol.UserMessageBlocks("u2", []acp.ContentBlock{acp.ContentBlockText{Text: "check both"}, pngImg, webpImg})),
	}

	var v Viewer
	tt := ui.NewTester(func() {
		v.View(func() []Block {
			return ChatBlocks(evs, nil, false)
		}, nil)
	}, 900, 600)

	if !tt.HasText("check both") {
		t.Fatalf("missing user text: %q", tt.Texts())
	}
	if tt.HasText("[image]") || tt.HasText("[2 images]") {
		t.Fatalf("redundant literal image tag rendered: %q", tt.Texts())
	}
	if !tt.HasText("WEBP · 16 B") {
		t.Fatalf("missing WebP fallback badge: %q", tt.Texts())
	}

	label := imageTileLabel(0, pngImg)
	if err := tt.Click(label); err != nil {
		t.Fatalf("click thumbnail %q: %v", label, err)
	}
	tt.Frame()
	if !tt.HasText("80×60") {
		t.Fatalf("preview dialog did not open with image metadata: %q", tt.Texts())
	}
	if err := tt.Click(locales.Close()); err != nil {
		t.Fatalf("close preview dialog: %v", err)
	}
	tt.Frame()
	if tt.HasText("80×60") {
		t.Fatalf("preview dialog did not close: %q", tt.Texts())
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

func TestImagePreviewDialogResponsiveAndClearsOnClose(t *testing.T) {
	if mw, mh := previewImageBoxBounds(ui.Size{Width: 360, Height: 280}); mw != 280 || mh != 152 {
		t.Fatalf("narrow previewImageBoxBounds = (%v, %v), want (280, 152)", mw, mh)
	}
	if mw, mh := previewImageBoxBounds(ui.Size{Width: 1400, Height: 900}); mw != 860 || mh != 600 {
		t.Fatalf("wide previewImageBoxBounds = (%v, %v), want (860, 600)", mw, mh)
	}

	largeImg := acp.ContentBlockImage{MIMEType: "image/png", Data: testPNGData(t, 1200, 800, color.NRGBA{R: 20, G: 180, B: 90, A: 255})}
	open := ui.NewSignal(false)
	current := ui.NewSignalFunc(acp.ContentBlockImage{}, imageBlockEqual)

	tt := ui.NewTester(func() {
		imagePreviewDialog(open, current)
	}, 360, 280)

	current.Set(largeImg)
	open.Set(true)
	tt.Frame()
	if !tt.HasText("1200×800") {
		t.Fatalf("preview dialog did not open: %q", tt.Texts())
	}
	if a, ok := tt.AccessNamed(locales.FilesPreview()); !ok || a.Bounds.W > 360 || a.Bounds.H > 280 {
		t.Fatalf("preview dialog overflowed narrow 360x280 window: ok=%v bounds=%+v", ok, a.Bounds)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if open.Peek() {
		t.Fatalf("Escape did not close preview dialog")
	}
	if current.Peek().Data != "" {
		t.Fatalf("previewImg was not cleared on close")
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

func TestLateThoughtStaysAtStartPosition(t *testing.T) {
	t0 := time.Unix(1000, 0)

	evs := []protocol.Event{
		event(1, t0, protocol.UserMessage("u1", "list agents")),
		event(2, t0, protocol.ThoughtStart("r1")),
		event(3, t0.Add(time.Second), protocol.AgentMessage("a1", "Done.")),
		event(4, t0.Add(4*time.Second), protocol.AgentThought("r1", "Let me check.")),
	}
	bs := ChatBlocks(evs, nil, true)
	if got, want := kinds(bs), []blockKind{blockUser, blockSteps, blockReply}; !slices.Equal(got, want) {
		t.Fatalf("late thought kinds = %v, want %v (%+v)", got, want, bs)
	}
	if bs[1].key != "steps-thought/r1" || bs[1].live || len(bs[1].steps) != 1 || bs[1].steps[0].took != 4*time.Second || stepsTitle(bs[1]) != "Thought for 4s" {
		t.Fatalf("thought block = %+v", bs[1])
	}
	if got := Activity(evs, nil); got != "" {
		t.Fatalf("activity after reply = %q, want empty", got)
	}

	grouped := []protocol.Event{
		event(1, t0, protocol.ThoughtStart("r1")),
		event(2, t0.Add(time.Second), shell("t1", "ls", acp.ToolCallStatusCompleted)),
		event(3, t0.Add(2*time.Second), protocol.AgentMessage("a1", "Done.")),
		event(4, t0.Add(3*time.Second), protocol.AgentThought("r1", "Check files.")),
	}
	bs = eventBlocks(grouped, nil, false)
	if got, want := kinds(bs), []blockKind{blockSteps, blockReply}; !slices.Equal(got, want) {
		t.Fatalf("grouped kinds = %v, want %v", got, want)
	}
	if len(bs[0].steps) != 2 || bs[0].steps[0].id != "thought/r1" || bs[0].steps[0].took != 3*time.Second || bs[0].steps[1].id != "t1" {
		t.Fatalf("grouped steps = %+v", bs[0].steps)
	}

	followUp := []protocol.Event{
		event(1, t0, protocol.UserMessage("u1", "first")),
		event(2, t0, protocol.ThoughtStart("r1")),
		event(3, t0.Add(time.Second), protocol.UserMessage("u2", "second")),
		event(4, t0.Add(2*time.Second), protocol.AgentThought("r1", "Thinking.")),
		event(5, t0.Add(3*time.Second), protocol.AgentMessage("a1", "Answer.")),
	}
	bs = ChatBlocks(followUp, nil, false)
	if got, want := kinds(bs), []blockKind{blockUser, blockSteps, blockUser, blockReply}; !slices.Equal(got, want) {
		t.Fatalf("follow-up kinds = %v, want %v", got, want)
	}

	orphan := []protocol.Event{
		event(1, t0, protocol.ThoughtStart("m3")),
		event(2, t0.Add(time.Second), protocol.AgentMessage("m3", "No tag here.")),
	}
	bs = eventBlocks(orphan, nil, false)
	if got, want := kinds(bs), []blockKind{blockReply}; !slices.Equal(got, want) {
		t.Fatalf("orphan kinds = %v, want %v", got, want)
	}

	orphanBeforeTool := []protocol.Event{
		event(1, t0, protocol.ThoughtStart("r0")),
		event(2, t0.Add(time.Second), shell("t1", "ls", acp.ToolCallStatusCompleted)),
	}
	bs = eventBlocks(orphanBeforeTool, nil, false)
	if len(bs) != 1 || bs[0].key != "steps-t1" || len(bs[0].steps) != 1 {
		t.Fatalf("orphan before tool = %+v", bs)
	}

	cleared := []protocol.Event{
		event(1, t0, protocol.ThoughtStart("r1")),
		event(2, t0.Add(time.Second), protocol.AgentThought("r1", "draft")),
		event(3, t0.Add(2*time.Second), acp.SessionUpdateAgentThought{MessageID: "r1", Content: optional.Null[[]acp.ContentBlock]()}),
		event(4, t0.Add(3*time.Second), protocol.AgentMessage("a1", "Done.")),
	}
	bs = eventBlocks(cleared, nil, false)
	if got, want := kinds(bs), []blockKind{blockReply}; !slices.Equal(got, want) {
		t.Fatalf("cleared thought kinds = %v, want %v", got, want)
	}
}

func TestTaskBlocksShowsChildReports(t *testing.T) {
	const root, task, flow = "task/parent", "task/child", "workflow/review"
	now := time.Unix(1000, 0)
	child := association(task, protocol.ACPObject{Kind: "task", ID: "child", ParentID: root, RootID: root}, protocol.ChildState(protocol.TaskRunning, ""))
	workflow := association(flow, protocol.ACPObject{Kind: "workflow", ID: "review", ParentID: root, RootID: root}, protocol.ChildState(protocol.WorkflowDone, ""))
	incoming := func(seq uint64, msg, sender, text string, info protocol.Child) protocol.Event {
		var meta acp.Meta
		_ = meta.Set(protocol.ACPChildKey, info)
		m := report(msg, text, acp.SessionID(sender))
		m.RecipientSessionID = optional.Of(acp.SessionID(root))
		m.Meta = optional.Of(meta)
		e := event(seq, now, m)
		e.SessionID = root
		return e
	}
	evs := []protocol.Event{
		event(0, now, child),
		event(0, now, workflow),
		event(1, now, protocol.UserMessage("u", "review")),
		incoming(2, "one", task, "All tests pass", protocol.Child{Kind: protocol.ChildTask, State: "done", Code: "T-8"}),
		incoming(3, "two", flow, "Ship?", protocol.Child{Kind: protocol.ChildWorkflow, State: "waiting", Question: "Ship?"}),
		event(4, now, protocol.AgentMessage("reply", "Done.")),
	}
	bs := TaskBlocks(protocol.Task{ID: "parent", State: protocol.TaskDone}, evs, nil)
	if got := kinds(bs); !slices.Equal(got, []blockKind{blockUser, blockEvent, blockEvent, blockReply}) {
		t.Fatalf("unexpected transcript %+v", bs)
	}
	if e := bs[1].ev; e.id != "child" || e.state != "done" || e.code != "T-8" || e.kind != protocol.ChildTask || e.detail != "All tests pass" {
		t.Errorf("task report = %+v", e)
	}
	if e := bs[2].ev; e.id != "review" || e.state != "waiting" || e.question != "Ship?" || e.kind != protocol.ChildWorkflow || e.detail != "" {
		t.Errorf("workflow report = %+v", e)
	}
}

func TestTaskBlocksShowsUnreportedRunningWorkerInChronologicalOrder(t *testing.T) {
	const root, worker = "task/parent", "task/tsk_115"
	t0 := time.Unix(1000, 0)
	sub := association(worker, protocol.ACPObject{
		Kind: "task", ID: "tsk_115", Code: "T-115", ParentID: root, RootID: root,
		State: string(protocol.TaskRunning), CreatedAt: t0.Add(15 * time.Second),
	}, protocol.ChildState(protocol.TaskRunning, ""))
	sub.Title = optional.Of("Implement backend and frontend changes")
	evs := []protocol.Event{
		event(0, t0.Add(time.Minute), sub),
		event(1, t0, protocol.UserMessage("u1", "dispatch a worker")),
		event(2, t0.Add(10*time.Second), protocol.AgentMessage("a1", "Dispatching T-115 now.")),
		event(3, t0.Add(30*time.Second), protocol.UserMessage("u2", "add story tag to commits")),
		event(4, t0.Add(40*time.Second), protocol.AgentMessage("a2", "Notified T-115.")),
	}
	bs := TaskBlocks(protocol.Task{ID: "parent", State: protocol.TaskDone}, evs, nil)
	want := []blockKind{blockUser, blockReply, blockEvent, blockUser, blockReply}
	if got := kinds(bs); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v (%+v)", got, want, bs)
	}
	ev := bs[2].ev
	if ev.id != "tsk_115" || ev.code != "T-115" || ev.state != "running" || !ev.subagent {
		t.Fatalf("worker event = %+v", ev)
	}
}

func TestViewerRendersWorkerCodeTitleAndReply(t *testing.T) {
	const root, worker = "task/parent", "task/tsk_115"
	now := time.Unix(1000, 0)
	sub := association(worker, protocol.ACPObject{Kind: "task", ID: "tsk_115", Code: "T-115", ParentID: root, RootID: root}, protocol.ChildState(protocol.TaskDone, ""))
	var meta acp.Meta
	_ = meta.Set(protocol.ACPChildKey, protocol.Child{Kind: protocol.ChildTask, State: "done", Code: "T-115"})
	rep := report("rep1", "All backend and frontend tests pass.", worker)
	rep.RecipientSessionID = optional.Of(acp.SessionID(root))
	rep.Meta = optional.Of(meta)
	repEv := event(2, now, rep)
	repEv.SessionID = root
	evs := []protocol.Event{
		event(0, now, sub),
		event(1, now, protocol.UserMessage("u1", "run worker")),
		repEv,
	}
	var opened string
	v := Viewer{
		Task: func(id string) (protocol.Task, bool) {
			if id == "tsk_115" {
				return protocol.Task{
					ID: "tsk_115", Number: 115, TargetKind: protocol.TargetDirect,
					Runtime: protocol.KindCodex, Title: "Refactor session stickiness", State: protocol.TaskDone,
				}, true
			}
			return protocol.Task{}, false
		},
		Open: func(loc string) { opened = loc },
	}
	tt := ui.NewTester(func() {
		v.View(func() []Block {
			return TaskBlocks(protocol.Task{ID: "parent", State: protocol.TaskDone}, evs, nil)
		}, nil)
	}, 900, 500)
	for _, want := range []string{"T-115", "codex", "Refactor session stickiness", "All backend and frontend tests pass."} {
		if !tt.HasText(want) {
			t.Fatalf("worker card missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("All backend and frontend tests pass."); err != nil {
		t.Fatal(err)
	}
	if opened != "/tasks/tsk_115" {
		t.Fatalf("opened = %q, want /tasks/tsk_115", opened)
	}
}

func TestTaskBlocksHidesOutgoingMirroredReport(t *testing.T) {
	t0 := time.Unix(1000, 0)
	out := event(3, t0, acp.SessionUpdateSessionMessage{
		MessageID:          "report/msg_1",
		SenderSessionID:    optional.Of(acp.SessionID("task/tsk_3")),
		RecipientSessionID: optional.Of(acp.SessionID("chat/cht_1")),
		RecipientMessageID: optional.Of(acp.MessageID("msg_1")),
		Content:            optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: "Hi, Austie!"}}),
	})
	out.SessionID = "task/tsk_3"
	evs := []protocol.Event{
		event(1, t0, protocol.UserMessage("u1", "Say hi")),
		event(2, t0, protocol.AgentMessage("a1", "Hi, Austie!")),
		out,
	}
	bs := TaskBlocks(protocol.Task{ID: "tsk_3", State: protocol.TaskDone}, evs, nil)
	if got, want := kinds(bs), []blockKind{blockUser, blockReply}; !slices.Equal(got, want) {
		t.Fatalf("task blocks = %v, want %v (%+v)", got, want, bs)
	}
}
