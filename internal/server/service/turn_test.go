package service

import (
	"reflect"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/ir"
)

const (
	human = model.AuthorHuman
	super = model.AuthorSuper
)

func TestInputMode(t *testing.T) {
	cases := []struct {
		state model.TaskState
		in    ir.InputMode
		want  ir.InputMode
	}{
		{model.TaskRunning, ir.ModeSteer, ir.ModeSteer},
		{model.TaskQueued, ir.ModeSteer, ir.ModeFollowUp},
		{model.TaskDone, ir.ModeSteer, ir.ModeFollowUp},
		{model.TaskFailed, ir.ModeSteer, ir.ModeFollowUp},
		{model.TaskRunning, ir.ModeFollowUp, ir.ModeFollowUp},
		{model.TaskRunning, "", ir.ModeFollowUp},
		{model.TaskDone, "", ir.ModeFollowUp},
	}
	for _, c := range cases {
		if got := inputMode(c.state, c.in); got != c.want {
			t.Errorf("inputMode(%s, %q) = %q, want %q", c.state, c.in, got, c.want)
		}
	}
}

func TestTurnAfterInput(t *testing.T) {
	cases := []struct {
		name          string
		requested, by model.AuthorKind
		state         model.TaskState
		actor         model.AuthorKind
		mode          ir.InputMode
		wantTurn      model.AuthorKind
		wantNote      bool
	}{
		{"super task, user steers its running turn", super, super, model.TaskRunning, human, ir.ModeSteer, super, true},
		{"super task, user queues a follow-up while it runs", super, super, model.TaskRunning, human, ir.ModeFollowUp, human, true},
		{"super task, user follows up after the end", super, super, model.TaskDone, human, ir.ModeFollowUp, human, true},
		{"super task, user follows up after a failure", super, super, model.TaskFailed, human, ir.ModeFollowUp, human, true},
		{"super task, super follows up", super, super, model.TaskDone, super, ir.ModeFollowUp, super, false},
		{"super task, super steers", super, super, model.TaskRunning, super, ir.ModeSteer, super, false},
		{"super task now owned by user, user follows up", super, human, model.TaskDone, human, ir.ModeFollowUp, human, true},
		{"super task now owned by user, user steers", super, human, model.TaskRunning, human, ir.ModeSteer, human, true},
		{"super task now owned by user, super takes it back", super, human, model.TaskDone, super, ir.ModeFollowUp, super, false},
		{"user task, user follows up", human, human, model.TaskDone, human, ir.ModeFollowUp, human, false},
		{"user task, user steers", human, human, model.TaskRunning, human, ir.ModeSteer, human, false},
		{"user task, super follows up", human, human, model.TaskDone, super, ir.ModeFollowUp, super, false},
		{"user task, super steers the user's turn", human, human, model.TaskRunning, super, ir.ModeSteer, human, false},
		{"user task owned by super, user steers", human, super, model.TaskRunning, human, ir.ModeSteer, super, true},
		{"user task owned by super, user follows up", human, super, model.TaskDone, human, ir.ModeFollowUp, human, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j := model.Task{RequestedBy: c.requested, TurnBy: c.by, State: c.state}
			mode := inputMode(c.state, c.mode)
			turn, note := turnAfterInput(j, c.actor, mode)
			if turn != c.wantTurn || note != c.wantNote {
				t.Fatalf("turnAfterInput = (%s, %v), want (%s, %v)", turn, note, c.wantTurn, c.wantNote)
			}
		})
	}
}

func TestFinishAndCancelMode(t *testing.T) {
	cases := []struct {
		requested, by model.AuthorKind
		finish        ir.InputMode
		cancelByHuman ir.InputMode
		cancelBySuper ir.InputMode
	}{
		{super, super, ir.ModeFollowUp, ir.ModeNote, ""},
		{super, human, ir.ModeNote, ir.ModeNote, ""},
		{human, super, ir.ModeFollowUp, ir.ModeNote, ""},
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
		if got := cancelMode(j, super); got != c.cancelBySuper {
			t.Errorf("cancelMode(requested=%s, turn=%s, super) = %q, want %q", c.requested, c.by, got, c.cancelBySuper)
		}
	}
}

func TestBatch(t *testing.T) {
	in := func(id model.ID, mode ir.InputMode, text string) model.Input {
		return model.Input{ID: id, Mode: mode, Text: text}
	}
	sys := func(id model.ID, mode ir.InputMode, text string) model.Input {
		return model.Input{ID: id, Mode: mode, Text: text, System: true}
	}
	cases := []struct {
		name     string
		pending  []model.Input
		want     ir.Input
		wantUsed []model.ID
		wantOK   bool
	}{
		{"only notes wait", []model.Input{in("i1", ir.ModeNote, "a")}, ir.Input{}, nil, false},
		{"one follow-up", []model.Input{in("i1", ir.ModeFollowUp, "do it")},
			ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("do it", "")}, []model.ID{"i1"}, true},
		{"steers stay a steer", []model.Input{in("i1", ir.ModeSteer, "a"), in("i2", ir.ModeSteer, "b")},
			ir.Input{Mode: ir.ModeSteer, PromptRequest: ir.Prompt("a\n\n---\n\nb", "")}, []model.ID{"i1", "i2"}, true},
		{"a follow-up makes the batch a follow-up", []model.Input{in("i1", ir.ModeSteer, "a"), in("i2", ir.ModeFollowUp, "b")},
			ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("a\n\n---\n\nb", "")}, []model.ID{"i1", "i2"}, true},
		{"notes go in one context reminder",
			[]model.Input{in("i1", ir.ModeNote, "user steered tsk_1"), in("i2", ir.ModeFollowUp, "hi"), in("i3", ir.ModeNote, "line 1\nline 2")},
			ir.Input{Mode: ir.ModeFollowUp, Reminders: []string{"[context]\n- user steered tsk_1\n- line 1\n  line 2"}, PromptRequest: ir.Prompt("hi", "")},
			[]model.ID{"i1", "i2", "i3"}, true},
		{"system inputs wake as reminders after the context",
			[]model.Input{sys("i1", ir.ModeFollowUp, "[task tsk_1] agent coder: done"), in("i2", ir.ModeNote, "n"), sys("i3", ir.ModeFollowUp, "[workflow wfl_1] build: done")},
			ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("", ""), Reminders: []string{"[context]\n- n", "[task tsk_1] agent coder: done", "[workflow wfl_1] build: done"}},
			[]model.ID{"i1", "i2", "i3"}, true},
		{"user text and system inputs share one input",
			[]model.Input{sys("i1", ir.ModeFollowUp, "[task tsk_1] agent coder: done"), in("i2", ir.ModeFollowUp, "status?")},
			ir.Input{Mode: ir.ModeFollowUp, Reminders: []string{"[task tsk_1] agent coder: done"}, PromptRequest: ir.Prompt("status?", "")},
			[]model.ID{"i1", "i2"}, true},
		{"a system input that looks like a command is not a command",
			[]model.Input{sys("i1", ir.ModeFollowUp, "/clear"), in("i2", ir.ModeFollowUp, "go")},
			ir.Input{Mode: ir.ModeFollowUp, Reminders: []string{"/clear"}, PromptRequest: ir.Prompt("go", "")},
			[]model.ID{"i1", "i2"}, true},
		{"a command goes alone", []model.Input{in("i1", ir.ModeCommand, "/compact"), in("i2", ir.ModeFollowUp, "b")},
			ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/compact", "")}, []model.ID{"i1"}, true},
		{"notes before a command wait for the next input",
			[]model.Input{in("i1", ir.ModeNote, "n"), in("i2", ir.ModeCommand, "/clear"), in("i3", ir.ModeFollowUp, "x")},
			ir.Input{Mode: ir.ModeCommand, PromptRequest: ir.Prompt("/clear", "")}, []model.ID{"i2"}, true},
		{"a command ends the batch",
			[]model.Input{in("i1", ir.ModeFollowUp, "a"), in("i2", ir.ModeNote, "n"), in("i3", ir.ModeCommand, "/clear"), in("i4", ir.ModeFollowUp, "b"), in("i5", ir.ModeNote, "m")},
			ir.Input{Mode: ir.ModeFollowUp, Reminders: []string{"[context]\n- n"}, PromptRequest: ir.Prompt("a", "")}, []model.ID{"i1", "i2"}, true},
		{"slash text goes alone and keeps its mode",
			[]model.Input{in("i1", ir.ModeNote, "n"), in("i2", ir.ModeSteer, "/compact keep tests"), in("i3", ir.ModeFollowUp, "b")},
			ir.Input{Mode: ir.ModeSteer, PromptRequest: ir.Prompt("/compact keep tests", "")}, []model.ID{"i2"}, true},
		{"slash text ends the batch",
			[]model.Input{in("i1", ir.ModeFollowUp, "a"), in("i2", ir.ModeFollowUp, "/review"), in("i3", ir.ModeFollowUp, "b")},
			ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("a", "")}, []model.ID{"i1"}, true},
		{"slash text that is not a known command joins the batch",
			[]model.Input{in("i1", ir.ModeFollowUp, "a"), in("i2", ir.ModeFollowUp, "/tmp is full, clean it")},
			ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("a\n\n---\n\n/tmp is full, clean it", "")}, []model.ID{"i1", "i2"}, true},
		{"a path is not slash text",
			[]model.Input{in("i1", ir.ModeFollowUp, "/etc/hosts is wrong"), in("i2", ir.ModeFollowUp, "b")},
			ir.Input{Mode: ir.ModeFollowUp, PromptRequest: ir.Prompt("/etc/hosts is wrong\n\n---\n\nb", "")}, []model.ID{"i1", "i2"}, true},
		{"a note that looks like a command is still a note",
			[]model.Input{in("i1", ir.ModeNote, "/clear"), in("i2", ir.ModeFollowUp, "go")},
			ir.Input{Mode: ir.ModeFollowUp, Reminders: []string{"[context]\n- /clear"}, PromptRequest: ir.Prompt("go", "")}, []model.ID{"i1", "i2"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, used, ok := batch(c.pending, []ir.Command{{Name: "compact"}, {Name: "review"}, {Name: "clear", Resets: true}})
			if !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(used, c.wantUsed) || ok != c.wantOK {
				t.Fatalf("batch = (%+v, %v, %v), want (%+v, %v, %v)", got, used, ok, c.want, c.wantUsed, c.wantOK)
			}
		})
	}
}

func TestCommandCompletedEndsQueuedTask(t *testing.T) {
	for _, tc := range []struct {
		state   model.TaskState
		changed bool
		want    model.TaskState
	}{
		{model.TaskQueued, true, model.TaskDone},
		{model.TaskRunning, false, model.TaskRunning},
		{model.TaskDone, false, model.TaskDone},
		{model.TaskCancelled, false, model.TaskCancelled},
	} {
		j := model.Task{State: tc.state, Result: "old answer"}
		changed := applyTaskEvent(&j, ir.NewEvent("", ir.Lifecycle(ir.CommandCompleted, ir.SessionInfo{})))
		if changed != tc.changed || j.State != tc.want {
			t.Errorf("%s: changed = %v, state = %s; want %v, %s", tc.state, changed, j.State, tc.changed, tc.want)
		}
		if changed && j.Result != "" {
			t.Errorf("%s: result = %q, want it cleared", tc.state, j.Result)
		}
	}
}

func TestDroppedInputFailsWaitingTask(t *testing.T) {
	drop := ir.NewEvent("", ir.NoticeUpdate(ir.Notice{Level: "error", Code: ir.NoticeInputDropped, Message: "input was not sent: boom"}))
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
		if changed && j.Error != drop.Notice().Message {
			t.Errorf("%s: error = %q, want %q", tc.state, j.Error, drop.Notice().Message)
		}
	}
	other := ir.NewEvent("", ir.NoticeUpdate(ir.Notice{Level: "warn", Code: "no_reply"}))
	if j := (model.Task{State: model.TaskQueued}); applyTaskEvent(&j, other) {
		t.Fatalf("another notice changed the task: %+v", j)
	}
}

func TestTaskCompletionReplacesPreview(t *testing.T) {
	answer, empty := "final answer", ""
	for _, tc := range []struct {
		name string
		turn ir.Turn
		want string
	}{
		{"success", ir.Turn{Status: ir.TurnOK, Answer: &answer}, answer},
		{"empty answer", ir.Turn{Status: ir.TurnOK, Answer: &empty}, ""},
		{"failed", ir.Turn{Status: ir.TurnFailed}, ""},
		{"interrupted", ir.Turn{Status: ir.TurnInterrupted}, ""},
		{"older daemon", ir.Turn{Status: ir.TurnOK}, "preview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := model.Task{State: model.TaskRunning, Result: "preview"}
			applyTaskEvent(&j, ir.NewEvent("", ir.Idle(tc.turn)))
			if !j.State.Terminal() || j.Result != tc.want {
				t.Fatalf("state = %s, result = %q, want terminal with %q", j.State, j.Result, tc.want)
			}
		})
	}
}
