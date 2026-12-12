package claude

import "github.com/austiecodes/solax/pkg/protocol"

var toolClass = map[string]protocol.ToolClass{
	"Bash":         protocol.ToolShell,
	"Read":         protocol.ToolFileRead,
	"Grep":         protocol.ToolFileSearch,
	"Glob":         protocol.ToolFileSearch,
	"Edit":         protocol.ToolFileChange,
	"Write":        protocol.ToolFileChange,
	"NotebookEdit": protocol.ToolFileChange,
	"WebFetch":     protocol.ToolWeb,
	"WebSearch":    protocol.ToolWeb,
	"Agent":        protocol.ToolSubagent,
	"Task":         protocol.ToolSubagent,
}
