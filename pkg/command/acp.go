package command

import (
	"encoding/json"
	"encoding/json/jsontext"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

const metaKey = "solax.dev/command"

// Update returns cmds as an ACP available_commands_update. A skill becomes
// an ACP skill. The fields that ACP has no member for are in the _meta of each
// command under "solax.dev/command".
func Update(cmds []Command) acp.SessionUpdate {
	list := make([]acp.AvailableCommand, 0, len(cmds))
	for _, c := range cmds {
		extra := c
		extra.Name, extra.Description = "", ""
		if c.Source == SourceSkill {
			extra.Source = ""
			list = append(list, acp.NewAvailableCommand(acp.AvailableCommandSkill{Name: c.Name, Description: c.Description, Meta: meta(extra)}))
			continue
		}
		cmd := acp.AvailableCommandCommand{Name: c.Name, Description: c.Description}
		if c.ArgsHint != "" {
			cmd.Input = acp.NewAvailableCommandInput(acp.AvailableCommandInputText{Hint: c.ArgsHint})
			extra.ArgsHint = ""
		}
		cmd.Meta = meta(extra)
		list = append(list, acp.NewAvailableCommand(cmd))
	}
	return acp.NewSessionUpdate(acp.SessionUpdateAvailableCommandsUpdate{AvailableCommands: list})
}

// FromACP returns the commands in an ACP available_commands_update.
func FromACP(list []acp.AvailableCommand) []Command {
	out := make([]Command, 0, len(list))
	for _, entry := range list {
		switch v := entry.Variant().(type) {
		case acp.AvailableCommandSkill:
			c := extraOf(v.Meta)
			c.Name, c.Description, c.Source = v.Name, v.Description, SourceSkill
			out = append(out, c)
		case acp.AvailableCommandCommand:
			c := extraOf(v.Meta)
			c.Name, c.Description = v.Name, v.Description
			if in, ok := v.Input.As[acp.AvailableCommandInputText](); ok {
				c.ArgsHint = in.Hint
			}
			out = append(out, c)
		}
	}
	return out
}

func meta(extra Command) acp.Meta {
	raw, err := json.Marshal(extra)
	if err != nil || string(raw) == "{}" {
		return nil
	}
	return acp.Meta{metaKey: jsontext.Value(raw)}
}

func extraOf(m acp.Meta) Command {
	c, _, _ := m.Get[Command](metaKey)
	return c
}
