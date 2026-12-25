package service

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

const noteClip = 1000

func involvesDelegate(j model.Task) bool {
	return j.RequestedBy.CanDelegate() || j.TurnBy.CanDelegate()
}

func inputMode(state model.TaskState, mode protocol.InputMode, hasActive bool) protocol.InputMode {
	if mode == protocol.ModeSteer && state == model.TaskRunning {
		return protocol.ModeSteer
	}
	if state.Terminal() && !hasActive {
		return protocol.ModePrompt
	}
	return protocol.ModeFollowUp
}

func turnAfterInput(j model.Task, actor model.AuthorKind, mode protocol.InputMode) (turnBy model.AuthorKind, note bool) {
	turnBy = actor
	if mode == protocol.ModeSteer {
		turnBy = j.TurnBy
	}
	return turnBy, !actor.CanDelegate() && involvesDelegate(j)
}

func finishMode(j model.Task) protocol.InputMode {
	switch {
	case j.TurnBy.CanDelegate():
		return protocol.ModeFollowUp
	case j.RequestedBy.CanDelegate():
		return protocol.ModeNote
	}
	return ""
}

func cancelMode(j model.Task, actor model.AuthorKind) protocol.InputMode {
	if !actor.CanDelegate() && involvesDelegate(j) {
		return protocol.ModeNote
	}
	return ""
}

func inputNote(j model.Task, target string, mode protocol.InputMode, text string) string {
	verb := "followed up"
	if mode == protocol.ModeSteer {
		verb = "steered"
	}
	return fmt.Sprintf("the user %s task %s (%s): %s", verb, taskTag(j), target, clip(text, noteClip))
}

func batch(pending []model.Input, cmds []command.Command) (in protocol.Input, used []string, ok bool) {
	var notes, events, texts []string
	var images []acp.ContentBlockImage
	wake := false
	hasPrompt := false
	in.Mode = protocol.ModeSteer
	for _, p := range pending {
		if !p.System && isCommand(cmds, p.Mode, p.Text) {
			if !wake {
				return protocol.Input{Mode: p.Mode, PromptRequest: protocol.Prompt(p.Text, "", protocol.Images(p.BlocksJSON)...)}, []string{p.ID}, true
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
			if p.Text != "" || len(p.BlocksJSON) == 0 {
				texts = append(texts, p.Text)
			}
			images = append(images, protocol.Images(p.BlocksJSON)...)
		}
	}
	if !wake {
		return protocol.Input{}, nil, false
	}
	in.PromptRequest = protocol.Prompt(strings.Join(texts, "\n\n---\n\n"), "", images...)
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
