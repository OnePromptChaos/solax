package transcript

import (
	"encoding/json/jsontext"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

// shell returns a Bash tool call with the status. A completed call printed
// "ok".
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
	return acp.NewSessionUpdate(call)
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
	if len(g.steps) != 2 || g.live || g.key != "steps-r1" {
		t.Fatalf("first group = %+v", g)
	}
	if g.steps[0].took != 2*time.Second || stepsTitle(g) != "1 tool used" {
		t.Fatalf("took = %v, title = %q", g.steps[0].took, stepsTitle(g))
	}
	if last := bs[3]; !last.live || stepsTitle(last) != "Running go test" {
		t.Fatalf("live group = %+v, title %q", last, stepsTitle(last))
	}

	live := map[string]Live{"r9": {Thought: true, Text: "hmm"}, "z9": {Text: "Almost"}}
	bs = eventBlocks(evs[:7], live, true)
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

func TestChatBlocks(t *testing.T) {
	t0 := time.Unix(1000, 0)
	msg := func(id, kind, text string) protocol.Message {
		return protocol.Message{ID: id, Author: protocol.Author{Kind: kind}, Text: text}
	}
	msgs := []protocol.Message{
		msg("m1", "human", "add a README"),
		msg("m2", "super", "Sent it to coder."),
		{ID: "m3", Author: protocol.Author{Kind: "system"}, Text: "[task tsk_1] agent coder: done", Update: protocol.ChildUpdate("tsk_1", "coder", protocol.Child{Kind: protocol.ChildTask}, protocol.ChildState(protocol.TaskDone, ""))},
		msg("m4", "super", "The README is in."),
	}
	evs := []protocol.Event{
		event(1, t0, protocol.UserMessage("u1", "add a README")),
		event(2, t0, shell("t1", "solax task send coder", acp.ToolCallStatusCompleted)),
		event(3, t0, protocol.AgentMessage("a1", "Sent it to coder.\n")),
		event(4, t0, shell("t2", "solax task get tsk_1", acp.ToolCallStatusCompleted)),
		event(5, t0, protocol.AgentMessage("a2", "The README is in.")),
		event(6, t0, shell("t3", "solax tasks", acp.ToolCallStatusCompleted)),
	}
	bs := ChatBlocks(msgs, evs, nil, true)
	want := []blockKind{blockUser, blockSteps, blockReply, blockEvent, blockSteps, blockReply, blockSteps}
	if got := kinds(bs); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if bs[1].steps[0].id != "t1" || bs[4].steps[0].id != "t2" || bs[3].ev != (chatEvent{kind: "task", id: "tsk_1", name: "coder", state: "done"}) {
		t.Fatalf("blocks = %+v", bs)
	}
	if !bs[6].live || bs[6].key != "steps-t3" {
		t.Fatalf("tail = %+v", bs[6])
	}
	if got := kinds(ChatBlocks(msgs, nil, nil, false)); !slices.Equal(got, []blockKind{blockUser, blockReply, blockEvent, blockReply}) {
		t.Fatalf("no events: %v", got)
	}
}

func TestFolds(t *testing.T) {
	var v Viewer
	f := v.foldFor("g", true)
	if !f.open.Peek() {
		t.Fatal("a live group is closed")
	}
	ls := func(status acp.ToolCallStatus) []step {
		call, _ := shell("t1", "ls", status).As[acp.SessionUpdateToolCallUpdate]()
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
	t0 := time.Unix(1000, 0)
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }
	msg := func(id, author, text string, n int) protocol.Message {
		return protocol.Message{ID: id, Author: protocol.Author{Kind: author}, Text: text, CreatedAt: at(n)}
	}
	msgs := []protocol.Message{
		msg("m1", "human", "list agents", 0), msg("m2", "human", "say hi", 3),
		msg("m3", "super", "Three agents.", 5), msg("m4", "super", "Hi!", 7),
	}
	evs := []protocol.Event{
		event(1, at(0), protocol.UserMessage("u1", "list agents")),
		event(2, at(1), protocol.Running("")),
		event(3, at(2), shell("t1", "solax agents", acp.ToolCallStatusCompleted)),
		event(4, at(4), protocol.MessageStart("a1")),
		event(5, at(5), protocol.AgentMessage("a1", "Three agents.")),
		event(6, at(5), protocol.UserMessage("u2", "say hi")),
		event(7, at(6), shell("t2", "solax task send tester", acp.ToolCallStatusCompleted)),
		event(8, at(7), protocol.AgentMessage("a2", "Hi!")),
	}
	for _, tc := range []struct {
		name         string
		msgs, events int
		live         map[string]Live
		keys         []string
	}{
		{"queued", 2, 3, nil, []string{"m1", "steps-t1", "m2"}},
		{"streaming", 2, 4, map[string]Live{"a1": {Text: "Three"}}, []string{"m1", "steps-t1", "a1", "m2"}},
		{"completed", 3, 6, nil, []string{"m1", "steps-t1", "m3", "m2"}},
		{"reloaded", 4, 8, nil, []string{"m1", "steps-t1", "m3", "m2", "steps-t2", "m4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bs := ChatBlocks(msgs[:tc.msgs], evs[:tc.events], tc.live, tc.live != nil)
			var keys []string
			for _, b := range bs {
				keys = append(keys, b.key)
			}
			if !slices.Equal(keys, tc.keys) {
				t.Errorf("blocks = %v, want %v", keys, tc.keys)
			}
		})
	}
}

func TestChatSteerDuringTurn(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }
	msg := func(id, author, text string, n int) protocol.Message {
		return protocol.Message{ID: id, Author: protocol.Author{Kind: author}, Text: text, CreatedAt: at(n)}
	}
	msgs := []protocol.Message{
		msg("m1", "human", "run sleep", 0), msg("m2", "human", "echo second too", 2),
		msg("m3", "super", "first, second", 6),
	}
	evs := []protocol.Event{
		event(1, at(0), protocol.UserMessage("u1", "run sleep")),
		event(2, at(1), protocol.Running("")),
		event(3, at(1), shell("t1", "sleep 6", acp.ToolCallStatusInProgress)),
		event(4, at(3), shell("t1", "sleep 6", acp.ToolCallStatusCompleted)),
		event(5, at(3), protocol.UserMessage("u2", "echo second too")),
		event(6, at(4), shell("t2", "echo second", acp.ToolCallStatusInProgress)),
		event(7, at(5), shell("t2", "echo second", acp.ToolCallStatusCompleted)),
		event(8, at(6), protocol.AgentMessage("a1", "first, second")),
		event(9, at(6), protocol.EndTurn("", nil)),
	}
	for _, tc := range []struct {
		name         string
		msgs, events int
		busy         bool
		keys         []string
		live         string
	}{
		{"sent during the tool", 2, 3, true, []string{"m1", "steps-t1", "m2"}, "steps-t1"},
		{"read after the tool", 2, 5, true, []string{"m1", "steps-t1", "m2"}, ""},
		{"next tool runs", 2, 6, true, []string{"m1", "steps-t1", "m2", "steps-t2"}, "steps-t2"},
		{"replied", 3, 9, false, []string{"m1", "steps-t1", "m2", "steps-t2", "m3"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bs := ChatBlocks(msgs[:tc.msgs], evs[:tc.events], nil, tc.busy)
			var keys []string
			live := ""
			for _, b := range bs {
				keys = append(keys, b.key)
				if b.live {
					live = b.key
				}
			}
			if !slices.Equal(keys, tc.keys) || live != tc.live {
				t.Errorf("blocks = %v, live %q; want %v, live %q", keys, live, tc.keys, tc.live)
			}
		})
	}
}

func TestChildEvent(t *testing.T) {
	task := protocol.Child{Kind: protocol.ChildTask, Code: "T-12"}
	ask := protocol.Child{Kind: protocol.ChildWorkflow, Question: "Ship it?"}
	for _, tc := range []struct {
		update acp.SessionUpdate
		want   chatEvent
	}{
		{protocol.ChildUpdate("tsk_9", "coder", task, protocol.ChildState(protocol.TaskDone, "")),
			chatEvent{kind: protocol.ChildTask, id: "tsk_9", code: "T-12", name: "coder", state: "done"}},
		{protocol.ChildUpdate("tsk_9", "coder", task, protocol.ChildState(protocol.TaskFailed, "boom")),
			chatEvent{kind: protocol.ChildTask, id: "tsk_9", code: "T-12", name: "coder", state: "failed"}},
		{protocol.ChildUpdate("tsk_9", "coder", task, protocol.ChildState(protocol.TaskCancelled, "")),
			chatEvent{kind: protocol.ChildTask, id: "tsk_9", code: "T-12", name: "coder", state: "cancelled"}},
		{protocol.ChildUpdate("tsk_9", "coder", task, protocol.ChildState(protocol.TaskRunning, "")),
			chatEvent{kind: protocol.ChildTask, id: "tsk_9", code: "T-12", name: "coder", state: "running"}},
		{protocol.ChildUpdate("wfl_1", "fix: tests", ask, protocol.ChildState(protocol.WorkflowWaiting, "")),
			chatEvent{kind: protocol.ChildWorkflow, id: "wfl_1", name: "fix: tests", state: "waiting", question: "Ship it?"}},
	} {
		if got, ok := childEvent(tc.update); !ok || got != tc.want {
			t.Errorf("childEvent = %+v, %v; want %+v", got, ok, tc.want)
		}
	}
	for _, u := range []acp.SessionUpdate{
		{},
		protocol.AgentMessage("a1", "[task tsk_9] agent coder: done"),
		acp.NewSessionUpdate(acp.SessionUpdateSubagentUpdate{SessionID: "ses_9"}),
	} {
		if _, ok := childEvent(u); ok {
			t.Errorf("childEvent(%s) reads an event", u.Tag())
		}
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
	if got := Activity(nil, map[string]Live{"r1": {Thought: true, Text: "hmm"}}); got != "" {
		t.Errorf("no events: activity %q", got)
	}
	if got := Activity([]protocol.Event{user}, map[string]Live{"r1": {Thought: true, Text: "hmm"}}); got != "Thinking" {
		t.Errorf("live thought: activity %q", got)
	}
}

func TestLiveItems(t *testing.T) {
	type item struct {
		Thought bool
		Text    string
	}
	if got := LiveItems(map[string]item{}); got != nil {
		t.Fatalf("no items = %v", got)
	}
	got := LiveItems(map[string]item{"a1": {Text: "Fixed"}, "r1": {Thought: true, Text: "hm"}})
	if len(got) != 2 || got["a1"] != (Live{Text: "Fixed"}) || got["r1"] != (Live{Thought: true, Text: "hm"}) {
		t.Fatalf("items = %v", got)
	}
}

func TestChatSessionReset(t *testing.T) {
	msgs := []protocol.Message{
		{ID: "m1", Author: protocol.Author{Kind: "human"}, Kind: "chat", Text: "/new"},
		{ID: "m2", Author: protocol.Author{Kind: "system"}, Kind: "session_reset", Text: "New session started."},
	}
	bs := ChatBlocks(msgs, nil, nil, false)
	if len(bs) != 2 || bs[1].kind != blockNote || bs[1].text != locales.SessionReset() {
		t.Fatalf("blocks = %+v, want the user message and a session reset note", bs)
	}
}

func TestChatInputEventsMatchLegacyPrefix(t *testing.T) {
	msgs := []protocol.Message{
		{ID: "m1", Author: protocol.Author{Kind: "human"}, Text: "add a README"},
		{ID: "m2", Author: protocol.Author{Kind: "human"}, Text: "run tests"},
		{ID: "m3", Author: protocol.Author{Kind: "human"}, Text: "add a README"},
	}
	evs := []protocol.Event{
		event(1, time.Unix(1000, 0), protocol.UserMessage("u1", "[user] add a README")),
		event(2, time.Unix(1001, 0), protocol.UserMessage("u2", "run tests")),
		event(3, time.Unix(1002, 0), protocol.UserMessage("u3", "add a README")),
	}
	if got := chatInputEvents(msgs, evs); got["m1"] != 1 || got["m2"] != 2 || got["m3"] != 3 {
		t.Fatalf("inputs = %v, want m1:1 m2:2 m3:3", got)
	}
}

func TestChatBlocksHidesStagedPendingMessageAndOrdersSteerByEcho(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }
	msgs := []protocol.Message{
		{ID: "m1", Author: protocol.Author{Kind: "human"}, Text: "start", CreatedAt: at(0)},
		{ID: "m2", Author: protocol.Author{Kind: "human"}, Text: "steer later", CreatedAt: at(2)},
		{ID: "m3", Author: protocol.Author{Kind: "super"}, Text: "done", CreatedAt: at(6)},
	}
	evs := []protocol.Event{
		event(1, at(0), protocol.UserMessage("u1", "start")),
		event(2, at(1), protocol.Running("")),
		event(3, at(3), shell("t1", "step1", acp.ToolCallStatusCompleted)),
		event(4, at(4), protocol.UserMessage("u2", "steer later")),
		event(5, at(5), shell("t2", "step2", acp.ToolCallStatusCompleted)),
		event(6, at(6), protocol.AgentMessage("a1", "done")),
	}
	pending := []protocol.PendingInput{{ID: "in_2", MessageID: "m2", Text: "steer later", State: protocol.InputSteering}}
	bs := ChatBlocks(msgs[:2], evs[:3], nil, true, pending...)
	var keys []string
	for _, b := range bs {
		keys = append(keys, b.key)
	}
	if !slices.Equal(keys, []string{"m1", "steps-t1"}) {
		t.Fatalf("while staged: blocks = %v, want [m1 steps-t1]", keys)
	}

	bs = ChatBlocks(msgs, evs, nil, false)
	keys = nil
	for _, b := range bs {
		keys = append(keys, b.key)
	}
	if !slices.Equal(keys, []string{"m1", "steps-t1", "m2", "steps-t2", "m3"}) {
		t.Fatalf("after consumed: blocks = %v, want [m1 steps-t1 m2 steps-t2 m3]", keys)
	}
}

func TestChatUserEchoDuringReasoning(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }
	msg := func(id, author, text string, n int) protocol.Message {
		return protocol.Message{ID: id, Author: protocol.Author{Kind: author}, Text: text, CreatedAt: at(n)}
	}
	msgs := []protocol.Message{
		msg("m1", "human", "hello", 0),
		msg("m2", "human", "follow up", 2),
		msg("m3", "super", "Hi there!", 4),
		msg("m4", "super", "Got it.", 8),
	}
	evs := []protocol.Event{
		event(1, at(0), protocol.UserMessage("u1", "hello")),
		event(2, at(0), protocol.Running("")),
		event(3, at(1), protocol.ThoughtStart("r1")),
		event(4, at(2), protocol.UserMessage("u2", "follow up")),
		event(5, at(3), protocol.MessageStart("a1")),
		event(6, at(4), protocol.AgentThought("r1", "think 1")),
		event(7, at(4), protocol.AgentMessage("a1", "Hi there!")),
		event(8, at(6), protocol.ThoughtStart("r2")),
		event(9, at(8), protocol.AgentThought("r2", "think 2")),
		event(10, at(8), protocol.AgentMessage("a2", "Got it.")),
		event(11, at(8), protocol.EndTurn("", nil)),
	}
	for _, tc := range []struct {
		name         string
		msgs, events int
		live         map[string]Live
		busy         bool
		keys         []string
	}{
		{
			"streaming reply 1",
			2, 5,
			map[string]Live{"r1": {Thought: true, Text: "think 1"}, "a1": {Text: "Hi"}},
			true,
			[]string{"m1", "steps-r1", "a1", "m2"},
		},
		{
			"after reply 1 completes",
			3, 7,
			nil,
			true,
			[]string{"m1", "steps-r1", "m3", "m2"},
		},
		{
			"after reply 2 completes",
			4, 11,
			nil,
			false,
			[]string{"m1", "steps-r1", "m3", "m2", "steps-r2", "m4"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bs := ChatBlocks(msgs[:tc.msgs], evs[:tc.events], tc.live, tc.busy)
			var keys []string
			for _, b := range bs {
				keys = append(keys, b.key)
			}
			if !slices.Equal(keys, tc.keys) {
				t.Errorf("blocks = %v, want %v", keys, tc.keys)
			}
		})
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
			protocol.FileDiff(acp.NewDiffChange(acp.DiffChangeModify{Path: "/src/a.go"}), ""),
			protocol.FileDiff(acp.NewDiffChange(acp.DiffChangeMove{OldPath: "/src/b.go", Path: "/src/c.go"}), ""),
		}),
		Meta: protocol.ToolMeta{ExitCode: &exit}.Meta(),
	}
	bs := eventBlocks([]protocol.Event{
		event(1, t0, acp.NewSessionUpdate(start)),
		event(2, t0.Add(3*time.Second), acp.NewSessionUpdate(end)),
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
