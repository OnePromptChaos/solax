package claude

import (
	"github.com/austiecodes/solax/internal/agent"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var tools = agent.Tools{
	Kinds: map[string]acp.ToolKind{
		"Bash":         acp.ToolKindExecute,
		"Read":         acp.ToolKindRead,
		"Grep":         acp.ToolKindSearch,
		"Glob":         acp.ToolKindSearch,
		"Edit":         acp.ToolKindEdit,
		"Write":        acp.ToolKindEdit,
		"NotebookEdit": acp.ToolKindEdit,
		"WebFetch":     acp.ToolKindFetch,
		"WebSearch":    acp.ToolKindFetch,
	},
	Classes: map[string]protocol.ToolClass{
		"Agent": protocol.ToolSubagent,
		"Task":  protocol.ToolSubagent,
	},
}
