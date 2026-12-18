package protocol_test

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestChildUpdate(t *testing.T) {
	waiting := acp.StateUpdateRequiresAction{}
	c := protocol.Child{Kind: protocol.ChildWorkflow, Question: "Ship it?"}
	e, data := roundTrip(t, protocol.NewEvent("", protocol.ChildUpdate("wfl_1", "release", c, waiting)))
	u, ok := e.Update.(acp.SessionUpdateSubagentUpdate)
	if !ok || u.SessionID != "wfl_1" || u.Title.Or("") != "release" {
		t.Fatalf("decoded %s as %+v", data, e.Update)
	}
	if got, ok := protocol.ChildOf(u); !ok || got != c {
		t.Fatalf("ChildOf = %+v, %v; want %+v", got, ok, c)
	}
	if _, ok := u.State.Or(nil).(acp.StateUpdateRequiresAction); !ok {
		t.Fatalf("state of %s is not requires_action", data)
	}
	if _, ok := protocol.ChildOf(acp.SessionUpdateSubagentUpdate{SessionID: "ses_9"}); ok {
		t.Fatal("ChildOf reports a child for a plain subagent_update")
	}
}
