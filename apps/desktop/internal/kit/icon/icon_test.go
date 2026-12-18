package icon

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestAction(t *testing.T) {
	if Action("nav.workflows") != Workflow || Action("nav.chat") != Chat || Action("nav.activity") != Bell {
		t.Fatal("a nav action has the wrong icon")
	}
	if Action("data.reload") != nil {
		t.Fatal("an action with no icon has one")
	}
}

func TestRuntime(t *testing.T) {
	if Runtime(protocol.KindClaude) != Claude || Runtime(protocol.KindCodex) != Codex || Runtime(protocol.KindPi) != Pi {
		t.Fatal("a builtin runtime has the wrong icon")
	}
	if Runtime("claude-fork") != Agent {
		t.Fatal("an unknown runtime does not fall back to the agent icon")
	}
}
