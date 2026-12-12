package agent

import (
	"encoding/json"
	"strings"

	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func SessionStarted(ref protocol.SessionRef, model string, caps protocol.Caps, cmds ...command.Command) protocol.Event {
	return protocol.NewEvent("", protocol.Lifecycle(protocol.SessionStarted, protocol.SessionInfo{Ref: ref, Model: model, Caps: &caps, Commands: cmds}))
}

func SessionUpdated(ref protocol.SessionRef, model string, cmds []command.Command) protocol.Event {
	return protocol.NewEvent("", protocol.Lifecycle(protocol.SessionUpdated, protocol.SessionInfo{Ref: ref, Model: model, Commands: cmds}))
}

func SessionReset(ref protocol.SessionRef, model string, cmds []command.Command) protocol.Event {
	return protocol.NewEvent("", protocol.Lifecycle(protocol.SessionReset, protocol.SessionInfo{Ref: ref, Model: model, Commands: cmds}))
}

func CommandCompleted() protocol.Event {
	return protocol.NewEvent("", protocol.Lifecycle(protocol.CommandCompleted, protocol.SessionInfo{}))
}

func SessionExited(ref protocol.SessionRef, code int, reason string) protocol.Event {
	return protocol.NewEvent("", protocol.Lifecycle(protocol.SessionExitedEvent, protocol.SessionInfo{Ref: ref, ExitCode: &code, Reason: reason}))
}

func TurnStarted(turnID string, cause protocol.TurnCause) protocol.Event {
	return protocol.NewEvent(turnID, protocol.Running(cause))
}

func TurnCompleted(turnID string, status protocol.TurnStatus, text string, usage *protocol.Usage) protocol.Event {
	t := protocol.Turn{Status: status, Usage: usage}
	if status == protocol.TurnOK {
		t.Answer = &text
	} else if text != "" {
		t.Error = &protocol.Error{Message: text}
	}
	return protocol.NewEvent(turnID, protocol.Idle(t))
}

func ItemStarted(turnID string, it protocol.Item) protocol.Event {
	return protocol.NewEvent(turnID, protocol.StartItem(it))
}

func ItemCompleted(turnID string, it protocol.Item) protocol.Event {
	return protocol.NewEvent(turnID, protocol.FinishItem(it))
}

func UsageUpdated(turnID string, u protocol.Usage) protocol.Event {
	return protocol.NewEvent(turnID, protocol.TokenUsage(u))
}

func Notice(turnID, level, code, msg string) protocol.Event {
	return protocol.NewEvent(turnID, protocol.NoticeUpdate(protocol.Notice{Level: level, Code: code, Message: msg}))
}

func UserMessage(id, text string) protocol.Event {
	return ItemCompleted("", protocol.Item{ID: id, Kind: protocol.ItemUserMessage, Text: text})
}

const MaxToolOutput = 16 << 10

func CapOutput(s string) string {
	if len(s) <= MaxToolOutput {
		return s
	}
	cut := MaxToolOutput
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…[truncated]"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

func ClassOf(table map[string]protocol.ToolClass, name string) protocol.ToolClass {
	if c, ok := table[name]; ok {
		return c
	}
	if strings.HasPrefix(name, "mcp__") {
		return protocol.ToolMCP
	}
	return protocol.ToolOther
}

func TextOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == "text" || b.Type == "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}
