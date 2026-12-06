package agent

import (
	"encoding/json"
	"strings"

	"github.com/austiecodes/solax/pkg/ir"
)

func SessionStarted(ref ir.SessionRef, model string, caps ir.Caps, cmds ...ir.Command) ir.Event {
	return ir.Event{Type: ir.SessionStarted, Session: &ir.SessionInfo{Ref: ref, Model: model, Caps: &caps, Commands: cmds}}
}

func SessionUpdated(ref ir.SessionRef, model string, cmds []ir.Command) ir.Event {
	return ir.Event{Type: ir.SessionUpdated, Session: &ir.SessionInfo{Ref: ref, Model: model, Commands: cmds}}
}

func SessionReset(ref ir.SessionRef, model string, cmds []ir.Command) ir.Event {
	return ir.Event{Type: ir.SessionReset, Session: &ir.SessionInfo{Ref: ref, Model: model, Commands: cmds}}
}

func CommandCompleted() ir.Event {
	return ir.Event{Type: ir.CommandCompleted}
}

func SessionExited(ref ir.SessionRef, code int, reason string) ir.Event {
	return ir.Event{Type: ir.SessionExitedEvent, Session: &ir.SessionInfo{Ref: ref, ExitCode: &code, Reason: reason}}
}

func TurnStarted(turnID string, cause ir.TurnCause) ir.Event {
	return ir.Event{Type: ir.TurnStarted, TurnID: turnID, Turn: &ir.Turn{Cause: cause}}
}

func TurnCompleted(turnID string, status ir.TurnStatus, text string, usage *ir.Usage) ir.Event {
	t := &ir.Turn{Status: status, Usage: usage}
	if status == ir.TurnOK {
		t.Answer = &text
	} else if text != "" {
		t.Error = &ir.Error{Message: text}
	}
	return ir.Event{Type: ir.TurnCompleted, TurnID: turnID, Turn: t}
}

func ItemStarted(turnID string, it ir.Item) ir.Event {
	if it.Status == "" {
		it.Status = ir.StatusInProgress
	}
	return ir.Event{Type: ir.ItemStarted, TurnID: turnID, Item: &it}
}

func ItemCompleted(turnID string, it ir.Item) ir.Event {
	if it.Status == "" {
		it.Status = ir.StatusCompleted
	}
	return ir.Event{Type: ir.ItemCompleted, TurnID: turnID, Item: &it}
}

func ItemDelta(turnID, itemID, kind, text string) ir.Event {
	return ir.Event{Type: ir.ItemDelta, TurnID: turnID, Delta: &ir.Delta{ItemID: itemID, Kind: kind, Text: text}}
}

func UsageUpdated(turnID string, u ir.Usage) ir.Event {
	return ir.Event{Type: ir.UsageUpdated, TurnID: turnID, Usage: &u}
}

func Notice(turnID, level, code, msg string) ir.Event {
	return ir.Event{Type: ir.NoticeEmitted, TurnID: turnID, Notice: &ir.Notice{Level: level, Code: code, Message: msg}}
}

func UserMessage(id, text string) ir.Event {
	return ItemCompleted("", ir.Item{ID: id, Kind: ir.ItemUserMessage, Text: text})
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

func ClassOf(table map[string]ir.ToolClass, name string) ir.ToolClass {
	if c, ok := table[name]; ok {
		return c
	}
	if strings.HasPrefix(name, "mcp__") {
		return ir.ToolMCP
	}
	return ir.ToolOther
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
