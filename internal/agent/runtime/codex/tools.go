package codex

import (
	"github.com/austiecodes/solax/internal/agent"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var tools = agent.Tools{
	Kinds: map[string]acp.ToolKind{
		"commandExecution": acp.ToolKindExecute,
		"fileChange":       acp.ToolKindEdit,
		"mcpToolCall":      acp.ToolKindOther,
		"webSearch":        acp.ToolKindFetch,
		"collabToolCall":   acp.ToolKindOther,
		"dynamicToolCall":  acp.ToolKindOther,
		"imageView":        acp.ToolKindRead,
	},
	Classes: map[string]protocol.ToolClass{
		"collabToolCall": protocol.ToolSubagent,
	},
}
