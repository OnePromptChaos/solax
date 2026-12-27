package acprpc

import (
	"encoding/json/v2"
	"errors"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestPromptAndUpdate(t *testing.T) {
	in := protocol.Input{PromptRequest: protocol.Prompt("hello", "in_7"), Mode: protocol.ModeSteer, Reminders: []string{"note"}}
	in.SessionID = "ses_1"
	msg, err := Request(1, acp.AgentMethodsSessionPrompt, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.PromptRequest](msg.Params); err != nil {
		t.Fatal(err)
	}
	var got protocol.Input
	if err := json.Unmarshal(msg.Params, &got); err != nil || got.Ref() != "in_7" || got.Mode != in.Mode || len(got.Reminders) != 1 {
		t.Fatalf("prompt = %+v, %v", got, err)
	}
	e := protocol.NewEvent("turn_1", protocol.UserMessage("in_7", "hello"))
	e.SessionID, e.Seq, e.At = "ses_1", 123, time.Now().UTC()
	data, err := Notify(acp.ClientMethodsSessionUpdate, e)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.AgentNotification](data); err != nil {
		t.Fatal(err)
	}
	m, bad := Decode(data)
	if bad != nil || m.ID != nil || m.Method != "session/update" {
		t.Fatalf("notification = %s, %v", data, bad)
	}
	if err := acp.Validate[acp.UpdateSessionNotification](m.Params); err != nil {
		t.Fatal(err)
	}
	var out protocol.Event
	if err := json.Unmarshal(m.Params, &out); err != nil || out.SessionID != e.SessionID || out.Seq != e.Seq || out.TurnID != e.TurnID || !out.At.Equal(e.At) {
		t.Fatalf("event = %+v, %v", out, err)
	}
}

func TestRPCErrorAndID(t *testing.T) {
	for _, raw := range []string{`"abc"`, "0", "-42"} {
		req, err := Decode([]byte(`{"jsonrpc":"2.0","id":` + raw + `,"method":"session/status","params":{"sessionId":"s"}}`))
		if err != nil {
			t.Fatal(err)
		}
		data, encodeErr := Reply(req.ID, nil, &Error{Code: acp.ErrorCodeResourceNotFound, Message: "missing"})
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		res, bad := Decode(data)
		if bad != nil || string(res.ID) != raw {
			t.Fatalf("reply = %s, %v", data, bad)
		}
		failure, ok := errors.AsType[*Error](res.ReadResult(req.ID, &acp.SessionStatusResponse{}))
		if !ok || failure.Code != acp.ErrorCodeResourceNotFound {
			t.Fatalf("error = %v", failure)
		}
	}
	for _, raw := range []string{`{}`, `{"id":"1","method":"session/new"}`, `{"jsonrpc":"2.0","id":null,"method":"session/new"}`, `{"jsonrpc":"2.0","id":1.5,"method":"session/new"}`, `{"jsonrpc":"2.0","id":1,"result":{},"error":{"message":"bad","code":-1}}`, `{"jsonrpc":"2.0","id":1,"method":"session/new","result":{}}`} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
