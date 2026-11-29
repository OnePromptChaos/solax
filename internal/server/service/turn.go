package service

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/ir"
)

// Fast Path and Slow Path (system.md §4). A task has a creator
// (RequestedBy) and an owner of its current turn (TurnBy). The result of a
// turn goes to its owner. A person can send input to any task directly;
// the Super Agent then gets a passive note (ir.ModeNote) instead of a wake,
// and reads it with its next waking input.
//
// The functions in this file are the rules. They take plain values and
// return plain values.

// noteClip bounds the text of one passive note.
const noteClip = 1000

// involvesSuper reports whether the Super Agent has a stake in a task: it
// created the task or started its current turn.
func involvesSuper(j model.Task) bool {
	return j.RequestedBy == model.AuthorSuper || j.TurnBy == model.AuthorSuper
}

// inputMode returns the mode that an input to a task really gets. A steer
// reaches only a running turn; for a task that does not run, it starts a
// turn as a follow-up.
func inputMode(state model.TaskState, mode ir.InputMode) ir.InputMode {
	if mode == ir.ModeSteer && state == model.TaskRunning {
		return ir.ModeSteer
	}
	return ir.ModeFollowUp
}

// turnAfterInput returns the owner of the turn after actor sends input in
// mode (from inputMode), and whether the Super Agent gets a note about the
// input. A steer guides the running turn, so its owner keeps it. A
// follow-up starts a new turn that the sender owns.
func turnAfterInput(j model.Task, actor model.AuthorKind, mode ir.InputMode) (turnBy model.AuthorKind, note bool) {
	turnBy = actor
	if mode == ir.ModeSteer {
		turnBy = j.TurnBy
	}
	return turnBy, actor != model.AuthorSuper && involvesSuper(j)
}

// finishMode returns how the Super Agent hears of a finished turn: a
// waking follow-up when it owns the turn, a note when it only created the
// task, and nothing ("") otherwise.
func finishMode(j model.Task) ir.InputMode {
	switch {
	case j.TurnBy == model.AuthorSuper:
		return ir.ModeFollowUp
	case j.RequestedBy == model.AuthorSuper:
		return ir.ModeNote
	}
	return ""
}

// cancelMode returns how the Super Agent hears that actor cancelled a
// task. It knows when it cancelled the task itself; a cancel by a person
// is a note, and never a wake.
func cancelMode(j model.Task, actor model.AuthorKind) ir.InputMode {
	if actor != model.AuthorSuper && involvesSuper(j) {
		return ir.ModeNote
	}
	return ""
}

// inputNote is the note text about input that a person sent to a task.
func inputNote(j model.Task, agent string, mode ir.InputMode, text string) string {
	verb := "followed up"
	if mode == ir.ModeSteer {
		verb = "steered"
	}
	return fmt.Sprintf("the user %s task %s (agent %s): %s", verb, j.ID, agent, clip(text, noteClip))
}

// batch joins the pending inputs of a session into one input. The waking
// inputs go in Text, in order; the notes go in one reminder under a
// [context] header. The batch is a steer only when every waking input is
// a steer. ok is false when no input wakes the session.
func batch(pending []model.Input) (in ir.Input, ok bool) {
	var notes, wake []string
	in.Mode = ir.ModeSteer
	for _, p := range pending {
		switch p.Mode {
		case ir.ModeNote:
			notes = append(notes, "- "+strings.ReplaceAll(p.Text, "\n", "\n  "))
		case ir.ModeSteer:
			wake = append(wake, p.Text)
		default:
			wake = append(wake, p.Text)
			in.Mode = ir.ModeFollowUp
		}
	}
	if len(wake) == 0 {
		return ir.Input{}, false
	}
	in.Text = strings.Join(wake, "\n\n---\n\n")
	if len(notes) > 0 {
		in.Reminders = []string{"[context]\n" + strings.Join(notes, "\n")}
	}
	return in, true
}
