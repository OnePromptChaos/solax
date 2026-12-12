package codex

import "github.com/austiecodes/solax/pkg/protocol"

var itemClass = map[string]protocol.ToolClass{
	"commandExecution": protocol.ToolShell,
	"fileChange":       protocol.ToolFileChange,
	"mcpToolCall":      protocol.ToolMCP,
	"webSearch":        protocol.ToolWeb,
	"collabToolCall":   protocol.ToolSubagent,
	"dynamicToolCall":  protocol.ToolOther,
	"imageView":        protocol.ToolFileRead,
}
