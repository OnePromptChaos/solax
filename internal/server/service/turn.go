package service

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

const noteClip = 1000

func involvesSuper(j model.Task) bool {
	return j.RequestedBy == model.AuthorSuper || j.TurnBy == model.AuthorSuper
}

func inputMode(state model.TaskState, mode protocol.InputMode) protocol.InputMode {
	if mode == protocol.ModeSteer && state == model.TaskRunning {
		return protocol.ModeSteer
	}
	return protocol.ModeFollowUp
}

func turnAfterInput(j model.Task, actor model.AuthorKind, mode protocol.InputMode) (turnBy model.AuthorKind, note bool) {
	turnBy = actor
	if mode == protocol.ModeSteer {
		turnBy = j.TurnBy
	}
	return turnBy, actor != model.AuthorSuper && involvesSuper(j)
}

func finishMode(j model.Task) protocol.InputMode {
	switch {
	case j.TurnBy == model.AuthorSuper:
		return protocol.ModeFollowUp
	case j.RequestedBy == model.AuthorSuper:
		return protocol.ModeNote
	}
	return ""
}

func cancelMode(j model.Task, actor model.AuthorKind) protocol.InputMode {
	if actor != model.AuthorSuper && involvesSuper(j) {
		return protocol.ModeNote
	}
	return ""
}

func inputNote(j model.Task, agent string, mode protocol.InputMode, text string) string {
	verb := "followed up"
	if mode == protocol.ModeSteer {
		verb = "steered"
	}
	return fmt.Sprintf("the user %s task %s (agent %s): %s", verb, taskTag(j), agent, clip(text, noteClip))
}

func batch(pending []model.Input, cmds []command.Command) (in protocol.Input, used []model.ID, ok bool) {
	var notes, events, texts []string
	wake := false
	hasPrompt := false
	in.Mode = protocol.ModeSteer
	for _, p := range pending {
		if !p.System && isCommand(cmds, p.Mode, p.Text) {
			if !wake {
				return protocol.Input{Mode: p.Mode, PromptRequest: protocol.Prompt(p.Text, "")}, []model.ID{p.ID}, true
			}
			break
		}
		if hasPrompt && p.Mode != protocol.ModeNote {
			break
		}
		used = append(used, p.ID)
		if p.Mode == protocol.ModeNote {
			notes = append(notes, "- "+strings.ReplaceAll(p.Text, "\n", "\n  "))
			continue
		}
		wake = true
		if p.Mode == protocol.ModePrompt {
			hasPrompt = true
		}
		if p.Mode != protocol.ModeSteer {
			in.Mode = protocol.ModeFollowUp
		}
		if p.System {
			events = append(events, p.Text)
		} else {
			texts = append(texts, p.Text)
		}
	}
	if !wake {
		return protocol.Input{}, nil, false
	}
	in.PromptRequest = protocol.Prompt(strings.Join(texts, "\n\n---\n\n"), "")
	if len(notes) > 0 {
		in.Reminders = []string{"[context]\n" + strings.Join(notes, "\n")}
	}
	in.Reminders = append(in.Reminders, events...)
	return in, used, true
}

func isCommand(cmds []command.Command, mode protocol.InputMode, text string) bool {
	switch mode {
	case protocol.ModeCommand:
		return true
	case protocol.ModeNote:
		return false
	}
	_, ok := command.Find(cmds, text)
	return ok
}
