package transcript

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func shell(cmd string) *protocol.ToolCall {
	return &protocol.ToolCall{Name: "Bash", Class: protocol.ToolShell, Input: json.RawMessage(`{"command":"` + cmd + `"}`), Output: "ok"}
}

func eventAt(seq uint64, at time.Time, e protocol.Event) protocol.Event {
	e.Seq, e.At = seq, at
	return e
}

func done(seq uint64, it protocol.Item, at time.Time) protocol.Event {
	if it.Status == "" {
		it.Status = protocol.StatusCompleted
	}
	return eventAt(seq, at, protocol.NewEvent("", protocol.FinishItem(it)))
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
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "fix it"}, t0),
		eventAt(2, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "r1", Kind: protocol.ItemReasoning}))),
		done(3, protocol.Item{ID: "r1", Kind: protocol.ItemReasoning, Text: "Let me look."}, t0.Add(2*time.Second)),
		eventAt(4, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("ls")}))),
		done(5, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: shell("ls")}, t0.Add(time.Second)),
		done(6, protocol.Item{ID: "r2", Kind: protocol.ItemReasoning}, t0),
		done(7, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "Done."}, t0),
		eventAt(8, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("go test")}))),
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

	live := map[string]Live{"r9": {Kind: "reasoning", Text: "hmm"}, "z9": {Kind: "text", Text: "Almost"}}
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
	open := func(seq uint64, id string) protocol.Event {
		return eventAt(seq, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: id, Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("cat x")})))
	}
	end := func(seq uint64, st protocol.TurnStatus) protocol.Event {
		return eventAt(seq, t0, protocol.NewEvent("turn-1", protocol.Idle(protocol.Turn{Status: st})))
	}
	for _, tc := range []struct {
		turn protocol.TurnStatus
		want protocol.ItemStatus
	}{
		{protocol.TurnOK, protocol.StatusCompleted},
		{protocol.TurnInterrupted, protocol.StatusInterrupted},
		{protocol.TurnFailed, protocol.StatusInterrupted},
	} {
		bs := eventBlocks([]protocol.Event{open(1, "t1"), end(2, tc.turn)}, nil, false)
		if len(bs) != 1 || bs[0].live || bs[0].steps[0].status != tc.want {
			t.Errorf("turn %s: blocks %+v; want one stopped step with status %s", tc.turn, bs, tc.want)
		}
	}
	if bs := eventBlocks([]protocol.Event{open(1, "t1")}, nil, true); !bs[0].steps[0].running() {
		t.Error("open turn: the step does not run")
	}
}

func TestLateCompletionStopsEarlierGroup(t *testing.T) {
	t0 := time.Unix(1000, 0)
	slow := shell("python3 slow.py")
	evs := []protocol.Event{
		eventAt(1, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: slow}))),
		done(2, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "The test still runs."}, t0),
		eventAt(3, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("rg epoch")}))),
		done(4, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: slow}, t0.Add(30*time.Second)),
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
		msg("m3", "system", "[task tsk_1] agent coder: done"),
		msg("m4", "super", "The README is in."),
	}
	evs := []protocol.Event{
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "add a README"}, t0),
		done(2, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: shell("solax task send coder")}, t0),
		done(3, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "Sent it to coder.\n"}, t0),
		done(4, protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Tool: shell("solax task get tsk_1")}, t0),
		done(5, protocol.Item{ID: "a2", Kind: protocol.ItemAgentMessage, Text: "The README is in."}, t0),
		done(6, protocol.Item{ID: "t3", Kind: protocol.ItemToolCall, Tool: shell("solax tasks")}, t0),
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
	blocks := ui.NewSignalFunc([]Block{
		{kind: blockSteps, key: "g", live: true, steps: []step{{id: "t1", kind: protocol.ItemToolCall, tool: shell("ls"), status: protocol.StatusInProgress}}},
	}, nil)
	tt := ui.NewTester(func() {
		v.View(blocks.Get, nil)
	}, 800, 400)
	if !f.open.Peek() {
		t.Fatal("a live group closed on mount")
	}
	blocks.Set([]Block{
		{kind: blockSteps, key: "g", live: false, steps: []step{{id: "t1", kind: protocol.ItemToolCall, tool: shell("ls"), status: protocol.StatusCompleted}}},
	})
	tt.Frame()
	if f.open.Peek() {
		t.Fatal("a done group stays open")
	}
	f.open.Set(true)
	f.set = true
	blocks.Set([]Block{
		{kind: blockSteps, key: "g", live: false, steps: []step{{id: "t1", kind: protocol.ItemToolCall, tool: shell("ls"), status: protocol.StatusCompleted}}},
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
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "list agents"}, at(0)),
		eventAt(2, at(1), protocol.NewEvent("", protocol.Running(""))),
		done(3, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: shell("solax agents")}, at(2)),
		eventAt(4, at(4), protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage}))),
		done(5, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "Three agents."}, at(5)),
		done(6, protocol.Item{ID: "u2", Kind: protocol.ItemUserMessage, Text: "say hi"}, at(5)),
		done(7, protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Tool: shell("solax task send tester")}, at(6)),
		done(8, protocol.Item{ID: "a2", Kind: protocol.ItemAgentMessage, Text: "Hi!"}, at(7)),
	}
	for _, tc := range []struct {
		name         string
		msgs, events int
		live         map[string]Live
		keys         []string
	}{
		{"queued", 2, 3, nil, []string{"m1", "steps-t1", "m2"}},
		{"streaming", 2, 4, map[string]Live{"a1": {Kind: "text", Text: "Three"}}, []string{"m1", "steps-t1", "a1", "m2"}},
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
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "run sleep"}, at(0)),
		eventAt(2, at(1), protocol.NewEvent("", protocol.Running(""))),
		eventAt(3, at(1), protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("sleep 6")}))),
		done(4, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: shell("sleep 6")}, at(3)),
		done(5, protocol.Item{ID: "u2", Kind: protocol.ItemUserMessage, Text: "echo second too"}, at(3)),
		eventAt(6, at(4), protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("echo second")}))),
		done(7, protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Tool: shell("echo second")}, at(5)),
		done(8, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "first, second"}, at(6)),
		eventAt(9, at(6), protocol.NewEvent("", protocol.Idle(protocol.Turn{Status: protocol.TurnOK}))),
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

func TestParseEvent(t *testing.T) {
	for _, tc := range []struct {
		text string
		want chatEvent
	}{
		{"[task tsk_9] agent coder: done", chatEvent{kind: "task", id: "tsk_9", name: "coder", state: "done"}},
		{"[task tsk_9 T-12] agent coder: done", chatEvent{kind: "task", id: "tsk_9", code: "T-12", name: "coder", state: "done"}},
		{"[task tsk_9] agent coder: cancelled by the user", chatEvent{kind: "task", id: "tsk_9", name: "coder", state: "cancelled"}},
		{"[workflow wfl_1] timeline-demo: done", chatEvent{kind: "workflow", id: "wfl_1", name: "timeline-demo", state: "done"}},
		{"[workflow wfl_1] fix: tests: failed", chatEvent{kind: "workflow", id: "wfl_1", name: "fix: tests", state: "failed"}},
		{"[workflow wfl_1] timeline-demo: asks: Ship it? Yes: or no", chatEvent{kind: "workflow", id: "wfl_1", name: "timeline-demo", state: "waiting", question: "Ship it? Yes: or no"}},
	} {
		if got, ok := parseEvent(tc.text); !ok || got != tc.want {
			t.Errorf("parseEvent(%q) = %+v, %v; want %+v", tc.text, got, ok, tc.want)
		}
	}
	for _, text := range []string{"hello", "[task tsk_9]", "[job j1] agent coder: done", "[task tsk_9] coder done"} {
		if _, ok := parseEvent(text); ok {
			t.Errorf("parseEvent(%q) reads an event", text)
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
	running := eventAt(2, t0, protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Status: protocol.StatusInProgress, Tool: shell("go test ./internal/auth/...")})))
	user := done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "fix it"}, t0)
	if got := Activity([]protocol.Event{user, running}, nil); got != "Running go test ./internal/auth/..." {
		t.Errorf("a running tool: activity %q", got)
	}
	reply := done(3, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "Done."}, t0)
	if got := Activity([]protocol.Event{user, running, reply}, nil); got != "" {
		t.Errorf("after the reply: activity %q", got)
	}
	if got := Activity(nil, map[string]Live{"r1": {Kind: "reasoning", Text: "hmm"}}); got != "" {
		t.Errorf("no events: activity %q", got)
	}
	if got := Activity([]protocol.Event{user}, map[string]Live{"r1": {Kind: "reasoning", Text: "hmm"}}); got != "Thinking" {
		t.Errorf("live thought: activity %q", got)
	}
}

func TestLiveItems(t *testing.T) {
	type item struct{ Kind, Text string }
	if got := LiveItems(map[string]item{}); got != nil {
		t.Fatalf("no items = %v", got)
	}
	got := LiveItems(map[string]item{"a1": {Kind: "text", Text: "Fixed"}})
	if len(got) != 1 || got["a1"] != (Live{Kind: "text", Text: "Fixed"}) {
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
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "[user] add a README"}, time.Unix(1000, 0)),
		done(2, protocol.Item{ID: "u2", Kind: protocol.ItemUserMessage, Text: "run tests"}, time.Unix(1001, 0)),
		done(3, protocol.Item{ID: "u3", Kind: protocol.ItemUserMessage, Text: "add a README"}, time.Unix(1002, 0)),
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
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "start"}, at(0)),
		eventAt(2, at(1), protocol.NewEvent("", protocol.Running(""))),
		done(3, protocol.Item{ID: "t1", Kind: protocol.ItemToolCall, Tool: shell("step1")}, at(3)),
		done(4, protocol.Item{ID: "u2", Kind: protocol.ItemUserMessage, Text: "steer later"}, at(4)),
		done(5, protocol.Item{ID: "t2", Kind: protocol.ItemToolCall, Tool: shell("step2")}, at(5)),
		done(6, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "done"}, at(6)),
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
		done(1, protocol.Item{ID: "u1", Kind: protocol.ItemUserMessage, Text: "hello"}, at(0)),
		eventAt(2, at(0), protocol.NewEvent("", protocol.Running(""))),
		eventAt(3, at(1), protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "r1", Kind: protocol.ItemReasoning}))),
		done(4, protocol.Item{ID: "u2", Kind: protocol.ItemUserMessage, Text: "follow up"}, at(2)),
		eventAt(5, at(3), protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage}))),
		done(6, protocol.Item{ID: "r1", Kind: protocol.ItemReasoning, Text: "think 1"}, at(4)),
		done(7, protocol.Item{ID: "a1", Kind: protocol.ItemAgentMessage, Text: "Hi there!"}, at(4)),
		eventAt(8, at(6), protocol.NewEvent("", protocol.StartItem(protocol.Item{ID: "r2", Kind: protocol.ItemReasoning}))),
		done(9, protocol.Item{ID: "r2", Kind: protocol.ItemReasoning, Text: "think 2"}, at(8)),
		done(10, protocol.Item{ID: "a2", Kind: protocol.ItemAgentMessage, Text: "Got it."}, at(8)),
		eventAt(11, at(8), protocol.NewEvent("", protocol.Idle(protocol.Turn{Status: protocol.TurnOK}))),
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
			map[string]Live{"r1": {Kind: "reasoning", Text: "think 1"}, "a1": {Kind: "text", Text: "Hi"}},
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
