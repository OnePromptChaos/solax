package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	human    = model.AuthorHuman
	delegate = model.AuthorDelegate
)

func TestInputMode(t *testing.T) {
	cases := []struct {
		state     model.TaskState
		in        protocol.InputMode
		hasActive bool
		want      protocol.InputMode
	}{
		{model.TaskRunning, protocol.ModeSteer, true, protocol.ModeSteer},
		{model.TaskQueued, protocol.ModeSteer, true, protocol.ModeFollowUp},
		{model.TaskDone, protocol.ModeSteer, false, protocol.ModePrompt},
		{model.TaskDone, protocol.ModeSteer, true, protocol.ModeFollowUp},
		{model.TaskFailed, protocol.ModeSteer, false, protocol.ModePrompt},
		{model.TaskRunning, protocol.ModeFollowUp, true, protocol.ModeFollowUp},
		{model.TaskRunning, "", true, protocol.ModeFollowUp},
		{model.TaskDone, "", false, protocol.ModePrompt},
		{model.TaskDone, "", true, protocol.ModeFollowUp},
	}
	for _, c := range cases {
		if got := inputMode(c.state, c.in, c.hasActive); got != c.want {
			t.Errorf("inputMode(%s, %q, %v) = %q, want %q", c.state, c.in, c.hasActive, got, c.want)
		}
	}
}

func TestTurnAfterInput(t *testing.T) {
	cases := []struct {
		name          string
		requested, by model.AuthorKind
		state         model.TaskState
		actor         model.AuthorKind
		mode          protocol.InputMode
		wantTurn      model.AuthorKind
		wantNote      bool
	}{
		{"delegate task, user steers its running turn", delegate, delegate, model.TaskRunning, human, protocol.ModeSteer, delegate, true},
		{"delegate task, user queues a follow-up while it runs", delegate, delegate, model.TaskRunning, human, protocol.ModeFollowUp, human, true},
		{"delegate task, user follows up after the end", delegate, delegate, model.TaskDone, human, protocol.ModeFollowUp, human, true},
		{"delegate task, user follows up after a failure", delegate, delegate, model.TaskFailed, human, protocol.ModeFollowUp, human, true},
		{"delegate task, delegate follows up", delegate, delegate, model.TaskDone, delegate, protocol.ModeFollowUp, delegate, false},
		{"delegate task, delegate steers", delegate, delegate, model.TaskRunning, delegate, protocol.ModeSteer, delegate, false},
		{"delegate task now owned by user, user follows up", delegate, human, model.TaskDone, human, protocol.ModeFollowUp, human, true},
		{"delegate task now owned by user, user steers", delegate, human, model.TaskRunning, human, protocol.ModeSteer, human, true},
		{"delegate task now owned by user, delegate takes it back", delegate, human, model.TaskDone, delegate, protocol.ModeFollowUp, delegate, false},
		{"user task, user follows up", human, human, model.TaskDone, human, protocol.ModeFollowUp, human, false},
		{"user task, user steers", human, human, model.TaskRunning, human, protocol.ModeSteer, human, false},
		{"user task, delegate follows up", human, human, model.TaskDone, delegate, protocol.ModeFollowUp, delegate, false},
		{"user task, delegate steers the user's turn", human, human, model.TaskRunning, delegate, protocol.ModeSteer, human, false},
		{"user task owned by delegate, user steers", human, delegate, model.TaskRunning, human, protocol.ModeSteer, delegate, true},
		{"user task owned by delegate, user follows up", human, delegate, model.TaskDone, human, protocol.ModeFollowUp, human, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j := model.Task{RequestedBy: c.requested, TurnBy: c.by, State: c.state}
			mode := inputMode(c.state, c.mode, !c.state.Terminal())
			turn, note := turnAfterInput(j, c.actor, mode)
			if turn != c.wantTurn || note != c.wantNote {
				t.Fatalf("turnAfterInput = (%s, %v), want (%s, %v)", turn, note, c.wantTurn, c.wantNote)
			}
		})
	}
}

func TestFinishAndCancelMode(t *testing.T) {
	cases := []struct {
		requested, by    model.AuthorKind
		finish           protocol.InputMode
		cancelByHuman    protocol.InputMode
		cancelByDelegate protocol.InputMode
	}{
		{delegate, delegate, protocol.ModeFollowUp, protocol.ModeNote, ""},
		{delegate, human, protocol.ModeNote, protocol.ModeNote, ""},
		{human, delegate, protocol.ModeFollowUp, protocol.ModeNote, ""},
		{human, human, "", "", ""},
	}
	for _, c := range cases {
		j := model.Task{RequestedBy: c.requested, TurnBy: c.by}
		if got := finishMode(j); got != c.finish {
			t.Errorf("finishMode(requested=%s, turn=%s) = %q, want %q", c.requested, c.by, got, c.finish)
		}
		if got := cancelMode(j, human); got != c.cancelByHuman {
			t.Errorf("cancelMode(requested=%s, turn=%s, human) = %q, want %q", c.requested, c.by, got, c.cancelByHuman)
		}
		if got := cancelMode(j, delegate); got != c.cancelByDelegate {
			t.Errorf("cancelMode(requested=%s, turn=%s, delegate) = %q, want %q", c.requested, c.by, got, c.cancelByDelegate)
		}
	}
}

func TestBatch(t *testing.T) {
	in := func(id string, mode protocol.InputMode, text string) model.Input {
		return model.Input{ID: id, Mode: mode, Text: text}
	}
	sys := func(id string, mode protocol.InputMode, text string) model.Input {
		return model.Input{ID: id, Mode: mode, Text: text, System: true}
	}
	cases := []struct {
		name     string
		pending  []model.Input
		want     protocol.Input
		wantUsed []string
		wantOK   bool
	}{
		{"only notes wait", []model.Input{in("i1", protocol.ModeNote, "a")}, protocol.Input{}, nil, false},
		{"one follow-up", []model.Input{in("i1", protocol.ModeFollowUp, "do it")},
			protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("do it", "")}, []string{"i1"}, true},
		{"steers stay a steer", []model.Input{in("i1", protocol.ModeSteer, "a"), in("i2", protocol.ModeSteer, "b")},
			protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("a\n\n---\n\nb", "")}, []string{"i1", "i2"}, true},
		{"a follow-up makes the batch a follow-up", []model.Input{in("i1", protocol.ModeSteer, "a"), in("i2", protocol.ModeFollowUp, "b")},
			protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a\n\n---\n\nb", "")}, []string{"i1", "i2"}, true},
		{"notes go in one context reminder",
			[]model.Input{in("i1", protocol.ModeNote, "user steered tsk_1"), in("i2", protocol.ModeFollowUp, "hi"), in("i3", protocol.ModeNote, "line 1\nline 2")},
			protocol.Input{Mode: protocol.ModeFollowUp, Reminders: []string{"[context]\n- user steered tsk_1\n- line 1\n  line 2"}, PromptRequest: protocol.Prompt("hi", "")},
			[]string{"i1", "i2", "i3"}, true},
		{"system inputs wake as reminders after the context",
			[]model.Input{sys("i1", protocol.ModeFollowUp, "[task tsk_1] coder: done"), in("i2", protocol.ModeNote, "n"), sys("i3", protocol.ModeFollowUp, "[workflow wfl_1] build: done")},
			protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("", ""), Reminders: []string{"[context]\n- n", "[task tsk_1] coder: done", "[workflow wfl_1] build: done"}},
			[]string{"i1", "i2", "i3"}, true},
		{"user text and system inputs share one input",
			[]model.Input{sys("i1", protocol.ModeFollowUp, "[task tsk_1] coder: done"), in("i2", protocol.ModeFollowUp, "status?")},
			protocol.Input{Mode: protocol.ModeFollowUp, Reminders: []string{"[task tsk_1] coder: done"}, PromptRequest: protocol.Prompt("status?", "")},
			[]string{"i1", "i2"}, true},
		{"a system input that looks like a command is not a command",
			[]model.Input{sys("i1", protocol.ModeFollowUp, "/clear"), in("i2", protocol.ModeFollowUp, "go")},
			protocol.Input{Mode: protocol.ModeFollowUp, Reminders: []string{"/clear"}, PromptRequest: protocol.Prompt("go", "")},
			[]string{"i1", "i2"}, true},
		{"a command goes alone", []model.Input{in("i1", protocol.ModeCommand, "/compact"), in("i2", protocol.ModeFollowUp, "b")},
			protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/compact", "")}, []string{"i1"}, true},
		{"notes before a command wait for the next input",
			[]model.Input{in("i1", protocol.ModeNote, "n"), in("i2", protocol.ModeCommand, "/clear"), in("i3", protocol.ModeFollowUp, "x")},
			protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "")}, []string{"i2"}, true},
		{"a command ends the batch",
			[]model.Input{in("i1", protocol.ModeFollowUp, "a"), in("i2", protocol.ModeNote, "n"), in("i3", protocol.ModeCommand, "/clear"), in("i4", protocol.ModeFollowUp, "b"), in("i5", protocol.ModeNote, "m")},
			protocol.Input{Mode: protocol.ModeFollowUp, Reminders: []string{"[context]\n- n"}, PromptRequest: protocol.Prompt("a", "")}, []string{"i1", "i2"}, true},
		{"slash text goes alone and keeps its mode",
			[]model.Input{in("i1", protocol.ModeNote, "n"), in("i2", protocol.ModeSteer, "/compact keep tests"), in("i3", protocol.ModeFollowUp, "b")},
			protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("/compact keep tests", "")}, []string{"i2"}, true},
		{"slash text ends the batch",
			[]model.Input{in("i1", protocol.ModeFollowUp, "a"), in("i2", protocol.ModeFollowUp, "/review"), in("i3", protocol.ModeFollowUp, "b")},
			protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a", "")}, []string{"i1"}, true},
		{"slash text that is not a known command joins the batch",
			[]model.Input{in("i1", protocol.ModeFollowUp, "a"), in("i2", protocol.ModeFollowUp, "/tmp is full, clean it")},
			protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("a\n\n---\n\n/tmp is full, clean it", "")}, []string{"i1", "i2"}, true},
		{"a path is not slash text",
			[]model.Input{in("i1", protocol.ModeFollowUp, "/etc/hosts is wrong"), in("i2", protocol.ModeFollowUp, "b")},
			protocol.Input{Mode: protocol.ModeFollowUp, PromptRequest: protocol.Prompt("/etc/hosts is wrong\n\n---\n\nb", "")}, []string{"i1", "i2"}, true},
		{"a note that looks like a command is still a note",
			[]model.Input{in("i1", protocol.ModeNote, "/clear"), in("i2", protocol.ModeFollowUp, "go")},
			protocol.Input{Mode: protocol.ModeFollowUp, Reminders: []string{"[context]\n- /clear"}, PromptRequest: protocol.Prompt("go", "")}, []string{"i1", "i2"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, used, ok := batch(c.pending, []command.Command{{Name: "compact"}, {Name: "review"}, {Name: "clear", Resets: true}})
			if !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(used, c.wantUsed) || ok != c.wantOK {
				t.Fatalf("batch = (%+v, %v, %v), want (%+v, %v, %v)", got, used, ok, c.want, c.wantUsed, c.wantOK)
			}
		})
	}
}

func TestCommandTurnKeepsResult(t *testing.T) {
	for _, tc := range []struct {
		state, want model.TaskState
		result      string
	}{
		{model.TaskQueued, model.TaskDone, ""},
		{model.TaskDone, model.TaskDone, "old answer"},
		{model.TaskCancelled, model.TaskCancelled, "old answer"},
	} {
		j := model.Task{State: tc.state, Result: tc.result}
		applyTaskEvent(&j, protocol.NewEvent("cmd_1", protocol.Running(protocol.CauseInput)))
		applyTaskEvent(&j, protocol.NewEvent("cmd_1", protocol.EndCommand()))
		if j.State != tc.want || j.Result != tc.result {
			t.Errorf("%s: state = %s, result = %q; want %s, %q", tc.state, j.State, j.Result, tc.want, tc.result)
		}
	}
}

func TestDroppedInputFailsWaitingTask(t *testing.T) {
	const message = "input was not sent: boom"
	drop := protocol.NewEvent("", protocol.Notice(acp.NoticeSeverityError, protocol.NoticeInputDropped, message))
	for _, tc := range []struct {
		state   model.TaskState
		changed bool
		want    model.TaskState
	}{
		{model.TaskQueued, true, model.TaskFailed},
		{model.TaskDone, true, model.TaskFailed},
		{model.TaskRunning, false, model.TaskRunning},
		{model.TaskFailed, false, model.TaskFailed},
		{model.TaskCancelled, false, model.TaskCancelled},
	} {
		j := model.Task{State: tc.state}
		changed := applyTaskEvent(&j, drop)
		if changed != tc.changed || j.State != tc.want {
			t.Errorf("%s: changed = %v, state = %s; want %v, %s", tc.state, changed, j.State, tc.changed, tc.want)
		}
		if changed && j.Error != message {
			t.Errorf("%s: error = %q, want %q", tc.state, j.Error, message)
		}
	}
	other := protocol.NewEvent("", protocol.Notice(acp.NoticeSeverityWarning, "no_reply", "no reply"))
	if j := (model.Task{State: model.TaskQueued}); applyTaskEvent(&j, other) {
		t.Fatalf("another notice changed the task: %+v", j)
	}
}

func TestTaskCompletionReplacesPreview(t *testing.T) {
	noAnswer := acp.SessionUpdateStateUpdate{
		Value: acp.StateUpdateIdle{Value: acp.IdleStateUpdateEndTurn{}},
	}
	for _, tc := range []struct {
		name string
		end  acp.SessionUpdate
		want string
	}{
		{"success", protocol.EndTurn("final answer", nil), "final answer"},
		{"empty answer", protocol.EndTurn("", nil), ""},
		{"failed", protocol.Failed("boom", nil), ""},
		{"interrupted", protocol.Cancelled(nil), ""},
		{"no answer", noAnswer, "preview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := model.Task{State: model.TaskRunning, Result: "preview"}
			applyTaskEvent(&j, protocol.NewEvent("", tc.end))
			if !j.State.Terminal() || j.Result != tc.want {
				t.Fatalf("state = %s, result = %q, want terminal with %q", j.State, j.Result, tc.want)
			}
		})
	}
}

func TestBatchImages(t *testing.T) {
	img := acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}
	pending := []model.Input{
		{ID: "i1", Mode: protocol.ModePrompt, Text: "describe this", BlocksJSON: model.PromptBlocks{img}},
	}
	got, used, ok := batch(pending, nil)
	if !ok || !slices.Equal(used, []string{"i1"}) || got.Text() != "describe this" || !reflect.DeepEqual(got.Images(), []acp.ContentBlockImage{img}) {
		t.Fatalf("batch with text+image = %+v, used=%v, ok=%v", got, used, ok)
	}
	imageOnly := []model.Input{
		{ID: "i2", Mode: protocol.ModeFollowUp, Text: "", BlocksJSON: model.PromptBlocks{img}},
	}
	got, used, ok = batch(imageOnly, nil)
	if !ok || !slices.Equal(used, []string{"i2"}) || got.Text() != "" || !reflect.DeepEqual(got.Images(), []acp.ContentBlockImage{img}) {
		t.Fatalf("batch image-only = %+v, used=%v, ok=%v", got, used, ok)
	}
}

func TestBatchImageLimits(t *testing.T) {
	makeImg := func(size int, fill byte) acp.ContentBlockImage {
		return acp.ContentBlockImage{
			MIMEType: "image/png",
			Data:     base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, size)),
		}
	}

	twoMiB := makeImg(2<<20, 'a')
	pending := []model.Input{
		{ID: "i1", Mode: protocol.ModeFollowUp, Text: "one", BlocksJSON: model.PromptBlocks{twoMiB}},
		{ID: "i2", Mode: protocol.ModeFollowUp, Text: "two", BlocksJSON: model.PromptBlocks{twoMiB}},
		{ID: "i3", Mode: protocol.ModeFollowUp, Text: "three", BlocksJSON: model.PromptBlocks{twoMiB}},
	}
	first, used, ok := batch(pending, nil)
	if !ok || !slices.Equal(used, []string{"i1", "i2"}) || len(first.Images()) != 2 {
		t.Fatalf("first byte-limited batch = used %v images=%d ok=%v", used, len(first.Images()), ok)
	}
	wire, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) >= 8<<20 {
		t.Fatalf("first batch wire size = %d, want < %d", len(wire), 8<<20)
	}
	second, used, ok := batch(pending[2:], nil)
	if !ok || !slices.Equal(used, []string{"i3"}) || len(second.Images()) != 1 || second.Text() != "three" {
		t.Fatalf("second byte-limited batch = %+v used=%v ok=%v", second, used, ok)
	}

	exactHalf := makeImg(protocol.MaxPromptImageBytes/2, 'b')
	exact := []model.Input{
		{ID: "e1", Mode: protocol.ModeFollowUp, BlocksJSON: model.PromptBlocks{exactHalf}},
		{ID: "e2", Mode: protocol.ModeFollowUp, BlocksJSON: model.PromptBlocks{exactHalf}},
	}
	got, used, ok := batch(exact, nil)
	if !ok || !slices.Equal(used, []string{"e1", "e2"}) || len(got.Images()) != 2 {
		t.Fatalf("exact byte boundary batch = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}
	exactPlusOne := append(exact, model.Input{ID: "e3", Mode: protocol.ModeFollowUp, BlocksJSON: model.PromptBlocks{makeImg(1, 'c')}})
	got, used, ok = batch(exactPlusOne, nil)
	if !ok || !slices.Equal(used, []string{"e1", "e2"}) || len(got.Images()) != 2 {
		t.Fatalf("exact+1 byte batch = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}

	small := makeImg(16, 'd')
	five := model.PromptBlocks{small, small, small, small, small}
	three := model.PromptBlocks{small, small, small}
	four := model.PromptBlocks{small, small, small, small}
	got, used, ok = batch([]model.Input{
		{ID: "c1", Mode: protocol.ModeFollowUp, BlocksJSON: five},
		{ID: "c2", Mode: protocol.ModeFollowUp, BlocksJSON: three},
	}, nil)
	if !ok || !slices.Equal(used, []string{"c1", "c2"}) || len(got.Images()) != protocol.MaxPromptImages {
		t.Fatalf("exact count batch = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}
	countSplit := []model.Input{
		{ID: "c1", Mode: protocol.ModeFollowUp, BlocksJSON: five},
		{ID: "c2", Mode: protocol.ModeFollowUp, BlocksJSON: four},
	}
	got, used, ok = batch(countSplit, nil)
	if !ok || !slices.Equal(used, []string{"c1"}) || len(got.Images()) != 5 {
		t.Fatalf("count split first = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}
	got, used, ok = batch(countSplit[1:], nil)
	if !ok || !slices.Equal(used, []string{"c2"}) || len(got.Images()) != 4 {
		t.Fatalf("count split second = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}

	oversized := makeImg(protocol.MaxPromptImageBytes+1, 'e')
	got, used, ok = batch([]model.Input{
		{ID: "n1", Mode: protocol.ModeNote, Text: "context note"},
		{ID: "o1", Mode: protocol.ModeFollowUp, Text: "first waking", BlocksJSON: model.PromptBlocks{oversized}},
		{ID: "o2", Mode: protocol.ModeFollowUp, Text: "next", BlocksJSON: model.PromptBlocks{small}},
	}, nil)
	if !ok || !slices.Equal(used, []string{"n1", "o1"}) || len(got.Images()) != 1 || got.Text() != "first waking" {
		t.Fatalf("first waking input must not stall = %+v used=%v ok=%v", got, used, ok)
	}

	fiveMiB := makeImg(protocol.MaxPromptImageBytes, 'f')
	largeText := strings.Repeat("x", 1500<<10)
	mixed := []model.Input{
		{ID: "m1", Mode: protocol.ModeFollowUp, Text: "img", BlocksJSON: model.PromptBlocks{fiveMiB}},
		{ID: "m2", Mode: protocol.ModeFollowUp, Text: largeText},
	}
	got, used, ok = batch(mixed, nil)
	if !ok || !slices.Equal(used, []string{"m1"}) || len(got.Images()) != 1 {
		t.Fatalf("mixed image+large text split first = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}
	wire, err = json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) >= 8<<20 {
		t.Fatalf("mixed first batch wire size = %d, want < %d", len(wire), 8<<20)
	}
	got, used, ok = batch(mixed[1:], nil)
	if !ok || !slices.Equal(used, []string{"m2"}) || len(got.Images()) != 0 || got.Text() != largeText {
		t.Fatalf("mixed image+large text split second = used %v images=%d ok=%v", used, len(got.Images()), ok)
	}

	largeNote := strings.Repeat("n", 600<<10)
	withNote := []model.Input{
		{ID: "mn1", Mode: protocol.ModeFollowUp, BlocksJSON: model.PromptBlocks{fiveMiB}},
		{ID: "mn2", Mode: protocol.ModeNote, Text: largeNote},
	}
	got, used, ok = batch(withNote, nil)
	if !ok || !slices.Equal(used, []string{"mn1"}) || len(got.Reminders) != 0 {
		t.Fatalf("image+large note split = used %v reminders=%d ok=%v", used, len(got.Reminders), ok)
	}

	fourMiBText := strings.Repeat("t", 4<<20)
	textPair := []model.Input{
		{ID: "t1", Mode: protocol.ModeFollowUp, Text: fourMiBText},
		{ID: "t2", Mode: protocol.ModeFollowUp, Text: fourMiBText},
	}
	got, used, ok = batch(textPair, nil)
	if !ok || !slices.Equal(used, []string{"t1"}) {
		t.Fatalf("large text pair split first = used %v ok=%v", used, ok)
	}
	got, used, ok = batch(textPair[1:], nil)
	if !ok || !slices.Equal(used, []string{"t2"}) {
		t.Fatalf("large text pair split second = used %v ok=%v", used, ok)
	}
}
