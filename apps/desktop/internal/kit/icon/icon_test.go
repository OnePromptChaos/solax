package icon

import (
	"testing"

	"github.com/austiecodes/solax/pkg/ir"
)

func TestAction(t *testing.T) {
	if Action("nav.workflows") != Workflow || Action("nav.chat") != Sparkles {
		t.Fatal("a nav action has the wrong icon")
	}
	if Action("data.reload") != nil {
		t.Fatal("an action with no icon has one")
	}
}

func TestRuntime(t *testing.T) {
	if Runtime(ir.KindClaude) != Claude || Runtime(ir.KindCodex) != Codex || Runtime(ir.KindPi) != Pi {
		t.Fatal("a builtin runtime has the wrong icon")
	}
	if Runtime("claude-fork") != Agent {
		t.Fatal("an unknown runtime does not fall back to the agent icon")
	}
}
