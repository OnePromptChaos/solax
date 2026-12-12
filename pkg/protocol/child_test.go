package protocol_test

import (
	"encoding/json"
	"strings"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestChildUpdate(t *testing.T) {
	waiting := acp.NewStateUpdate(acp.StateUpdateRequiresAction{})
	c := protocol.Child{Kind: protocol.ChildWorkflow, Question: "Ship it?"}
	e, data := roundTrip(t, protocol.NewEvent("", protocol.ChildUpdate("wfl_1", "release", c, waiting)))
	u, ok := e.Update.As[acp.SessionUpdateSubagentUpdate]()
	if !ok || u.SessionID != "wfl_1" || u.Title.Or("") != "release" {
		t.Fatalf("decoded %s as %+v", data, e.Update)
	}
	if got, ok := protocol.ChildOf(u); !ok || got != c {
		t.Fatalf("ChildOf = %+v, %v; want %+v", got, ok, c)
	}
	if _, ok := u.State.Or(acp.StateUpdate{}).Variant().(acp.StateUpdateRequiresAction); !ok {
		t.Fatalf("state of %s is not requires_action", data)
	}
	if _, ok := protocol.ChildOf(acp.SessionUpdateSubagentUpdate{SessionID: "ses_9"}); ok {
		t.Fatal("ChildOf reports a child for a plain subagent_update")
	}
}

func TestMessageCarriesUpdate(t *testing.T) {
	done := acp.NewStateUpdate(acp.StateUpdateIdle{Value: acp.NewIdleStateUpdate(acp.IdleStateUpdateEndTurn{})})
	m := protocol.Message{ID: "msg_1", Kind: "system", Text: "[task tsk_1] agent coder: done",
		Update: protocol.ChildUpdate("tsk_1", "coder", protocol.Child{Kind: protocol.ChildTask, Code: "T-1"}, done)}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"update":{"sessionUpdate":"subagent_update"`) {
		t.Fatalf("encoded message %s has no subagent_update", data)
	}
	var got protocol.Message
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	u, ok := got.Update.As[acp.SessionUpdateSubagentUpdate]()
	if c, _ := protocol.ChildOf(u); !ok || c.Code != "T-1" || got.Text != m.Text {
		t.Fatalf("decoded %s as %+v", data, got)
	}

	data, err = json.Marshal(protocol.Message{ID: "msg_2", Text: "hi"})
	if err != nil || strings.Contains(string(data), "update") {
		t.Fatalf("message without an update encodes as %s (%v)", data, err)
	}
}
