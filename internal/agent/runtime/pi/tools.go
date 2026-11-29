package pi

import "github.com/austiecodes/solax/pkg/ir"

var toolClass = map[string]ir.ToolClass{
	"bash":     ir.ToolShell,
	"read":     ir.ToolFileRead,
	"ls":       ir.ToolFileRead,
	"grep":     ir.ToolFileSearch,
	"find":     ir.ToolFileSearch,
	"edit":     ir.ToolFileChange,
	"write":    ir.ToolFileChange,
	"codemode": ir.ToolScript,
}
