package pi

import (
	"github.com/austiecodes/solax/internal/agent"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var tools = agent.Tools{
	Kinds: map[string]acp.ToolKind{
		"bash":     acp.ToolKindExecute,
		"read":     acp.ToolKindRead,
		"ls":       acp.ToolKindRead,
		"grep":     acp.ToolKindSearch,
		"find":     acp.ToolKindSearch,
		"edit":     acp.ToolKindEdit,
		"write":    acp.ToolKindEdit,
		"codemode": acp.ToolKindExecute,
	},
	Classes: map[string]protocol.ToolClass{
		"codemode": protocol.ToolScript,
	},
}
