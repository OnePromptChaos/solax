package protocol

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"maps"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
)

// Event carries one ACP session update and its Solax delivery coordinates.
type Event struct {
	acp.UpdateSessionNotification
	Seq    uint64
	At     time.Time
	TurnID string
	Raw    json.RawMessage
}

func NewEvent(turnID string, update acp.SessionUpdate) Event {
	return Event{TurnID: turnID, UpdateSessionNotification: acp.UpdateSessionNotification{Update: update}}
}

const extension = "solax.dev/"
const commandDone = "_solax/command_completed"

type coordinates struct {
	Seq    uint64         `json:"seq,omitzero"`
	At     time.Time      `json:"at,omitzero"`
	TurnID string         `json:"turnId,omitzero"`
	Raw    jsontext.Value `json:"raw,omitzero"`
}

func (e Event) MarshalJSON() ([]byte, error) {
	n := e.UpdateSessionNotification
	n.Meta = maps.Clone(n.Meta)
	if e.Seq != 0 || !e.At.IsZero() || e.TurnID != "" || len(e.Raw) > 0 {
		if err := n.Meta.Set(extension+"event", coordinates{e.Seq, e.At, e.TurnID, jsontext.Value(e.Raw)}); err != nil {
			return nil, err
		}
	}
	return jsonv2.Marshal(n, jsonv2.Deterministic(true), jsontext.AllowInvalidUTF8(true))
}

func (e *Event) UnmarshalJSON(data []byte) error {
	var n acp.UpdateSessionNotification
	if err := jsonv2.Unmarshal(data, &n); err != nil {
		return err
	}
	if n.Update.Variant() == nil {
		return e.readLegacy(data)
	}
	c, _, err := n.Meta.Get[coordinates](extension + "event")
	if err != nil {
		return err
	}
	delete(n.Meta, extension+"event")
	if len(n.Meta) == 0 {
		n.Meta = nil
	}
	*e = Event{UpdateSessionNotification: n, Seq: c.Seq, At: c.At, TurnID: c.TurnID, Raw: json.RawMessage(c.Raw)}
	return nil
}

func (e Event) Type() EventType {
	switch u := e.Update.Variant().(type) {
	case acp.SessionUpdateAgentMessageChunk, acp.SessionUpdateAgentThoughtChunk, acp.SessionUpdateUserMessageChunk, acp.SessionUpdateToolCallContentChunk, acp.SessionUpdateTerminalOutputChunk, acp.SessionUpdateCompactionSummaryChunk, acp.SessionUpdateSessionMessageChunk:
		return ItemDelta
	case acp.SessionUpdateAgentMessage:
		return itemPhase(u.Content.IsZero())
	case acp.SessionUpdateUserMessage:
		return itemPhase(u.Content.IsZero())
	case acp.SessionUpdateAgentThought:
		return itemPhase(u.Content.IsZero())
	case acp.SessionUpdateToolCallUpdate:
		switch u.Status.Or("") {
		case acp.ToolCallStatusCompleted, acp.ToolCallStatusFailed, acp.ToolCallStatusCancelled:
			return ItemCompleted
		}
		return ItemStarted
	case acp.SessionUpdateCompactionUpdate:
		return itemPhase(u.Status.Or("") == acp.CompactionStatusInProgress)
	case acp.SessionUpdatePlanUpdate:
		return itemPhase(readMeta[bool](u.Meta, "started"))
	case acp.SessionUpdateStateUpdate:
		switch state := u.Value.Variant().(type) {
		case acp.StateUpdateRunning:
			if _, ok := state.Meta[extension+"request"]; ok {
				return RequestResolved
			}
			return TurnStarted
		case acp.StateUpdateIdle:
			return TurnCompleted
		case acp.StateUpdateRequiresAction:
			return RequestOpened
		}
	case acp.SessionUpdateNotice:
		return NoticeEmitted
	case acp.SessionUpdateUsageUpdate:
		return UsageUpdated
	case acp.SessionUpdateSessionInfoUpdate:
		return lifecycleKind(u.Meta.Or(nil))
	case acp.SessionUpdateAvailableCommandsUpdate:
		return lifecycleKind(u.Meta)
	case acp.SessionUpdateCustom:
		if u.SessionUpdate == commandDone {
			return CommandCompleted
		}
	}
	return EventType("acp/" + e.Update.Tag())
}

func itemPhase(start bool) EventType {
	if start {
		return ItemStarted
	}
	return ItemCompleted
}

func readMeta[T any](meta acp.Meta, key string) T {
	v, _, _ := meta.Get[T](extension + key)
	return v
}

func metadata(key string, value any) acp.Meta {
	raw, err := jsonv2.Marshal(value, jsontext.AllowInvalidUTF8(true), jsonv2.Deterministic(true))
	if err != nil {
		return nil
	}
	return acp.Meta{extension + key: raw}
}

func lifecycleKind(m acp.Meta) EventType {
	switch readMeta[string](m, "lifecycle") {
	case "started":
		return SessionStarted
	case "exited":
		return SessionExitedEvent
	case "reset":
		return SessionReset
	}
	return SessionUpdated
}

func Lifecycle(kind EventType, info SessionInfo) acp.SessionUpdate {
	if kind == CommandCompleted {
		return acp.NewSessionUpdate(acp.SessionUpdateCustom{SessionUpdate: commandDone})
	}
	cmds := info.Commands
	info.Commands = nil
	m := metadata("session", info)
	switch kind {
	case SessionStarted:
		m.Set(extension+"lifecycle", "started")
	case SessionExitedEvent:
		m.Set(extension+"lifecycle", "exited")
	case SessionReset:
		m.Set(extension+"lifecycle", "reset")
	}
	if cmds == nil {
		return acp.NewSessionUpdate(acp.SessionUpdateSessionInfoUpdate{Meta: optional.Of(m)})
	}
	list := make([]acp.AvailableCommand, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd.Source == command.SourceSkill {
			skill := acp.AvailableCommandSkill{Name: cmd.Name, Description: cmd.Description}
			cmd.Name, cmd.Description, cmd.Source = "", "", ""
			skill.Meta = metadata("command", cmd)
			list = append(list, acp.NewAvailableCommand(skill))
			continue
		}
		c := acp.AvailableCommandCommand{Name: cmd.Name, Description: cmd.Description}
		if cmd.ArgsHint != "" {
			c.Input = acp.NewAvailableCommandInput(acp.AvailableCommandInputText{Hint: cmd.ArgsHint})
		}
		cmd.Name, cmd.Description, cmd.ArgsHint = "", "", ""
		c.Meta = metadata("command", cmd)
		list = append(list, acp.NewAvailableCommand(c))
	}
	return acp.NewSessionUpdate(acp.SessionUpdateAvailableCommandsUpdate{AvailableCommands: list, Meta: m})
}

func (e Event) Session() *SessionInfo {
	switch u := e.Update.Variant().(type) {
	case acp.SessionUpdateSessionInfoUpdate:
		info := readMeta[SessionInfo](u.Meta.Or(nil), "session")
		return &info
	case acp.SessionUpdateAvailableCommandsUpdate:
		info := readMeta[SessionInfo](u.Meta, "session")
		info.Commands = make([]command.Command, 0, len(u.AvailableCommands))
		for _, entry := range u.AvailableCommands {
			if skill, ok := entry.As[acp.AvailableCommandSkill](); ok {
				cmd := readMeta[command.Command](skill.Meta, "command")
				cmd.Name, cmd.Description, cmd.Source = skill.Name, skill.Description, command.SourceSkill
				info.Commands = append(info.Commands, cmd)
				continue
			}
			c, ok := entry.As[acp.AvailableCommandCommand]()
			if !ok {
				continue
			}
			cmd := readMeta[command.Command](c.Meta, "command")
			cmd.Name, cmd.Description = c.Name, c.Description
			if i, ok := c.Input.As[acp.AvailableCommandInputText](); ok {
				cmd.ArgsHint = i.Hint
			}
			info.Commands = append(info.Commands, cmd)
		}
		return &info
	}
	return nil
}

func NoticeUpdate(n Notice) acp.SessionUpdate {
	severity := acp.NoticeSeverity(n.Level)
	if n.Level == "warn" {
		severity = acp.NoticeSeverityWarning
	}
	return acp.NewSessionUpdate(acp.SessionUpdateNotice{Title: n.Message, Severity: severity, Meta: metadata("code", n.Code)})
}

func (e Event) Notice() *Notice {
	n, ok := e.Update.As[acp.SessionUpdateNotice]()
	if !ok {
		return nil
	}
	level := string(n.Severity)
	if level == "warning" {
		level = "warn"
	}
	return &Notice{Level: level, Message: n.Title, Code: readMeta[string](n.Meta, "code")}
}
