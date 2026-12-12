package service

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/ir"
)

const noteClip = 1000

func involvesSuper(j model.Task) bool {
	return j.RequestedBy == model.AuthorSuper || j.TurnBy == model.AuthorSuper
}

func inputMode(state model.TaskState, mode ir.InputMode) ir.InputMode {
	if mode == ir.ModeSteer && state == model.TaskRunning {
		return ir.ModeSteer
	}
	return ir.ModeFollowUp
}

func turnAfterInput(j model.Task, actor model.AuthorKind, mode ir.InputMode) (turnBy model.AuthorKind, note bool) {
	turnBy = actor
	if mode == ir.ModeSteer {
		turnBy = j.TurnBy
	}
	return turnBy, actor != model.AuthorSuper && involvesSuper(j)
}

func finishMode(j model.Task) ir.InputMode {
	switch {
	case j.TurnBy == model.AuthorSuper:
		return ir.ModeFollowUp
	case j.RequestedBy == model.AuthorSuper:
		return ir.ModeNote
	}
	return ""
}

func cancelMode(j model.Task, actor model.AuthorKind) ir.InputMode {
	if actor != model.AuthorSuper && involvesSuper(j) {
		return ir.ModeNote
	}
	return ""
}

func inputNote(j model.Task, agent string, mode ir.InputMode, text string) string {
	verb := "followed up"
	if mode == ir.ModeSteer {
		verb = "steered"
	}
	return fmt.Sprintf("the user %s task %s (agent %s): %s", verb, taskTag(j), agent, clip(text, noteClip))
}

func batch(pending []model.Input, cmds []ir.Command) (in ir.Input, used []model.ID, ok bool) {
	var notes, events, texts []string
	wake := false
	hasPrompt := false
	in.Mode = ir.ModeSteer
	for _, p := range pending {
		if !p.System && isCommand(cmds, p.Mode, p.Text) {
			if !wake {
				return ir.Input{Mode: p.Mode, PromptRequest: ir.Prompt(p.Text, "")}, []model.ID{p.ID}, true
			}
			break
		}
		if hasPrompt && p.Mode != ir.ModeNote {
			break
		}
		used = append(used, p.ID)
		if p.Mode == ir.ModeNote {
			notes = append(notes, "- "+strings.ReplaceAll(p.Text, "\n", "\n  "))
			continue
		}
		wake = true
		if p.Mode == ir.ModePrompt {
			hasPrompt = true
		}
		if p.Mode != ir.ModeSteer {
			in.Mode = ir.ModeFollowUp
		}
		if p.System {
			events = append(events, p.Text)
		} else {
			texts = append(texts, p.Text)
		}
	}
	if !wake {
		return ir.Input{}, nil, false
	}
	in.PromptRequest = ir.Prompt(strings.Join(texts, "\n\n---\n\n"), "")
	if len(notes) > 0 {
		in.Reminders = []string{"[context]\n" + strings.Join(notes, "\n")}
	}
	in.Reminders = append(in.Reminders, events...)
	return in, used, true
}

func isCommand(cmds []ir.Command, mode ir.InputMode, text string) bool {
	switch mode {
	case ir.ModeCommand:
		return true
	case ir.ModeNote:
		return false
	}
	_, ok := ir.FindCommand(cmds, text)
	return ok
}
