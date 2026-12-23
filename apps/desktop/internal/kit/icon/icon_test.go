package icon

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestAction(t *testing.T) {
	if Action("nav.home") != Brand || Action("session.new") != Plus || Action("settings.open") != Gear {
		t.Fatal("an action has the wrong icon")
	}
	if Action("data.reload") != nil {
		t.Fatal("an action with no icon has one")
	}
}

func TestRuntime(t *testing.T) {
	if Runtime(protocol.KindClaude) != Claude || Runtime(protocol.KindCodex) != Codex || Runtime(protocol.KindPi) != Pi || Runtime(protocol.KindAgy) != Agy || Agy == Agent {
		t.Fatal("a builtin runtime has the wrong icon")
	}
	if Runtime("claude-fork") != Bot {
		t.Fatal("an unknown runtime does not fall back to the bot icon")
	}
}
