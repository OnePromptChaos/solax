package protocol_test

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"reflect"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestLegacyHistoryBecomesACP(t *testing.T) {
	cases := []struct {
		legacy string
		tag    string
	}{
		{`{"type":"session.started","session":{"ref":{"kind":"pi","native_id":"abc"},"commands":[{"name":"build","source":"skill","aliases":["b"]}]}}`, "available_commands_update"},
		{`{"type":"item.delta","delta":{"kind":"text","item_id":"m","text":"hello"}}`, "agent_message_chunk"},
		{`{"type":"item.completed","item":{"kind":"agent_message","id":"m","text":"hello"}}`, "agent_message"},
		{`{"type":"item.completed","item":{"kind":"tool_call","id":"c","status":"failed","tool":{"name":"shell","class":"shell","input":{"command":"ls"},"output":"failed","exit_code":1}}}`, "tool_call_update"},
		{`{"type":"turn.completed","turn":{"status":"completed","answer":"","usage":{"input":3,"output":4}}}`, "state_update"},
		{`{"type":"notice","notice":{"level":"warn","code":"retry","message":"Retry"}}`, "notice"},
	}
	for _, tc := range cases {
		t.Run(tc.tag, func(t *testing.T) {
			raw := `{"seq":42,"at":"2026-12-12T00:00:00Z","turn_id":"t","session_id":"s",` + tc.legacy[1:]
			var old protocol.Event
			if err := json.Unmarshal([]byte(raw), &old); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			notification, err := acp.Decode[acp.UpdateSessionNotification](data)
			if err != nil || notification.SessionID != "s" || notification.Update.Tag() != tc.tag {
				t.Fatalf("invalid ACP notification: %s (%v)", data, err)
			}
			var got protocol.Event
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if got.Seq != 42 || got.TurnID != "t" || got.SessionID != "s" || !got.At.Equal(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)) {
				t.Fatalf("lost coordinates: %s", data)
			}
			switch tc.tag {
			case "available_commands_update":
				info := got.Session()
				if info.Ref.NativeID != "abc" || len(info.Commands) != 1 || info.Commands[0].Source != command.SourceSkill || info.Commands[0].Aliases[0] != "b" {
					t.Fatalf("lost command: %+v", info)
				}
			case "tool_call_update":
				item := got.Item()
				if item.Status != protocol.StatusFailed || item.Tool.Output != "failed" || item.Tool.ExitCode == nil || *item.Tool.ExitCode != 1 {
					t.Fatalf("lost result: %+v", item)
				}
			case "state_update":
				turn := got.Turn()
				if turn.Answer == nil || *turn.Answer != "" || turn.Usage.Output != 4 {
					t.Fatalf("lost turn: %+v", turn)
				}
			}
		})
	}
}

func TestNativeUpdateSurvivesForwarding(t *testing.T) {
	for _, update := range []string{
		`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"image","mimeType":"image/png","data":"YWJj"},"_meta":{"example.org/key":7}}`,
		`{"sessionUpdate":"_example/new","value":{"data":3}}`,
		`{"sessionUpdate":"usage_update","used":null,"size":0}`,
	} {
		source := `{"sessionId":"s","update":` + update + `,"_meta":{"example.org/id":"test"}}`
		var e protocol.Event
		if err := json.Unmarshal([]byte(source), &e); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal(got, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(source), &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("got %s, want %s", got, source)
		}
	}
}

func TestSessionDeliveryUsesPromptRequest(t *testing.T) {
	input := protocol.Input{Mode: protocol.ModeSteer, Reminders: []string{"note"}, PromptRequest: protocol.Prompt("look", "ref", protocol.Image{MimeType: "image/png", Data: "YWJj"})}
	data, err := json.Marshal(protocol.SessionDeliver{SessionID: "s", Input: input})
	if err != nil {
		t.Fatal(err)
	}
	req, err := acp.Decode[acp.PromptRequest](data)
	if err != nil || req.SessionID != "s" || len(req.Prompt) != 2 || req.IdempotencyKey == nil || *req.IdempotencyKey != "ref" {
		t.Fatalf("invalid prompt: %s (%v)", data, err)
	}
	for _, frame := range [][]byte{data, []byte(`{"session_id":"s","input":{"mode":"steer","text":"look","images":[{"mime_type":"image/png","data":"YWJj"}],"ref":"ref","reminders":["note"]}}`)} {
		var delivery protocol.SessionDeliver
		if err := json.Unmarshal(frame, &delivery); err != nil {
			t.Fatal(err)
		}
		in := delivery.Input
		if delivery.SessionID != "s" || in.Text() != "look" || in.Ref() != "ref" || in.Mode != protocol.ModeSteer || !reflect.DeepEqual(in.Images(), input.Images()) || !reflect.DeepEqual(in.Reminders, input.Reminders) {
			t.Fatalf("lost prompt: %+v", delivery)
		}
	}
	data, err = json.Marshal(protocol.SessionDeliver{SessionID: "s", Input: protocol.Input{Mode: protocol.ModeInterrupt}})
	var cancel acp.CancelSessionNotification
	if err != nil || jsonv2.Unmarshal(data, &cancel) != nil || cancel.SessionID != "s" {
		t.Fatalf("invalid cancel: %s (%v)", data, err)
	}
	var delivery protocol.SessionDeliver
	if err := json.Unmarshal(data, &delivery); err != nil || delivery.Input.Mode != protocol.ModeInterrupt {
		t.Fatalf("invalid interrupt: %s (%v)", data, err)
	}
}

func TestACPWorkStates(t *testing.T) {
	for _, tc := range []struct {
		update acp.SessionUpdate
		kind   protocol.EventType
		state  string
		stop   string
	}{
		{protocol.Running(protocol.CauseInput), protocol.TurnStarted, "running", ""},
		{protocol.RequestState(protocol.RequestOpened, protocol.Request{ID: "req"}), protocol.RequestOpened, "requires_action", ""},
		{protocol.RequestState(protocol.RequestResolved, protocol.Request{ID: "req"}), protocol.RequestResolved, "running", ""},
		{protocol.Idle(protocol.Turn{Status: protocol.TurnOK}), protocol.TurnCompleted, "idle", "end_turn"},
		{protocol.Idle(protocol.Turn{Status: protocol.TurnInterrupted}), protocol.TurnCompleted, "idle", "cancelled"},
		{protocol.Idle(protocol.Turn{Status: protocol.TurnFailed, Error: &protocol.Error{Message: "failed"}}), protocol.TurnCompleted, "idle", "error"},
	} {
		e := protocol.NewEvent("t", tc.update)
		e.SessionID = "s"
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		n, err := acp.Decode[acp.UpdateSessionNotification](data)
		if err != nil {
			t.Fatalf("%s: %v", data, err)
		}
		state, ok := n.Update.As[acp.SessionUpdateStateUpdate]()
		if !ok || state.Value.Tag() != tc.state {
			t.Fatalf("want %s, got %s", tc.state, data)
		}
		if idle, ok := state.Value.As[acp.StateUpdateIdle](); ok && idle.Value.Tag() != tc.stop {
			t.Fatalf("want %s, got %s", tc.stop, data)
		}
		var decoded protocol.Event
		if err := json.Unmarshal(data, &decoded); err != nil || decoded.Type() != tc.kind {
			t.Fatalf("want %s, got %s (%v)", tc.kind, data, err)
		}
	}
}

func TestPermissionResponse(t *testing.T) {
	var r protocol.SessionResolve
	if err := json.Unmarshal([]byte(`{"session_id":"s","request_id":"r","decision":{"choice":"deny","reason":"declined"}}`), &r); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.SessionResolve
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	selected, ok := got.Decision.Outcome.As[acp.RequestPermissionOutcomeSelected]()
	if !ok || selected.OptionID != "deny" || got.RequestID != "r" || got.SessionID != "s" {
		t.Fatalf("lost permission outcome: %s", data)
	}
}
