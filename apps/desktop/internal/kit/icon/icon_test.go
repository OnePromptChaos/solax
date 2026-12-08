package icon

import "testing"

func TestAction(t *testing.T) {
	if Action("nav.workflows") != Workflow || Action("nav.chat") != Sparkles {
		t.Fatal("a nav action has the wrong icon")
	}
	if Action("data.reload") != nil {
		t.Fatal("an action with no icon has one")
	}
}
