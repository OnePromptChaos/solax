package pi

import "github.com/austiecodes/solax/pkg/protocol"

var toolClass = map[string]protocol.ToolClass{
	"bash":     protocol.ToolShell,
	"read":     protocol.ToolFileRead,
	"ls":       protocol.ToolFileRead,
	"grep":     protocol.ToolFileSearch,
	"find":     protocol.ToolFileSearch,
	"edit":     protocol.ToolFileChange,
	"write":    protocol.ToolFileChange,
	"codemode": protocol.ToolScript,
}
